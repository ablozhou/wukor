package conformance

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
	"github.com/ablozhou/wukor/runtime/remote"
)

func TestPrivateInjectionSwitch(t *testing.T) {
	var calls atomic.Int32
	d := contract.Declaration{ID: "cloud", Release: "1", Mode: "remote", DataClass: "public", Provides: []contract.Capability{"echo.v1"}}
	server := httptest.NewTLSServer(remote.Handler(d, "test-token", func(c context.Context, q contract.Request) contract.Result {
		calls.Add(1)
		if _, ok := c.Deadline(); !ok {
			t.Error("missing remote deadline")
		}
		return contract.Result{Code: "OK", Outcome: contract.Completed, Output: q.Input}
	}))
	defer server.Close()
	d.Entry = server.URL
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	rt := remote.Runtime{Token: "test-token", RootCAs: roots}
	bad := d
	bad.Release = "2"
	var revoked contract.Caller
	var deny atomic.Bool
	opts := wukor.Options{
		Guards: []contract.Guard{contract.GuardFunc(func(_ context.Context, m contract.CallMeta) error {
			if m.Mode == "remote" && (deny.Load() || m.Destination != server.URL || m.DataClass != "public" || m.Principal != "/s#wrap") {
				return errors.New("egress denied")
			}
			return nil
		})},
		Plugins: []wukor.Registration{
			{Plugin: d, Runtime: rt, Scopes: []string{"/s"}},
			{Plugin: bad, Runtime: rt, Scopes: []string{"/s"}},
			{Plugin: contract.Declaration{ID: "local", Release: "1", Mode: "native", Entry: "local", Provides: d.Provides}, Runtime: native.Factory(func(context.Context, contract.Spec, contract.Caller) (contract.Instance, error) {
				return native.Handler(func(context.Context, contract.Request) (json.RawMessage, error) { return []byte("1"), nil }), nil
			}), Scopes: []string{"/s"}},
			{Plugin: contract.Declaration{ID: "wrap", Release: "1", Mode: "native", Entry: "wrap", Provides: []contract.Capability{"wrap.v1"}, Requires: d.Provides, Optional: []contract.Capability{"missing.v1"}}, Runtime: native.Factory(func(_ context.Context, s contract.Spec, deps contract.Caller) (contract.Instance, error) {
				if len(s.Dependencies) != 1 || s.Dependencies["echo.v1"] == "" {
					return nil, errors.New("missing binding")
				}
				if revoked == nil {
					revoked = deps
				}
				for _, cap := range []contract.Capability{"missing.v1", "wrap.v1"} {
					if deps.Call(ctx, cap, []byte("1")).Code != "UNAVAILABLE" {
						return nil, errors.New("unbound dependency accessible")
					}
				}
				return native.Handler(func(c context.Context, q contract.Request) (json.RawMessage, error) {
					r := deps.Call(c, "echo.v1", q.Input)
					if r.Code != "OK" {
						return nil, errors.New(r.Code)
					}
					return r.Output, nil
				}), nil
			}), Scopes: []string{"/s"}},
		},
	}
	h := host(t, opts)
	preview := func(target, release string) contract.Plan {
		cfg := fmt.Sprintf(`{"revision":%d,"instances":[
   {"scope":"/s","name":"wrap","plugin":"wrap","release":"1","dependencies":{"echo.v1":"/s#%s"}},
   {"scope":"/s","name":"local","plugin":"local","release":"1"},
   {"scope":"/s","name":"cloud","plugin":"cloud","release":"%s"}],
   "bindings":[{"scope":"/s","consumer":"user","capability":"wrap.v1"},
               {"scope":"/s","consumer":"keep","capability":"echo.v1","target":"/s#local"}]}`, h.Revision(), target, release)
		p, err := h.Preview(ctx, []byte(cfg))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(p.Changes, " "), "inject /s#wrap echo.v1 -> /s#"+target) {
			t.Fatal(p)
		}
		return p
	}
	user := h.Caller("/s", "user")
	check := func(want string) {
		t.Helper()
		if r := user.Call(ctx, "wrap.v1", []byte("42")); r.Code != "OK" || string(r.Output) != want {
			t.Fatalf("%+v", r)
		}
		if r := h.Caller("/s", "wrap").Call(ctx, "echo.v1", []byte("0")); r.Code != "UNAVAILABLE" {
			t.Fatal("private dependency exposed")
		}
	}
	if _, err := h.Apply(ctx, preview("local", "1").ID); err != nil {
		t.Fatal(err)
	}
	check("1")
	if _, err := h.Apply(ctx, preview("cloud", "2").ID); err == nil || h.Revision() != 1 {
		t.Fatal("failed handshake published")
	}
	check("1")
	p := preview("cloud", "1")
	if !strings.Contains(strings.Join(p.Warnings, " "), server.URL+" (data class public)") {
		t.Fatal(p)
	}
	if _, err := h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if r := revoked.Call(ctx, "echo.v1", []byte("1")); r.Code != "UNAVAILABLE" {
		t.Fatal("retired consumer kept its grant")
	}
	check("42")
	deny.Store(true)
	if r := user.Call(ctx, "wrap.v1", []byte("42")); r.Code != "EXECUTION" || calls.Load() != 1 {
		t.Fatal(r, calls.Load())
	}
	if err := h.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if b, err := rt.Start(ctx, contract.Spec{Mode: "remote", PluginID: d.ID, Release: d.Release, Provides: d.Provides, EntryRef: d.Entry, DataClass: d.DataClass}, nil); err != nil {
		t.Fatal("shared service stopped", err)
	} else {
		b.Stop(ctx)
	}
}
