//go:build wazero

package wasm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ablozhou/wukor/artifact"
	"github.com/ablozhou/wukor/contract"
)

func TestDownloadedWasm(t *testing.T) {
	data := forwardingModule()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	rt, err := artifact.New(artifact.Source{
		URL: srv.URL, SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Transport: srv.Client().Transport,
	}, func(module []byte) contract.Runtime { return Runtime{Module: module} })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	inst, err := rt.Start(ctx, contract.Spec{Mode: "wasm", Provides: []contract.Capability{"wrap.v1"}}, new(echo))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Stop(ctx)
	if r := inst.Invoke(ctx, contract.Request{Capability: "wrap.v1", Input: []byte("42")}); r.Code != "OK" || string(r.Output) != "42" {
		t.Fatal(r)
	}
}
