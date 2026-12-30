package wukor_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
)

func TestSwitchWhileBusy(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	reg := registration(nil)
	reg.Runtime = native.Factory(func(_ context.Context, s contract.Spec, _ contract.Caller) (contract.Instance, error) {
		return native.Handler(func(ctx context.Context, r contract.Request) (json.RawMessage, error) {
			if s.InstanceID == "/s#x" {
				close(entered)
				select {
				case <-release:
					return []byte("1"), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return []byte("2"), nil
		}), nil
	})
	h := start(t, reg, allow)
	c := h.Caller("/s", "user")
	result := make(chan contract.Result, 1)
	go func() { result <- c.Call(ctx, "foo.v1", []byte("{}")) }()
	<-entered
	p, err := h.Preview(ctx, []byte(`{"revision":1,"instances":[{"scope":"/s","name":"next","plugin":"plugin","release":"1"}],"bindings":[{"scope":"/s","consumer":"user","capability":"foo.v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := make(chan error, 1)
	go func() { _, err := h.Apply(ctx, p.ID); applied <- err }()
	deadline := time.Now().Add(time.Second)
	for h.Revision() != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	newer := c.Call(ctx, "foo.v1", []byte("{}"))
	close(release)
	older := <-result
	if err := <-applied; err != nil {
		t.Fatal(err)
	}
	if string(newer.Output) != "2" || string(older.Output) != "1" {
		t.Fatalf("old=%+v new=%+v", older, newer)
	}
}

func TestInjectedDependency(t *testing.T) {
	provider := registration(func(_ context.Context, q contract.Request) (json.RawMessage, error) { return q.Input, nil })
	consumer := registration(nil)
	consumer.Plugin.ID = "client"
	consumer.Plugin.Provides = []contract.Capability{"wrap.v1"}
	consumer.Plugin.Requires = []contract.Capability{"foo.v1"}
	consumer.Runtime = native.Factory(func(_ context.Context, _ contract.Spec, deps contract.Caller) (contract.Instance, error) {
		return native.Handler(func(ctx context.Context, r contract.Request) (json.RawMessage, error) {
			result := deps.Call(ctx, "foo.v1", r.Input)
			return result.Output, nil
		}), nil
	})
	h, err := wukor.New(wukor.Options{Plugins: []wukor.Registration{consumer, provider}, Guards: []contract.Guard{allow}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	p, err := h.Preview(ctx, []byte(`{"revision":0,"instances":[{"scope":"/s","name":"one","plugin":"client","release":"1"},{"scope":"/s","name":"two","plugin":"plugin","release":"1"}],"bindings":[{"scope":"/s","consumer":"user","capability":"wrap.v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	c := h.Caller("/s", "user")
	if r := c.Call(ctx, "wrap.v1", []byte("42")); string(r.Output) != "42" {
		t.Fatal(r)
	}
	if r := c.Call(ctx, "foo.v1", []byte("42")); r.Outcome != contract.NotSent {
		t.Fatal(r)
	}
}
