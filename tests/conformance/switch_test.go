package conformance

import (
	"context"
	"encoding/json"
	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/examples/redact"
	"github.com/ablozhou/wukor/runtime/process"
	"os"
	"reflect"
	"testing"
	"time"
)

var ctx = context.Background()

func options(t *testing.T) wukor.Options {
	t.Helper()
	opts, err := redact.Options("../..", true)
	if err != nil {
		t.Fatal(err)
	}
	return opts
}
func host(t *testing.T, opts wukor.Options) *wukor.Host {
	t.Helper()
	h, err := wukor.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return h
}
func plan(t *testing.T, h *wukor.Host, name string) contract.Plan {
	t.Helper()
	data, err := os.ReadFile("../../examples/redact/config/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.Preview(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func apply(t *testing.T, h *wukor.Host, name string) {
	t.Helper()
	p := plan(t, h, name)
	if _, err := h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Apply(ctx, p.ID); err == nil {
		t.Fatal("reused plan")
	}
}
func TestSwitch(t *testing.T) {
	h := host(t, options(t))
	a, b := h.Caller("/app/a", "exporter"), h.Caller("/app/b", "exporter")
	apply(t, h, "shared")
	original := h.Instances()
	apply(t, h, "split")
	if len(h.Instances()) != 2 {
		t.Fatal(h.Instances())
	}
	for _, item := range []struct{ input, output string }{
		{"", ""}, {"ref=1234", "ref=[MASK]"}, {"\u4e2d\u658712 abc7", "\u4e2d\u6587[MASK] abc[MASK]"}, {"x\ny9", "x\ny[MASK]"},
	} {
		raw, _ := json.Marshal(map[string]string{"text": item.input})
		for _, c := range []contract.Caller{a, b} {
			r := c.Call(ctx, redact.Cap, raw)
			var out map[string]string
			if r.Code != "OK" || r.Outcome != contract.Completed || json.Unmarshal(r.Output, &out) != nil || out["text"] != item.output {
				t.Fatalf("%+v", r)
			}
		}
	}
	for _, c := range []contract.Caller{a, b} {
		for _, payload := range [][]byte{[]byte(`{"text":"a","text":"b"}`), make([]byte, contract.MaxPayload+1)} {
			if r := c.Call(ctx, redact.Cap, payload); r.Code != "INVALID_INPUT" || r.Outcome != contract.NotSent {
				t.Fatal(r)
			}
		}
	}
	if err := h.CloseScope(ctx, "/app/b"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, h.Instances()) {
		t.Fatal(h.Instances())
	}
	if r := b.Call(ctx, redact.Cap, []byte("{}")); r.Code != "UNAVAILABLE" {
		t.Fatal(r)
	}
	if r := a.Call(ctx, redact.Cap, []byte(`{"text":"a"}`)); r.Code != "OK" {
		t.Fatal(r)
	}
}
func TestBadHandshake(t *testing.T) {
	opts := options(t)
	opts.Plugins[1].Plugin.Provides = append(opts.Plugins[1].Plugin.Provides, "unexpected.v1")
	h := host(t, opts)
	apply(t, h, "shared")
	before := h.Instances()
	p := plan(t, h, "split")
	if _, err := h.Apply(ctx, p.ID); err == nil {
		t.Fatal("unexpected success")
	}
	if h.Revision() != 1 || !reflect.DeepEqual(before, h.Instances()) {
		t.Fatal("rollback failed")
	}
	if r := h.Caller("/app/b", "exporter").Call(ctx, redact.Cap, []byte(`{"text":"abc"}`)); r.Code != "OK" {
		t.Fatal(r)
	}
}
func TestLazyProcess(t *testing.T) {
	for _, name := range []string{"ready", "bad_handshake"} {
		t.Run(name, func(t *testing.T) {
			opts := options(t)
			if name == "bad_handshake" {
				opts.Plugins[1].Plugin.Provides = append(opts.Plugins[1].Plugin.Provides, "unexpected.v1")
			}
			h := host(t, opts)
			p, err := h.Preview(ctx, []byte(`{"revision":0,
				"instances":[{"scope":"/app/b","name":"worker","plugin":"example.mask-py","release":"1.0.0","lazy":true}],
				"bindings":[{"scope":"/app/b","consumer":"exporter","capability":"text.redact.v1"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = h.Apply(ctx, p.ID); err != nil || !h.Instances()[0].Deferred {
				t.Fatal(err, h.Instances())
			}
			r := h.Caller("/app/b", "exporter").Call(ctx, redact.Cap, []byte(`{"text":"ref=123"}`))
			if name == "bad_handshake" {
				if r.Code != "UNAVAILABLE" || r.Outcome != contract.NotSent || h.Revision() != 1 || !h.Instances()[0].Deferred {
					t.Fatal(r, h.Instances())
				}
				return
			}
			var out struct{ Text string }
			if r.Code != "OK" || json.Unmarshal(r.Output, &out) != nil || out.Text != "ref=[MASK]" || !h.Instances()[0].Ready {
				t.Fatal(r, h.Instances())
			}
		})
	}
}

func TestProcessFaults(t *testing.T) {
	for _, tt := range []struct{ name, action, code string }{
		{"exit", "sys.exit(9)", "UNAVAILABLE"},
		{"bad_frame", "print('not-json',flush=True)", "PROTOCOL"},
		{"wrong_id", `print('{"type":"result","id":"stale","code":"OK","output":{}}',flush=True)`, "PROTOCOL"},
		{"hang", "time.sleep(30)", "DEADLINE"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := options(t)
			rt := opts.Plugins[1].Runtime.(process.Runtime)
			rt.Args = []string{"-S", "-u", "-c", `import json,sys,time
h=json.loads(input())
print(json.dumps(dict(type="ready",wire=1,session=h["session"],generation=h["generation"],plugin="example.mask-py",release="1.0.0",provides=["text.redact.v1"])))
input()
print('{"type":"configured"}')
input()
` + tt.action}
			opts.Plugins[1].Runtime = rt
			h := host(t, opts)
			apply(t, h, "shared")
			apply(t, h, "split")
			limited, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			r := h.Caller("/app/b", "exporter").Call(limited, redact.Cap, []byte("{}"))
			if r.Code != tt.code || r.Outcome != contract.Unknown {
				t.Fatal(r)
			}
			if r := h.Caller("/app/a", "exporter").Call(ctx, redact.Cap, []byte(`{"text":"ok"}`)); r.Code != "OK" {
				t.Fatal(r)
			}
		})
	}
}
