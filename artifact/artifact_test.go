package artifact_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/artifact"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
)

func TestPinnedLazyDownload(t *testing.T) {
	var hits, starts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			fmt.Fprint(w, "bad")
			return
		}
		fmt.Fprint(w, "123")
	}))
	defer server.Close()
	rt, err := artifact.New(artifact.Source{URL: server.URL, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("123"))), Transport: server.Client().Transport}, func(data []byte) contract.Runtime {
		return native.Factory(func(context.Context, contract.Spec, contract.Caller) (contract.Instance, error) {
			starts.Add(1)
			return native.Handler(func(context.Context, contract.Request) (json.RawMessage, error) { return data, nil }), nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var denied atomic.Bool
	denied.Store(true)
	h, err := wukor.New(wukor.Options{
		Guards: []contract.Guard{contract.GuardFunc(func(context.Context, contract.CallMeta) error {
			if denied.Load() {
				return errors.New("denied")
			}
			return nil
		})},
		Plugins: []wukor.Registration{{Plugin: contract.Declaration{ID: "demo", Release: "1", Mode: "native", Entry: "demo", Provides: []contract.Capability{"demo.v1"}}, Runtime: rt, Scopes: []string{"/a", "/b"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defer h.Close(ctx)
	p, err := h.Preview(ctx, []byte(`{"revision":0,"instances":[
  {"scope":"/a","name":"demo","plugin":"demo","release":"1","lazy":true},
  {"scope":"/b","name":"demo","plugin":"demo","release":"1","lazy":true}],
  "bindings":[{"scope":"/a","consumer":"user","capability":"demo.v1"},
  {"scope":"/b","consumer":"user","capability":"demo.v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	call := func(scope string) contract.Result { return h.Caller(scope, "user").Call(ctx, "demo.v1", []byte("{}")) }
	if call("/a").Code != "DENIED" || hits.Load() != 0 {
		t.Fatal("download before authorization")
	}
	denied.Store(false)
	if r := call("/a"); r.Code != "UNAVAILABLE" || r.Outcome != contract.NotSent || starts.Load() != 0 || hits.Load() != 1 {
		t.Fatal(r)
	}
	for _, scope := range []string{"/a", "/b", "/a"} {
		if r := call(scope); r.Code != "OK" || string(r.Output) != "123" {
			t.Fatal(r)
		}
	}
	if hits.Load() != 2 || starts.Load() != 2 {
		t.Fatal(hits.Load(), starts.Load())
	}
}

func TestArtifactLimits(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/large", 302)
			return
		}
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "123")
	}))
	defer srv.Close()
	src := artifact.Source{URL: srv.URL, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("123"))), Transport: srv.Client().Transport, MaxBytes: 2}
	build := func([]byte) contract.Runtime { t.Fatal("unverified bytes"); return nil }
	for _, path := range []string{"/redirect", "/large"} {
		src.URL = srv.URL + path
		rt, err := artifact.New(src, build)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = rt.Start(context.Background(), contract.Spec{}, nil); err == nil {
			t.Fatal(path)
		}
	}
	if hits.Load() != 2 {
		t.Fatal("redirect followed")
	}
	src.URL = "http://example.org"
	if _, err := artifact.New(src, build); err == nil {
		t.Fatal("plain HTTP allowed")
	}
	src.URL = srv.URL
	src.SHA256 = ""
	if _, err := artifact.New(src, build); err == nil {
		t.Fatal("missing pin allowed")
	}
}
