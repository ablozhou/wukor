// Package native runs trusted, statically linked Go factories.
package native

import (
	"context"
	"encoding/json"
	"github.com/ablozhou/wukor/contract"
)

type Factory func(context.Context, contract.Spec, contract.Caller) (contract.Instance, error)

func (f Factory) Start(ctx context.Context, s contract.Spec, c contract.Caller) (contract.Instance, error) {
	return f(ctx, s, c)
}

type Handler func(context.Context, contract.Request) (json.RawMessage, error)

func (h Handler) Invoke(ctx context.Context, q contract.Request) contract.Result {
	out, err := h(ctx, q)
	if err != nil {
		return contract.Result{Outcome: contract.Completed, Code: "EXECUTION"}
	}
	return contract.Result{Outcome: contract.Completed, Code: "OK", Output: out}
}
func (h Handler) Stop(context.Context) error { return nil }
