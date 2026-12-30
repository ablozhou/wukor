package natsplugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/process"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func broker(t *testing.T, js bool) *nats.Conn {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoSigs: true, JetStream: js, StoreDir: t.TempDir()})
	check(t, err)
	go s.Start()
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("NATS startup timed out")
	}
	nc, err := nats.Connect(s.ClientURL())
	check(t, err)
	t.Cleanup(nc.Close)
	return nc
}

func open(t *testing.T, cfg Config, exe string) (contract.Caller, func()) {
	t.Helper()
	reg, err := New("/loomex", cfg)
	check(t, err)
	if exe != "" {
		file := filepath.Join(t.TempDir(), "config.json")
		data, err := json.Marshal(cfg)
		check(t, err)
		check(t, os.WriteFile(file, data, 0600))
		reg.Plugin.Mode = "process"
		reg.Runtime = process.Runtime{Path: exe, Args: []string{file}}
	}
	host, err := wukor.New(wukor.Options{Plugins: []wukor.Registration{reg}, Guards: []contract.Guard{contract.GuardFunc(func(context.Context, contract.CallMeta) error { return nil })}})
	check(t, err)
	closeHost := func() { check(t, host.Close(context.Background())) }
	t.Cleanup(closeHost)
	plan := contract.Config{Instances: []contract.ConfigInstance{{Name: "bus", Scope: "/loomex", Plugin: ID, Release: Release}}}
	for _, cap := range Capabilities() {
		plan.Bindings = append(plan.Bindings, contract.Binding{Scope: "/loomex", Consumer: "loomex", Capability: cap})
	}
	data, err := json.Marshal(plan)
	check(t, err)
	p, err := host.Preview(t.Context(), data)
	check(t, err)
	_, err = host.Apply(t.Context(), p.ID)
	check(t, err)
	return host.Caller("/loomex", "loomex"), closeHost
}

func call(t *testing.T, c contract.Caller, cap contract.Capability, input string) string {
	t.Helper()
	r := c.Call(t.Context(), cap, json.RawMessage(input))
	if r.Outcome != contract.Completed || r.Code != "OK" {
		t.Fatalf("%s(%s): %+v", cap, input, r)
	}
	return string(r.Output)
}

func TestCore(t *testing.T) {
	nc := broker(t, false)
	_, err := nc.Subscribe("echo", func(m *nats.Msg) { _ = m.Respond(m.Data) })
	check(t, err)
	check(t, nc.Flush())
	cfg := Config{URL: nc.ConnectedUrl(), Subjects: map[string]Subject{
		"echo": {Request: true}, "live": {Publish: true, Receive: true},
	}}
	c, _ := open(t, cfg, "")
	for _, tc := range []struct {
		cap contract.Capability
		in  string
	}{
		{Publish, `{"subject":"echo","data":1}`},
		{Publish, `{"subject":"live","data":1,"stream":"foo"}`},
		{Publish, `{"subject":"live"}`},
		{Receive, `{"subject":">"}`},
		{Receive, `{"subject":"live","wait_ms":5001}`},
		{Ack, `{"subject":"live","receipt":"forged"}`},
	} {
		if r := c.Call(t.Context(), tc.cap, []byte(tc.in)); r.Code != "INVALID_INPUT" || r.Outcome != contract.NotSent {
			t.Fatalf("accepted %s: %+v", tc.in, r)
		}
	}
	if out := call(t, c, Request, `{"subject":"echo","data":{"a":1}}`); out != `{"data":{"a":1}}` {
		t.Fatal(out)
	}
	call(t, c, Publish, `{"subject":"live","data":null}`)
	if out := call(t, c, Receive, `{"subject":"live"}`); out != `{"data":null}` {
		t.Fatal(out)
	}
	if out := call(t, c, Receive, `{"subject":"live","wait_ms":20}`); out != "null" {
		t.Fatal(out)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if r := c.Call(ctx, Receive, []byte(`{"subject":"live","wait_ms":5000}`)); r.Code != "DEADLINE" {
		t.Fatal(r)
	}
}

func TestOfflineProcess(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "wukor-nats.exe")
	if out, err := exec.Command("go", "build", "-o", exe, "./cmd/wukor-nats").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	nc := broker(t, true)
	js, err := jetstream.New(nc)
	check(t, err)
	_, err = js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "MAIL", Subjects: []string{"mail.*"}})
	check(t, err)
	sender, stop := open(t, Config{URL: nc.ConnectedUrl(), Subjects: map[string]Subject{"mail.b": {Publish: true, Stream: "MAIL"}}}, "")
	const event = `{"subject":"mail.b","message_id":"study.42","data":"offline"}`
	call(t, sender, Publish, event)
	var repeated struct{ Duplicate bool }
	check(t, json.Unmarshal([]byte(call(t, sender, Publish, event)), &repeated))
	if !repeated.Duplicate {
		t.Fatal("duplicate event stored")
	}
	stop()
	_, err = js.Publish(t.Context(), "mail.other", []byte("123"))
	check(t, err)
	_, err = js.Publish(t.Context(), "mail.b", []byte("invalid JSON"))
	check(t, err)
	cfg := Config{URL: nc.ConnectedUrl(), Subjects: map[string]Subject{
		"mail.b": {Receive: true, Stream: "MAIL", Consumer: "reader", AckWaitMS: 800},
	}}
	const receive = `{"subject":"mail.b","wait_ms":3000}`
	ack := func(token string) string { return fmt.Sprintf(`{"subject":"mail.b","receipt":%q}`, token) }
	read := func(c contract.Caller) string {
		t.Helper()
		out := call(t, c, Receive, receive)
		var msg struct {
			Data     string
			Receipt  string
			Sequence int
		}
		check(t, json.Unmarshal([]byte(out), &msg))
		if msg.Data != "offline" || msg.Receipt == "" || msg.Sequence != 1 {
			t.Fatal(out)
		}
		return msg.Receipt
	}
	c, stop := open(t, cfg, exe)
	first := read(c)
	stop() // Exit without ack. The broker must redeliver to a fresh process.
	c, stop = open(t, cfg, exe)
	second := read(c)
	if r := c.Call(t.Context(), Ack, []byte(ack(first))); r.Code != "INVALID_INPUT" {
		t.Fatal(r)
	}
	call(t, c, Ack, ack(second))
	var bad struct {
		Invalid  bool
		Receipt  string
		Sequence int
	}
	check(t, json.Unmarshal([]byte(call(t, c, Receive, receive)), &bad))
	if !bad.Invalid || bad.Sequence != 3 || bad.Receipt == "" {
		t.Fatal(bad)
	}
	call(t, c, Ack, ack(bad.Receipt))
	stop()
	c, _ = open(t, cfg, exe)
	if out := call(t, c, Receive, `{"subject":"mail.b","wait_ms":80}`); out != "null" {
		t.Fatal(out)
	}
	// A second subscriber still sees the original event after the first has acknowledged it.
	cfg.Subjects["mail.b"] = Subject{Receive: true, Stream: "MAIL", Consumer: "audit"}
	audit, _ := open(t, cfg, "")
	call(t, audit, Ack, ack(read(audit)))
}

func TestInvalidGrants(t *testing.T) {
	for _, subjects := range []map[string]Subject{
		nil, {"*": {Receive: true}}, {"jobs.>": {Publish: true}}, {"a": {Receive: true, Stream: "S"}},
		{"a": {Request: true, Stream: "S"}}, {"a": {Receive: true, Consumer: "C"}},
	} {
		if _, err := New("/app", Config{URL: nats.DefaultURL, Subjects: subjects}); err == nil {
			t.Fatal(subjects)
		}
	}
}
