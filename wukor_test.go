package wukor_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
)

var ctx = context.Background()
var allow = contract.GuardFunc(func(context.Context, contract.CallMeta) error { return nil })
var config = []byte(`{"revision":0,"instances":[{"scope":"/s","name":"x","plugin":"plugin","release":"1"}],"bindings":[{"scope":"/s","consumer":"user","capability":"foo.v1"}]}`)

func registration(handler native.Handler) wukor.Registration {
	return wukor.Registration{Plugin: contract.Declaration{ID: "plugin", Release: "1", Mode: "native", Entry: "native", Provides: []contract.Capability{"foo.v1"}},
		Runtime: native.Factory(func(context.Context, contract.Spec, contract.Caller) (contract.Instance, error) { return handler, nil }), Scopes: []string{"/s"}}
}
func start(t *testing.T, reg wukor.Registration, guards ...contract.Guard) *wukor.Host {
	t.Helper()
	h, err := wukor.New(wukor.Options{Plugins: []wukor.Registration{reg}, Guards: guards})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	p, err := h.Preview(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	return h
}
func TestExactCapabilityVersion(t *testing.T) {
	reg := registration(func(context.Context, contract.Request) (json.RawMessage, error) {
		return json.RawMessage("42"), nil
	})
	caller := start(t, reg, allow).Caller("/s", "user")
	for cap, code := range map[contract.Capability]string{"foo@1": "INVALID_INPUT", "foo.v2": "UNAVAILABLE", "foo.v1": "OK"} {
		if r := caller.Call(ctx, cap, []byte("{}")); r.Code != code || (code != "OK" && r.Outcome != contract.NotSent) {
			t.Errorf("call %q: %+v", cap, r)
		}
	}
}

func TestGuard(t *testing.T) {
	var runs atomic.Int32
	reg := registration(func(context.Context, contract.Request) (json.RawMessage, error) { runs.Add(1); return nil, nil })
	if _, err := wukor.New(wukor.Options{Plugins: []wukor.Registration{reg}}); err == nil {
		t.Fatal("missing guard")
	}
	deny := contract.GuardFunc(func(context.Context, contract.CallMeta) error { return errors.New("no") })
	late := contract.GuardFunc(func(context.Context, contract.CallMeta) error { runs.Add(1); return nil })
	h := start(t, reg, deny, late)
	result := h.Caller("/s", "user").Call(ctx, "foo.v1", []byte(`{"secret":"example"}`))
	if result.Code != "DENIED" || result.Outcome != contract.NotSent || runs.Load() != 0 {
		t.Fatal(result)
	}
	e := <-h.Events()
	if e.ID != result.RequestID || e.Target != "/s#x" || e.Code != "DENIED" {
		t.Fatal(e)
	}
}
func TestGuardDeadline(t *testing.T) {
	var runs atomic.Int32
	block := make(chan struct{})
	reg := registration(func(context.Context, contract.Request) (json.RawMessage, error) { runs.Add(1); return nil, nil })
	h := start(t, reg, contract.GuardFunc(func(context.Context, contract.CallMeta) error { <-block; return nil }))
	limited, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	result := h.Caller("/s", "user").Call(limited, "foo.v1", []byte("{}"))
	close(block)
	if result.Code != "DEADLINE" || result.Outcome != contract.NotSent {
		t.Fatal(result)
	}
	if err := h.Close(ctx); err != nil || runs.Load() != 0 {
		t.Fatal("call dispatched after timeout")
	}
}

func TestDroppedEventsCounted(t *testing.T) {
	reg := registration(func(context.Context, contract.Request) (json.RawMessage, error) {
		return []byte("{}"), nil
	})
	h := start(t, reg, allow)
	caller := h.Caller("/s", "user")
	for range 130 {
		if result := caller.Call(ctx, "foo.v1", []byte("{}")); result.Code != "OK" {
			t.Fatal(result)
		}
	}
	if got := h.DroppedEvents(); got != 2 {
		t.Fatalf("dropped events = %d, want 2", got)
	}
}

func TestBusyAndIsolation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	reg := registration(func(_ context.Context, r contract.Request) (json.RawMessage, error) {
		close(entered)
		<-release
		return r.Input, nil
	})
	h := start(t, reg, allow)
	c := h.Caller("/s", "user")
	done := make(chan contract.Result, 1)
	go func() { done <- c.Call(ctx, "foo.v1", []byte("{}")) }()
	<-entered
	if r := c.Call(ctx, "foo.v1", []byte("{}")); r.Code != "BUSY" {
		t.Fatal(r)
	}
	if r := h.Caller("/s/other", "user").Call(ctx, "foo.v1", []byte("{}")); r.Code != "UNAVAILABLE" {
		t.Fatal(r)
	}
	if err := h.CloseScope(ctx, "/s/other"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if r := <-done; r.Code != "OK" {
		t.Fatal(r)
	}
}

type instance struct {
	native.Handler
	stop func()
}

func (i instance) Stop(context.Context) error { i.stop(); return nil }

func TestRollbackOrder(t *testing.T) {
	var log []string
	var regs []wukor.Registration
	var instances []contract.ConfigInstance
	for _, id := range []string{"a", "b", "c"} {
		r := registration(nil)
		r.Plugin.ID = id
		r.Plugin.Provides = []contract.Capability{contract.Capability(id + ".v1")}
		if id != "a" {
			r.Plugin.Requires = []contract.Capability{contract.Capability(fmt.Sprintf("%c.v1", id[0]-1))}
		}
		instances = append(instances, contract.ConfigInstance{Scope: "/s", Name: id, Plugin: id, Release: "1"})
		r.Runtime = native.Factory(func(_ context.Context, s contract.Spec, c contract.Caller) (contract.Instance, error) {
			log = append(log, "start "+s.PluginID)
			if s.PluginID == "c" {
				return nil, errors.New("startup failure")
			}
			return instance{stop: func() { log = append(log, "stop "+s.PluginID) }}, nil
		})
		regs = append(regs, r)
	}
	h, err := wukor.New(wukor.Options{Plugins: regs, Guards: []contract.Guard{allow}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(contract.Config{Instances: instances, Bindings: []contract.Binding{{Scope: "/s", Consumer: "user", Capability: "c.v1"}}})
	p, err := h.Preview(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Apply(ctx, p.ID); err == nil {
		t.Fatal("expected failure")
	}
	if !slices.Equal(log, []string{"start a", "start b", "start c", "stop b", "stop a"}) || h.Revision() != 0 {
		t.Fatal(log)
	}
}
func TestScopeCycles(t *testing.T) {
	reg := registration(func(context.Context, contract.Request) (json.RawMessage, error) { return []byte("{}"), nil })
	h := start(t, reg, allow)
	for range 100 {
		if err := h.CloseScope(ctx, "/s"); err != nil || len(h.Instances()) != 0 {
			t.Fatal(err)
		}
		var cfg contract.Config
		if err := json.Unmarshal(config, &cfg); err != nil {
			t.Fatal(err)
		}
		cfg.Revision = h.Revision()
		data, _ := json.Marshal(cfg)
		p, err := h.Preview(ctx, data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = h.Apply(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
	}
}
