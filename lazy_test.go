package wukor_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
)

var lazyConfig = bytes.Replace(config, []byte(`"release":"1"`), []byte(`"release":"1","lazy":true`), 1)

func applyConfig(t *testing.T, h *wukor.Host, data []byte) {
	t.Helper()
	p, err := h.Preview(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
}

func lazyHost(t *testing.T, reg wukor.Registration, guard contract.Guard) *wukor.Host {
	t.Helper()
	h, err := wukor.New(wukor.Options{Plugins: []wukor.Registration{reg}, Guards: []contract.Guard{guard}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	applyConfig(t, h, lazyConfig)
	return h
}

func TestLazyGuardsBusyAndReuse(t *testing.T) {
	var starts, stops atomic.Int32
	var deny atomic.Bool
	deny.Store(true)
	entered, release := make(chan struct{}), make(chan struct{})
	reg := registration(nil)
	reg.Runtime = native.Factory(func(c context.Context, _ contract.Spec, _ contract.Caller) (contract.Instance, error) {
		if starts.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-c.Done():
			return nil, c.Err()
		}
		return instance{Handler: func(_ context.Context, q contract.Request) (json.RawMessage, error) { return q.Input, nil }, stop: func() { stops.Add(1) }}, nil
	})
	h := lazyHost(t, reg, contract.GuardFunc(func(context.Context, contract.CallMeta) error {
		if deny.Load() {
			return errors.New("denied")
		}
		return nil
	}))
	c := h.Caller("/s", "user")
	call := func() contract.Result { return c.Call(ctx, "foo.v1", []byte("1")) }
	before := h.Instances()[0]
	if !before.Deferred || before.Ready || call().Code != "DENIED" || c.Call(ctx, "foo.v1", nil).Code != "INVALID_INPUT" || starts.Load() != 0 {
		t.Fatal(before, starts.Load())
	}
	deny.Store(false)
	done := make(chan contract.Result, 1)
	go func() { done <- call() }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no startup")
	}
	if r := call(); r.Code != "BUSY" || h.Instances()[0].Ready {
		t.Fatal(r)
	}
	close(release)
	if r := <-done; r.Code != "OK" {
		t.Fatal(r)
	}
	applyConfig(t, h, bytes.Replace(lazyConfig, []byte("revision\":0"), []byte("revision\":1"), 1))
	after := h.Instances()[0]
	if !after.Ready || after.Deferred || before.Generation != after.Generation || call().Code != "OK" || starts.Load() != 1 {
		t.Fatal(after)
	}
	if err := h.Close(ctx); err != nil || stops.Load() != 1 {
		t.Fatal(err, stops.Load())
	}
}

func TestLazyRetryAndCleanup(t *testing.T) {
	var attempts, stops int
	reg := registration(nil)
	reg.Runtime = native.Factory(func(_ context.Context, s contract.Spec, _ contract.Caller) (contract.Instance, error) {
		attempts++
		if attempts == 1 {
			s.Settings[0] = 'x'
			return instance{stop: func() { stops++ }}, errors.New("failed")
		}
		return native.Handler(func(context.Context, contract.Request) (json.RawMessage, error) { return s.Settings, nil }), nil
	})
	h := lazyHost(t, reg, allow)
	c := h.Caller("/s", "user")
	if r := c.Call(ctx, "foo.v1", []byte("{}")); r.Code != "UNAVAILABLE" || r.Outcome != contract.NotSent || !h.Instances()[0].Deferred || stops != 1 {
		t.Fatal(r)
	}
	if r := c.Call(ctx, "foo.v1", []byte("{}")); r.Code != "OK" || string(r.Output) != "{}" || attempts != 2 {
		t.Fatal(r)
	}
}

func TestCloseColdAndStarting(t *testing.T) {
	var starts atomic.Int32
	entered := make(chan struct{})
	reg := registration(nil)
	reg.Runtime = native.Factory(func(c context.Context, _ contract.Spec, _ contract.Caller) (contract.Instance, error) {
		starts.Add(1)
		close(entered)
		<-c.Done()
		return nil, c.Err()
	})
	h := lazyHost(t, reg, allow)
	if err := h.CloseScope(ctx, "/s"); err != nil || starts.Load() != 0 {
		t.Fatal(err, starts.Load())
	}
	h = lazyHost(t, reg, allow)
	done := make(chan contract.Result, 1)
	go func() { done <- h.Caller("/s", "user").Call(ctx, "foo.v1", []byte("{}")) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no startup")
	}
	if err := h.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.Code != "CANCELED" || r.Outcome != contract.NotSent {
		t.Fatal(r)
	}
}

func TestLazyDependencyPaths(t *testing.T) {
	provider := registration(func(_ context.Context, q contract.Request) (json.RawMessage, error) { return q.Input, nil })
	consumer := registration(nil)
	consumer.Plugin.ID = "wrapper"
	consumer.Plugin.Provides = []contract.Capability{"wrap.v1"}
	consumer.Plugin.Requires = provider.Plugin.Provides
	consumer.Runtime = native.Factory(func(_ context.Context, _ contract.Spec, deps contract.Caller) (contract.Instance, error) {
		return native.Handler(func(c context.Context, q contract.Request) (json.RawMessage, error) {
			if string(q.Input) == "0" {
				return q.Input, nil
			}
			return deps.Call(c, "foo.v1", q.Input).Output, nil
		}), nil
	})
	h, err := wukor.New(wukor.Options{Plugins: []wukor.Registration{provider, consumer}, Guards: []contract.Guard{allow}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	cfg := contract.Config{
		Instances: []contract.ConfigInstance{{Scope: "/s", Name: "provider", Plugin: "plugin", Release: "1"}, {Scope: "/s", Name: "consumer", Plugin: "wrapper", Release: "1", Lazy: true}},
		Bindings:  []contract.Binding{{Scope: "/s", Consumer: "user", Capability: "wrap.v1"}},
	}
	apply := func() {
		cfg.Revision = h.Revision()
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		applyConfig(t, h, data)
	}
	apply()
	if got := h.Instances(); !got[0].Deferred || !got[1].Deferred {
		t.Fatal(got)
	}
	caller := h.Caller("/s", "user")
	if r := caller.Call(ctx, "wrap.v1", []byte("0")); r.Code != "OK" || !h.Instances()[0].Deferred {
		t.Fatal(r)
	}
	if r := caller.Call(ctx, "wrap.v1", []byte("1")); string(r.Output) != "1" || !h.Instances()[0].Ready {
		t.Fatal(r)
	}
	cfg.Bindings = append(cfg.Bindings, contract.Binding{Scope: "/s", Consumer: "user", Capability: "foo.v1"})
	apply()
	if got := h.Instances(); !got[0].Ready || !got[1].Deferred {
		t.Fatal(got)
	}
	cfg.Instances[0].Lazy = true
	cfg.Instances[1].Lazy = false
	apply()
	if got := h.Instances(); !got[0].Deferred || !got[1].Ready {
		t.Fatal(got)
	}
}
