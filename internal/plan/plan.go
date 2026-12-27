// Package plan resolves the complete configuration without launching plugins.
package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
)

type Key struct {
	Scope, Consumer string
	Capability      contract.Capability
}
type Node struct {
	Config   contract.ConfigInstance
	Decl     contract.Declaration
	Deps     map[contract.Capability]string
	Deferred bool
}
type Graph struct {
	Nodes           map[string]*Node
	Routes          map[Key]string
	Order, Warnings []string
}
type Catalog map[[2]string]contract.Declaration

var nameRE = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$")
var capRE = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*@[1-9][0-9]*$")

func Scope(s string) bool {
	if !strings.HasPrefix(s, "/") {
		return false
	}
	for _, part := range strings.Split(s[1:], "/") {
		if !nameRE.MatchString(part) {
			return false
		}
	}
	return true
}
func Within(scope, root string) bool { return scope == root || strings.HasPrefix(scope, root+"/") }

func Validate(d contract.Declaration) error {
	if !nameRE.MatchString(d.ID) || d.Release == "" || d.Mode == "" || d.Entry == "" || len(d.Provides) == 0 {
		return fmt.Errorf("invalid declaration for %q", d.ID)
	}
	for _, caps := range [][]contract.Capability{d.Provides, slices.Concat(d.Requires, d.Optional)} {
		seen := map[contract.Capability]bool{}
		for _, c := range caps {
			if !capRE.MatchString(string(c)) || seen[c] {
				return fmt.Errorf("invalid or duplicate capability %q", c)
			}
			seen[c] = true
		}
	}
	if (d.Mode == "process" || d.Mode == "remote") && len(d.Requires)+len(d.Optional) > 0 {
		return fmt.Errorf("%s v1 has no host callbacks", d.Mode)
	}
	if d.Mode == "remote" {
		u, err := url.Parse(d.Entry)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !nameRE.MatchString(d.DataClass) {
			return fmt.Errorf("%s: remote requires an HTTPS endpoint without credentials, query or fragment and a data class", d.ID)
		}
	}
	if len(d.Permissions) > 0 {
		return fmt.Errorf("host resource grants are not available in v0.1")
	}
	return nil
}
func Build(data json.RawMessage, rev uint64, cat Catalog) (*Graph, error) {
	var cfg contract.Config
	if err := strict.Decode(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if cfg.Instances == nil || cfg.Bindings == nil {
		return nil, fmt.Errorf("instances and bindings arrays required")
	}
	if cfg.Revision != rev {
		return nil, fmt.Errorf("revision conflict: current %d", rev)
	}
	g := &Graph{Nodes: map[string]*Node{}, Routes: map[Key]string{}}
	for i, c := range cfg.Instances {
		id := c.Scope + "#" + c.Name
		if !Scope(c.Scope) || !nameRE.MatchString(c.Name) || g.Nodes[id] != nil {
			return nil, fmt.Errorf("instances[%d]: invalid or duplicate %s", i, id)
		}
		for _, s := range c.ShareWith {
			if !Scope(s) || s == c.Scope || !Within(s, c.Scope) {
				return nil, fmt.Errorf("%s.shareWith: invalid child %s", id, s)
			}
		}
		d, ok := cat[[2]string{c.Plugin, c.Release}]
		if !ok {
			return nil, fmt.Errorf("%s: unregistered plugin or release", id)
		}
		if len(c.Settings) == 0 {
			c.Settings = json.RawMessage("{}")
		}
		if bytes.TrimSpace(c.Settings)[0] != '{' {
			return nil, fmt.Errorf("%s.settings must be an object", id)
		}
		for cap, target := range c.Dependencies {
			if target == "" || (!slices.Contains(d.Requires, cap) && !slices.Contains(d.Optional, cap)) {
				return nil, fmt.Errorf("%s.dependencies: invalid target or undeclared capability %q", id, cap)
			}
		}
		g.Nodes[id] = &Node{Config: c, Decl: d, Deps: map[contract.Capability]string{}}
	}
	explicit := map[Key]string{}
	for i, b := range cfg.Bindings {
		k := Key{b.Scope, b.Consumer, b.Capability}
		if !Scope(b.Scope) || !nameRE.MatchString(b.Consumer) || !capRE.MatchString(string(b.Capability)) {
			return nil, fmt.Errorf("bindings[%d]: invalid key", i)
		}
		if _, ok := explicit[k]; ok {
			return nil, fmt.Errorf("bindings[%d]: duplicate binding", i)
		}
		explicit[k] = b.Target
		target, err := g.choose(k, b.Target, false)
		if err != nil {
			return nil, err
		}
		g.Routes[k] = target
	}
	ids := make([]string, 0, len(g.Nodes))
	for id := range g.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		n := g.Nodes[id]
		for _, cap := range slices.Concat(n.Decl.Requires, n.Decl.Optional) {
			k := Key{n.Config.Scope, n.Config.Name, cap}
			selected := n.Config.Dependencies[cap]
			if selected == "" {
				selected = explicit[k]
			} else if explicit[k] != "" && explicit[k] != selected {
				return nil, fmt.Errorf("%s.dependencies: conflicting binding for %s", id, cap)
			}
			target, err := g.choose(k, selected, slices.Contains(n.Decl.Optional, cap))
			if err != nil {
				return nil, err
			}
			if target == "" {
				g.Warnings = append(g.Warnings, fmt.Sprintf("%s: optional %s unavailable", id, cap))
				continue
			}
			n.Deps[cap] = target
		}
	}
	state := map[string]int{}
	var stack []string
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("dependency cycle: %s -> %s", strings.Join(stack[slices.Index(stack, id):], " -> "), id)
		}
		state[id] = 1
		stack = append(stack, id)
		n := g.Nodes[id]
		for _, cap := range slices.Concat(n.Decl.Requires, n.Decl.Optional) {
			if dep := n.Deps[cap]; dep != "" {
				if err := visit(dep); err != nil {
					return fmt.Errorf("%s needs %s: %w", id, cap, err)
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		g.Order = append(g.Order, id)
		return nil
	}
	// Only start instances reachable from a declared binding.
	roots := make([]string, 0, len(g.Routes))
	for _, id := range g.Routes {
		roots = append(roots, id)
	}
	sort.Strings(roots)
	for _, id := range roots {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	// Walk consumers before providers. Only eager paths can warm a provider.
	eager := make(map[string]bool)
	for _, id := range roots {
		eager[id] = true
	}
	for i := len(g.Order) - 1; i >= 0; i-- {
		id := g.Order[i]
		n := g.Nodes[id]
		n.Deferred = n.Config.Lazy || !eager[id]
		if !n.Deferred {
			for _, dep := range n.Deps {
				eager[dep] = true
			}
		}
	}
	return g, nil
}
func (g *Graph) choose(k Key, target string, optional bool) (string, error) {
	var names []string
	for id, n := range g.Nodes {
		if target != "" && id != target {
			continue
		}
		if k.Scope != n.Config.Scope && !slices.Contains(n.Config.ShareWith, k.Scope) {
			continue
		}
		if slices.Contains(n.Decl.Provides, k.Capability) {
			names = append(names, id)
		}
	}
	switch len(names) {
	case 0:
		if optional && target == "" {
			return "", nil
		}
		return "", fmt.Errorf("%s#%s: no visible provider for %s (target %q)", k.Scope, k.Consumer, k.Capability, target)
	case 1:
		return names[0], nil
	default:
		sort.Strings(names)
		return "", fmt.Errorf("%s#%s: ambiguous %s: %v", k.Scope, k.Consumer, k.Capability, names)
	}
}
