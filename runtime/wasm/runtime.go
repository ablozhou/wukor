//go:build wazero

package wasm

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/ablozhou/wukor/contract"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Runtime loads host-approved bytes. Keep Module immutable after registration.
type Runtime struct {
	Module         []byte
	MaxMemoryPages uint32
	MaxHostCalls   uint32
}

type instance struct {
	engine         wazero.Runtime
	guest          api.Module
	mem            api.Memory
	buffer, invoke api.Function
	settings       json.RawMessage
	deps           contract.Caller
	maxCalls       uint32
}

func (r Runtime) Start(ctx context.Context, s contract.Spec, deps contract.Caller) (contract.Instance, error) {
	if s.Mode != "wasm" || len(r.Module) == 0 || r.MaxMemoryPages > 65536 || len(s.Settings) > contract.MaxPayload {
		return nil, errors.New("invalid wasm module, mode or resource limit")
	}
	if r.MaxMemoryPages == 0 {
		r.MaxMemoryPages = 256
	}
	if r.MaxHostCalls == 0 {
		r.MaxHostCalls = 32
	}
	if len(s.Settings) == 0 {
		s.Settings = json.RawMessage("{}")
	}
	conf := wazero.NewRuntimeConfig().WithMemoryLimitPages(r.MaxMemoryPages).WithCloseOnContextDone(true)
	engine := wazero.NewRuntimeWithConfig(ctx, conf)
	ready := false
	defer func() {
		if !ready {
			engine.Close(context.Background())
		}
	}()
	// This is the entire import surface. No WASI, filesystem, network or environment.
	_, err := engine.NewHostModuleBuilder("wukor").NewFunctionBuilder().
		WithFunc(func(c context.Context, m api.Module, cp, cn, ip, in, op, on uint32) int32 {
			return hostCall(c, m.ExportedMemory("memory"), cp, cn, ip, in, op, on)
		}).Export("call").Instantiate(ctx)
	if err != nil {
		return nil, err
	}
	guest, err := engine.InstantiateWithConfig(ctx, r.Module, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		return nil, err
	}
	i := &instance{engine: engine, guest: guest, mem: guest.ExportedMemory("memory"),
		buffer: guest.ExportedFunction("wukor_buffer"), invoke: guest.ExportedFunction("wukor_invoke_v1"),
		settings: slices.Clone(s.Settings), deps: deps, maxCalls: r.MaxHostCalls}
	if i.mem == nil || !signature(i.buffer, 0, api.ValueTypeI32) || !signature(i.invoke, 6, api.ValueTypeI64) {
		return nil, errors.New("incompatible wasm v1 exports")
	}
	ready = true
	return i, nil
}

func signature(fn api.Function, count int, result api.ValueType) bool {
	if fn == nil {
		return false
	}
	def := fn.Definition()
	if len(def.ParamTypes()) != count || !slices.Equal(def.ResultTypes(), []api.ValueType{result}) {
		return false
	}
	for _, p := range def.ParamTypes() {
		if p != api.ValueTypeI32 {
			return false
		}
	}
	return true
}

func (i *instance) Alive() bool                    { return !i.guest.IsClosed() }
func (i *instance) Stop(ctx context.Context) error { return i.engine.Close(ctx) }

func (i *instance) Invoke(ctx context.Context, q contract.Request) contract.Result {
	if !i.Alive() {
		return contract.Result{Code: "UNAVAILABLE", Outcome: contract.NotSent}
	}
	if ctx.Err() != nil {
		return contract.Result{Code: contract.ErrorCode(ctx), Outcome: contract.NotSent}
	}
	fail := func(code string) contract.Result {
		i.guest.Close(context.Background())
		if ctx.Err() != nil {
			code = contract.ErrorCode(ctx)
		}
		return contract.Result{Code: code, Outcome: contract.Unknown}
	}
	ptr, err := i.buffer.Call(ctx)
	if err != nil {
		return fail("EXECUTION")
	}
	args, ok := writeRequest(i.mem, uint32(ptr[0]), q, i.settings)
	if !ok {
		return fail("PROTOCOL")
	}
	ctx = context.WithValue(ctx, invocationKey{}, &invocation{deps: i.deps, remaining: i.maxCalls})
	result, err := i.invoke.Call(ctx, args...)
	if err != nil {
		return fail("EXECUTION")
	}
	if result[0] == 0 {
		return contract.Result{Code: "EXECUTION", Outcome: contract.Completed}
	}
	out := readResult(i.mem, result[0])
	if out.Code != "OK" {
		return fail(out.Code)
	}
	return out
}
