// Package wasm implements Wukor's v1 guest ABI. Build with -tags wazero
// to enable the in-process Runtime.
package wasm

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
)

type memory interface {
	Read(offset, size uint32) ([]byte, bool)
	Write(offset uint32, data []byte) bool
}

// Only a running invocation can use the import. Module initialization cannot.
type invocation struct {
	deps      contract.Caller
	remaining uint32
}

type invocationKey struct{}

func hostCall(ctx context.Context, mem memory, cp, cn, ip, in, op, on uint32) int32 {
	inv, _ := ctx.Value(invocationKey{}).(*invocation)
	if inv == nil || inv.deps == nil || inv.remaining == 0 || ctx.Err() != nil {
		return -1
	}
	inv.remaining--
	if cn == 0 || cn > contract.MaxPayload || in > contract.MaxPayload || on == 0 || on > contract.MaxPayload {
		return -2
	}
	cap, ok := mem.Read(cp, cn)
	if !ok {
		return -2
	}
	input, ok := mem.Read(ip, in)
	if !ok {
		return -2
	}
	if _, ok = mem.Read(op, on); !ok {
		return -2
	}
	// A nested guest must never inherit the outer guest's caller or budget.
	child := context.WithValue(ctx, invocationKey{}, (*invocation)(nil))
	r := inv.deps.Call(child, contract.Capability(cap), slices.Clone(input))
	if r.Code != "OK" || r.Outcome != contract.Completed {
		return -3
	}
	if len(r.Output) > int(on) || !mem.Write(op, r.Output) {
		return -4
	}
	return int32(len(r.Output))
}

// The module reserves a writable scratch buffer for the duration of Invoke.
func writeRequest(mem memory, offset uint32, q contract.Request, settings json.RawMessage) ([]uint64, bool) {
	args := make([]uint64, 0, 6)
	pos := uint64(offset)
	for _, data := range [][]byte{[]byte(q.Capability), q.Input, settings} {
		if len(data) > contract.MaxPayload || pos > 1<<32-1 || !mem.Write(uint32(pos), data) {
			return nil, false
		}
		args = append(args, pos, uint64(len(data)))
		pos += uint64(len(data))
	}
	return args, true
}

func readResult(mem memory, packed uint64) contract.Result {
	offset, size := uint32(packed>>32), uint32(packed)
	if size > 0 && size <= contract.MaxPayload {
		if data, ok := mem.Read(offset, size); ok && strict.Decode(data, new(json.RawMessage)) == nil {
			return contract.Result{Code: "OK", Outcome: contract.Completed, Output: slices.Clone(data)}
		}
	}
	return contract.Result{Code: "PROTOCOL", Outcome: contract.Unknown}
}
