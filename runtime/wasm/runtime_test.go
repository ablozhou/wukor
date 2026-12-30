//go:build wazero

package wasm

import (
	"bytes"
	"context"
	"crypto/x509"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/remote"
)

func TestWazero(t *testing.T) {
	ctx := context.Background()
	s := contract.Spec{Mode: "wasm", Provides: []contract.Capability{"wrap.v1"}}
	q := contract.Request{Capability: "wrap.v1", Input: []byte("42")}
	for _, bad := range []Runtime{
		{Module: []byte("invalid")},
		{Module: forwardingModule(), MaxMemoryPages: 1},
		{Module: bytes.Replace(forwardingModule(), []byte("wukor_buffer"), []byte("bogus_buffer"), 1)},
		{Module: bytes.Replace(forwardingModule(), []byte("wukor"), []byte("other"), 1)},
	} {
		if i, err := bad.Start(ctx, s, nil); err == nil {
			i.Stop(ctx)
			t.Fatal("invalid guest started")
		}
	}
	e := new(echo)
	i, err := (Runtime{Module: forwardingModule(), MaxHostCalls: 1}).Start(ctx, s, e)
	if err != nil {
		t.Fatal(err)
	}
	defer i.Stop(ctx)
	for range 2 {
		if r := i.Invoke(ctx, q); r.Code != "OK" || string(r.Output) != "42" {
			t.Fatal(r)
		}
	}
	if e.calls != 2 {
		t.Fatal(e.calls)
	}
	for _, tc := range []struct {
		name   string
		module []byte
		code   string
	}{
		{"trap", module(0), "EXECUTION"},
		{"loop", module(3, 0x40, 0x0c, 0, 0x0b, 0x00), "DEADLINE"},
		{"invalid JSON", module(0x42, 1), "PROTOCOL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i, err := (Runtime{Module: tc.module}).Start(ctx, s, e)
			if err != nil {
				t.Fatal(err)
			}
			defer i.Stop(ctx)
			limited, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()
			r := i.Invoke(limited, q)
			if r.Code != tc.code || r.Outcome != contract.Unknown || i.(contract.Health).Alive() {
				t.Fatal(r)
			}
		})
	}
}

func TestWasmToRemote(t *testing.T) {
	ctx := context.Background()
	d := contract.Declaration{ID: "echo", Release: "1", Mode: "remote", DataClass: "public", Provides: []contract.Capability{"echo.v1"}}
	service := httptest.NewTLSServer(remote.Handler(d, "demo", func(_ context.Context, q contract.Request) contract.Result {
		return contract.Result{Outcome: contract.Completed, Code: "OK", Output: q.Input}
	}))
	defer service.Close()
	roots := x509.NewCertPool()
	roots.AddCert(service.Certificate())
	d.Entry = service.URL
	h, err := wukor.New(wukor.Options{
		Guards: []contract.Guard{contract.GuardFunc(func(context.Context, contract.CallMeta) error { return nil })},
		Plugins: []wukor.Registration{
			{Plugin: d, Runtime: remote.Runtime{Token: "demo", RootCAs: roots}, Scopes: []string{"/s"}},
			{Plugin: contract.Declaration{ID: "wrap", Release: "1", Mode: "wasm", Entry: "wrap.wasm",
				Provides: []contract.Capability{"wrap.v1"}, Requires: d.Provides},
				Runtime: Runtime{Module: forwardingModule()}, Scopes: []string{"/s"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	p, err := h.Preview(ctx, []byte(`{"revision":0,"instances":[
		{"scope":"/s","name":"wrap","plugin":"wrap","release":"1"},
		{"scope":"/s","name":"echo","plugin":"echo","release":"1"}],
		"bindings":[{"scope":"/s","consumer":"client","capability":"wrap.v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	r := h.Caller("/s", "client").Call(ctx, "wrap.v1", []byte("42"))
	if r.Code != "OK" || string(r.Output) != "42" {
		t.Fatal(r)
	}
}
