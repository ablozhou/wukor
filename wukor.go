// Package wukor embeds scoped, versioned plugins in Go applications.
package wukor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/plan"
)

type Registration struct {
	Plugin  contract.Declaration
	Runtime contract.Runtime
	// Validate must be side-effect free. Nil permits only empty settings.
	Validate func(json.RawMessage) error
	// Scopes lists the exact scopes allowed to launch this plugin.
	Scopes []string
}
type Options struct {
	Plugins                                []Registration
	Guards                                 []contract.Guard
	StartTimeout, CallTimeout, StopTimeout time.Duration
}
type versionKey = [2]string

type snapshot struct {
	graph *plan.Graph
	slots map[string]*slot
}
type pending struct {
	graph    *plan.Graph
	id       string
	revision uint64
	replace  map[string]bool
}
type Host struct {
	change               sync.Mutex
	mu                   sync.RWMutex
	active               snapshot
	revision, generation uint64
	closed               bool
	pending              *pending
	catalog              plan.Catalog
	registrations        map[versionKey]Registration
	opts                 Options
	events               chan Event
	droppedEvents        atomic.Uint64
}

var _ contract.Manager = (*Host)(nil)

func New(o Options) (*Host, error) {
	if len(o.Guards) == 0 {
		return nil, errors.New("at least one explicit guard is required")
	}
	for _, g := range o.Guards {
		if g == nil {
			return nil, errors.New("nil guard")
		}
	}
	o.Guards = slices.Clone(o.Guards)
	if o.StartTimeout <= 0 {
		o.StartTimeout = 5 * time.Second
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 10 * time.Second
	}
	if o.StopTimeout <= 0 {
		o.StopTimeout = 2 * time.Second
	}
	h := &Host{opts: o, catalog: plan.Catalog{}, registrations: map[versionKey]Registration{}, events: make(chan Event, 128)}
	h.active = snapshot{&plan.Graph{Nodes: map[string]*plan.Node{}, Routes: map[plan.Key]string{}}, map[string]*slot{}}
	for _, reg := range o.Plugins {
		d := reg.Plugin
		if err := plan.Validate(d); err != nil {
			return nil, err
		}
		k := versionKey{d.ID, d.Release}
		if _, ok := h.catalog[k]; ok || reg.Runtime == nil || len(reg.Scopes) == 0 {
			return nil, fmt.Errorf("invalid or duplicate registration %s", d.ID)
		}
		d.Provides = slices.Clone(d.Provides)
		d.Requires = slices.Clone(d.Requires)
		d.Optional = slices.Clone(d.Optional)
		reg.Scopes = slices.Clone(reg.Scopes)
		h.catalog[k] = d
		h.registrations[k] = reg
	}
	return h, nil
}

func uniqueID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(id[:])
}
func (h *Host) Revision() uint64 { h.mu.RLock(); defer h.mu.RUnlock(); return h.revision }

// DroppedEvents reports the number of events discarded because the event buffer was full.
func (h *Host) DroppedEvents() uint64 { return h.droppedEvents.Load() }

