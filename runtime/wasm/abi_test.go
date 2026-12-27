package wasm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/ablozhou/wukor/contract"
)

// Assemble a tiny guest without a WAT compiler. All section lengths fit one byte.
func module(body ...byte) []byte {
	b := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, data []byte) {
		b = append(b, id, byte(len(data)))
		b = append(b, data...)
	}
	section(1, []byte{3,
		0x60, 0, 1, 0x7f,
		0x60, 6, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 1, 0x7e,
		0x60, 6, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 1, 0x7f})
	section(2, []byte("\x01\x05wukor\x04call\x00\x02"))
	section(3, []byte{2, 0, 1})
	section(5, []byte{1, 0, 2})
	section(7, []byte("\x03\x06memory\x02\x00\x0cwukor_buffer\x00\x01\x0fwukor_invoke_v1\x00\x02"))
	code := []byte{2, 4, 0, 0x41, 16, 0x0b, byte(len(body) + 2), 0}
	section(10, append(append(code, body...), 0x0b))
	section(11, []byte("\x01\x00\x41\x08\x0b\x06echo@1"))
	return b
}

// call("echo@1", input, output[0:8]), then return the length at offset zero.
func forwardingModule() []byte {
	return module(0x41, 8, 0x41, 6, 0x20, 2, 0x20, 3, 0x41, 0, 0x41, 8, 0x10, 0, 0xad)
}

func TestGuestWithV8(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node not installed")
	}
	out, err := exec.Command(node, "-e", `
 const assert = require('node:assert/strict');
 const mod = new WebAssembly.Module(Buffer.from(process.argv[1], "hex"));
 const {exports: g} = new WebAssembly.Instance(mod, {wukor: {
   call(cp,cn,ip,n,op,limit) {
     const b=Buffer.from(g.memory.buffer);
     assert.equal(b.toString("utf8",cp,cp+cn),"echo@1");
     assert.equal(b.toString("utf8",ip,ip+n),"42");
     assert.ok(limit>=2);
     return b.write("43",op);
   }
 }});
 const p=g.wukor_buffer();
 const b=Buffer.from(g.memory.buffer);
 b.write("wrap@142{}",p);
 assert.equal(g.wukor_invoke_v1(p,6,p+6,2,p+8,2),2n);
 assert.equal(b.toString("utf8",0,2),"43");
 `, hex.EncodeToString(forwardingModule())).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

type testMemory []byte

func (m testMemory) Read(p, n uint32) ([]byte, bool) {
	if uint64(p)+uint64(n) > uint64(len(m)) {
		return nil, false
	}
	return m[p : p+n], true
}
func (m testMemory) Write(p uint32, b []byte) bool {
	dst, ok := m.Read(p, uint32(len(b)))
	if ok {
		copy(dst, b)
	}
	return ok
}

type echo struct{ calls int }

func (e *echo) Call(_ context.Context, cap contract.Capability, input json.RawMessage) contract.Result {
	e.calls++
	if cap != "echo@1" {
		return contract.Result{Code: "UNAVAILABLE", Outcome: contract.NotSent}
	}
	return contract.Result{Code: "OK", Outcome: contract.Completed, Output: input}
}

func TestBridge(t *testing.T) {
	m := make(testMemory, 64)
	q := contract.Request{Capability: "echo@1", Input: []byte("42")}
	args, ok := writeRequest(m, 16, q, []byte("{}"))
	if !ok || args[2] != 22 || string(m[16:26]) != "echo@142{}" {
		t.Fatal(args)
	}
	if _, ok = writeRequest(m, 60, q, nil); ok {
		t.Fatal("overflow")
	}
	e := new(echo)
	ctx := context.WithValue(context.Background(), invocationKey{}, &invocation{e, 3})
	if hostCall(ctx, m, 16, 6, 22, 2, 62, 8) != -2 || e.calls != 0 {
		t.Fatal("called before validating result buffer")
	}
	if hostCall(ctx, m, 16, 6, 22, 2, 32, 8) != 2 {
		t.Fatal("failed host call")
	}
	r := readResult(m, 32<<32|2)
	m[32] = '0'
	if r.Code != "OK" || string(r.Output) != "42" {
		t.Fatal(r)
	}
	if hostCall(ctx, m, 16, 6, 22, 2, 32, 1) != -4 || hostCall(ctx, m, 16, 6, 22, 2, 32, 8) != -1 || e.calls != 2 {
		t.Fatal("call budget")
	}
	for _, packed := range []uint64{0, 63<<32 | 2, 16<<32 | 6, contract.MaxPayload + 1} {
		if readResult(m, packed).Code != "PROTOCOL" {
			t.Fatal(packed)
		}
	}
}
