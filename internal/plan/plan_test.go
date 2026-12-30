package plan

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ablozhou/wukor/contract"
)

func TestCapabilityVersions(t *testing.T) {
	d := contract.Declaration{ID: "demo", Release: "2.3.0", Mode: "native", Entry: "demo",
		Provides: []contract.Capability{"echo.v1", "text.redact.v12"}}
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []contract.Capability{"echo@1", "echo", ".v1", "echoXv1", "echo.v0", "echo.v01", "echo.v1.0", "echo.v1\n"} {
		d.Requires = []contract.Capability{invalid}
		if Validate(d) == nil {
			t.Errorf("accepted dependency %q", invalid)
		}
	}
}

func TestGraph(t *testing.T) {
	cap := func(s string) []contract.Capability { return []contract.Capability{contract.Capability(s + ".v1")} }
	cat := Catalog{}
	cfg := contract.Config{Bindings: []contract.Binding{{Scope: "/app", Consumer: "client", Capability: "a.v1"}}}
	for _, id := range []string{"a", "b", "c"} {
		d := contract.Declaration{ID: id, Release: "1", Provides: cap(id)}
		switch id {
		case "a":
			d.Requires = cap("b")
		case "b":
			d.Requires = cap("c")
		case "c":
			d.Optional = cap("x")
		}
		cat[[2]string{id, "1"}] = d
		cfg.Instances = append(cfg.Instances, contract.ConfigInstance{Scope: "/app", Name: id, Plugin: id, Release: "1"})
	}
	build := func() (*Graph, error) {
		data, _ := json.Marshal(cfg)
		return Build(data, 0, cat)
	}
	for range 100 {
		g, err := build()
		if err != nil || !reflect.DeepEqual(g.Order, []string{"/app#c", "/app#b", "/app#a"}) || len(g.Warnings) != 1 {
			t.Fatalf("%+v %v", g, err)
		}
		slices.Reverse(cfg.Instances)
	}
	c := cat[[2]string{"c", "1"}]
	c.Requires = cap("a")
	cat[[2]string{"c", "1"}] = c
	if _, err := build(); err == nil || !strings.Contains(err.Error(), "/app#a -> /app#b -> /app#c -> /app#a") {
		t.Fatal(err)
	}
	c.Requires = nil
	cat[[2]string{"c", "1"}] = c
	cfg.Instances = append(cfg.Instances, contract.ConfigInstance{Scope: "/app", Name: "second", Plugin: "c", Release: "1"})
	if _, err := build(); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	cfg.Instances[3].Scope = "/app/private"
	if _, err := build(); err != nil {
		t.Fatal(err)
	}
	cfg.Bindings[0].Target = "/app/private#second"
	cfg.Bindings[0].Capability = "c.v1"
	if _, err := build(); err == nil {
		t.Fatal("parent gained access to private child")
	}
}
func TestRejectConfig(t *testing.T) {
	for _, data := range []string{`null`, `{"bogus":false}`, `{"instances":[],"instances":[],"bindings":[]}`, `{"bindings":[],"instances":[]}{}`} {
		if _, err := Build([]byte(data), 0, nil); err == nil {
			t.Fatal(data)
		}
	}
}

func TestRemoteDeclaration(t *testing.T) {
	d := contract.Declaration{ID: "service", Release: "1", Mode: "remote", DataClass: "public", Provides: []contract.Capability{"echo.v1"}}
	for _, endpoint := range []string{"http://insecure", "https://token@example.org", "https://example.org?key=x", "https://example.org#x", "https:///missing"} {
		d.Entry = endpoint
		if Validate(d) == nil {
			t.Fatal(endpoint)
		}
	}
	d.Entry = "https://example.org/echo"
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
	d.Optional = []contract.Capability{"other.v1"}
	if Validate(d) == nil {
		t.Fatal("remote dependency ignored")
	}
	d.Optional = nil
	d.DataClass = ""
	if Validate(d) == nil {
		t.Fatal("missing data class")
	}
}

func TestPrivateSelection(t *testing.T) {
	cat := Catalog{
		{"wrap", "1"}: {ID: "wrap", Provides: []contract.Capability{"wrap.v1"}, Requires: []contract.Capability{"echo.v1"}},
		{"echo", "1"}: {ID: "echo", Provides: []contract.Capability{"echo.v1"}},
	}
	cfg := contract.Config{Instances: []contract.ConfigInstance{
		{Scope: "/s", Name: "wrapper", Plugin: "wrap", Release: "1"},
		{Scope: "/s", Name: "one", Plugin: "echo", Release: "1"},
		{Scope: "/s", Name: "two", Plugin: "echo", Release: "1"},
		{Scope: "/s/child", Name: "hidden", Plugin: "echo", Release: "1"},
	}, Bindings: []contract.Binding{{Scope: "/s", Consumer: "client", Capability: "wrap.v1"}}}
	build := func(cap contract.Capability, target string) (*Graph, error) {
		cfg.Instances[0].Dependencies = map[contract.Capability]string{cap: target}
		data, _ := json.Marshal(cfg)
		return Build(data, 0, cat)
	}
	for _, target := range []string{"", "/s#absent", "/s/child#hidden"} {
		if _, err := build("echo.v1", target); err == nil {
			t.Fatal(target)
		}
	}
	if _, err := build("other.v1", "/s#one"); err == nil {
		t.Fatal("undeclared")
	}
	g, err := build("echo.v1", "/s#one")
	if err != nil || len(g.Routes) != 1 || !slices.Equal(g.Order, []string{"/s#one", "/s#wrapper"}) {
		t.Fatal(g, err)
	}
	cfg.Bindings = append(cfg.Bindings, contract.Binding{Scope: "/s", Consumer: "wrapper", Capability: "echo.v1", Target: "/s#two"})
	if _, err := build("echo.v1", "/s#one"); err == nil {
		t.Fatal("conflicting targets")
	}
}