// Preview supersedes any previous uncommitted plan.
func (h *Host) Preview(ctx context.Context, data json.RawMessage) (contract.Plan, error) {
	h.change.Lock()
	defer h.change.Unlock()
	var p contract.Plan
	if h.closed {
		return p, errors.New("host closed")
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	g, err := plan.Build(data, h.revision, h.catalog)
	if err != nil {
		return p, err
	}
	for id, n := range g.Nodes {
		r := h.registrations[versionKey{n.Decl.ID, n.Decl.Release}]
		if !slices.Contains(r.Scopes, n.Config.Scope) {
			return p, fmt.Errorf("%s: launch not permitted", id)
		}
		if r.Validate != nil {
			if err := r.Validate(slices.Clone(n.Config.Settings)); err != nil {
				return p, fmt.Errorf("%s.settings: %w", id, err)
			}
		} else {
			var settings map[string]any
			if json.Unmarshal(n.Config.Settings, &settings) != nil || len(settings) > 0 {
				return p, fmt.Errorf("%s.settings: no settings declared", id)
			}
		}
	}
	p = contract.Plan{ID: uniqueID(), BaseRevision: h.revision, Warnings: slices.Clone(g.Warnings)}
	replace := map[string]bool{}
	used := map[string]bool{}
	for _, id := range g.Order {
		used[id] = true
		n := g.Nodes[id]
		prev := h.active.slots[id]
		replace[id] = prev == nil || !reflect.DeepEqual(n, h.active.graph.Nodes[id]) || !prev.healthy()
		for _, dep := range n.Deps {
			if replace[dep] {
				replace[id] = true
			}
		}
		if replace[id] {
			action := "start"
			if prev != nil {
				action = "replace"
			}
			p.Changes = append(p.Changes, fmt.Sprintf("%s %s (%s %s %s)", action, id, n.Decl.ID, n.Decl.Release, n.Decl.Mode))
			for cap, target := range n.Deps {
				p.Changes = append(p.Changes, fmt.Sprintf("inject %s %s -> %s", id, cap, target))
			}
		}
		if n.Decl.Mode == "remote" {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s: remote destination %s (data class %s)", id, n.Decl.Entry, n.Decl.DataClass))
		}
	}
	for id := range h.active.slots {
		if !used[id] {
			p.Changes = append(p.Changes, "stop "+id)
		}
	}
	for k, target := range g.Routes {
		if h.active.graph.Routes[k] != target {
			p.Changes = append(p.Changes, fmt.Sprintf("bind %s:%s %s -> %s", k.Scope, k.Consumer, k.Capability, target))
		}
	}
	for k := range h.active.graph.Routes {
		if g.Routes[k] == "" {
			p.Changes = append(p.Changes, fmt.Sprintf("unbind %s:%s %s", k.Scope, k.Consumer, k.Capability))
		}
	}
	sort.Strings(p.Changes)
	h.pending = &pending{g, p.ID, h.revision, replace}
	return p, nil
}

func (h *Host) Apply(ctx context.Context, id string) (uint64, error) {
	h.change.Lock()
	defer h.change.Unlock()
	p := h.pending
	if h.closed || p == nil || p.id != id || p.revision != h.revision {
		return h.revision, errors.New("expired plan")
	}
	h.pending = nil
	next := snapshot{p.graph, map[string]*slot{}}
	for _, key := range p.graph.Order {
		if err := ctx.Err(); err != nil {
			return h.revision, errors.Join(err, h.retire(next, h.active))
		}
		if !p.replace[key] {
			next.slots[key] = h.active.slots[key]
			continue
		}
		n := p.graph.Nodes[key]
		d := n.Decl
		h.generation++
		spec := contract.Spec{PluginID: d.ID, Release: d.Release, InstanceID: key, Generation: h.generation, Mode: d.Mode, EntryRef: d.Entry, Provides: slices.Clone(d.Provides), Settings: slices.Clone(n.Config.Settings)}
		spec.Dependencies = maps.Clone(n.Deps)
		spec.DataClass = d.DataClass
		deps := map[contract.Capability]*slot{}
		for cap, dep := range n.Deps {
			deps[cap] = next.slots[dep]
		}
		caller := &bound{host: h, scope: n.Config.Scope, principal: key, deps: deps}
		start, cancel := context.WithTimeout(ctx, h.opts.StartTimeout)
		inst, err := startInstance(start, h.registrations[versionKey{d.ID, d.Release}].Runtime, spec, caller)
		if err == nil {
			err = start.Err()
		}
		cancel()
		if inst != nil {
			next.slots[key] = &slot{spec: spec, inst: inst, caller: caller}
		} else {
			caller.revoked.Store(true)
		}
		if err != nil || inst == nil {
			if err == nil {
				err = errors.New("empty instance")
			}
			return h.revision, errors.Join(fmt.Errorf("start %s: %w", key, err), h.retire(next, h.active))
		}
	}
	for key, s := range next.slots {
		if !s.healthy() {
			return h.revision, errors.Join(fmt.Errorf("%s not ready", key), h.retire(next, h.active))
		}
	}
	if err := ctx.Err(); err != nil {
		return h.revision, errors.Join(err, h.retire(next, h.active))
	}
	return h.publish(next, nil)
}
func startInstance(ctx context.Context, r contract.Runtime, s contract.Spec, c contract.Caller) (inst contract.Instance, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("plugin start panic")
		}
	}()
	return r.Start(ctx, s, c)
}

func (h *Host) publish(next snapshot, closing *string) (uint64, error) {
	h.mu.Lock()
	old := h.active
	h.active = next
	h.revision++
	h.pending = nil
	if closing != nil {
		// A closing child may be using a service owned by its parent.
		for _, s := range old.slots {
			s.mu.Lock()
			if s.busy && plan.Within(s.callerScope, *closing) {
				s.cancel()
			}
			s.mu.Unlock()
		}
	}
	h.mu.Unlock()
	if err := h.retire(old, next); err != nil {
		return h.revision, fmt.Errorf("revision committed, cleanup: %w", err)
	}
	return h.revision, nil
}
func (h *Host) retire(old, keep snapshot) error {
	var errs []error
	for i := len(old.graph.Order) - 1; i >= 0; i-- {
		id := old.graph.Order[i]
		s := old.slots[id]
		if s == nil || keep.slots[id] == s {
			continue
		}
		if err := s.stop(h.opts.StopTimeout); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func (h *Host) CloseScope(ctx context.Context, scope string) error {
	if !plan.Scope(scope) {
		return errors.New("invalid scope")
	}
	return h.close(ctx, scope)
}
func (h *Host) Close(ctx context.Context) error { return h.close(ctx, "") }
func (h *Host) close(ctx context.Context, scope string) error {
	h.change.Lock()
	defer h.change.Unlock()
	if h.closed {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	old := h.active
	g := &plan.Graph{Nodes: map[string]*plan.Node{}, Routes: map[plan.Key]string{}}
	next := snapshot{g, map[string]*slot{}}
	for _, id := range old.graph.Order {
		if !plan.Within(old.graph.Nodes[id].Config.Scope, scope) {
			g.Order = append(g.Order, id)
			g.Nodes[id] = old.graph.Nodes[id]
			next.slots[id] = old.slots[id]
		}
	}
	for k, v := range old.graph.Routes {
		if !plan.Within(k.Scope, scope) {
			g.Routes[k] = v
		}
	}
	if scope == "" {
		h.closed = true
	}
	if scope != "" && len(next.slots) == len(old.slots) && len(g.Routes) == len(old.graph.Routes) {
		return nil
	}
	_, err := h.publish(next, &scope)
	return err
}

type Status struct {
	Instance, Plugin, Release, Mode string
	Generation                      uint64
	Ready                           bool
}

func (h *Host) Instances() []Status {
	h.mu.RLock()
	current := h.active
	h.mu.RUnlock()
	var out []Status
	for _, id := range current.graph.Order {
		s := current.slots[id]
		out = append(out, Status{id, s.spec.PluginID, s.spec.Release, s.spec.Mode, s.spec.Generation, s.healthy()})
	}
	return out
}

func (h *Host) Caller(scope, consumer string) contract.Caller {
	return &bound{host: h, scope: scope, principal: consumer}
}
