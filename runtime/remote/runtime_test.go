package remote

import (
	"context"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ablozhou/wukor/contract"
	v1 "github.com/ablozhou/wukor/protocol/v1"
)

func TestRemoteFaults(t *testing.T) {
	for _, tc := range []struct{ name, body, code string }{
		{"id", `{"id":"old","code":"OK","output":1}`, "PROTOCOL"},
		{"duplicate", `{"id":"req","code":"OK","output":1,"output":2}`, "PROTOCOL"},
		{"incomplete", `{"id":"req","code":"OK"}`, "PROTOCOL"},
		{"oversize", strings.Repeat(" ", v1.MaxFrame+1), "PROTOCOL"},
		{"redirect", "", "UNAVAILABLE"},
		{"timeout", "", "DEADLINE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test" {
					w.WriteHeader(401)
					return
				}
				if r.Method == "GET" {
					io.WriteString(w, `{"wire":1,"plugin":"demo","release":"1","provides":["echo.v1"]}`)
					return
				}
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				switch tc.name {
				case "timeout":
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
				case "redirect":
					http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
				default:
					io.WriteString(w, tc.body)
				}
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			rt := Runtime{RootCAs: roots, Token: "bad"}
			s := contract.Spec{Mode: "remote", PluginID: "demo", Release: "1", Provides: []contract.Capability{"echo.v1"}, EntryRef: server.URL, DataClass: "public"}
			ctx := context.Background()
			if _, err := rt.Start(ctx, s, nil); err == nil {
				t.Fatal("bad token accepted")
			}
			rt.Token = "test"
			i, err := rt.Start(ctx, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer i.Stop(ctx)
			limited, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			defer cancel()
			q := contract.Request{ID: "req", Capability: "echo.v1", Input: []byte("1")}
			r := i.Invoke(limited, q)
			if r.Code != tc.code || r.Outcome != contract.Unknown || calls.Load() != 1 {
				t.Fatal(r, calls.Load())
			}
			i.Stop(ctx)
			if r := i.Invoke(ctx, q); r.Outcome != contract.NotSent || calls.Load() != 1 {
				t.Fatal(r, calls.Load())
			}
		})
	}
}
