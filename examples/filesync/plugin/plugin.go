// Package plugin adapts the standalone file copy operation to Wukor.
package plugin

import (
	"context"
	"encoding/json"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/examples/filesync"
	"github.com/ablozhou/wukor/runtime/native"
)

const Capability contract.Capability = "file.sync.v1"

// New binds paths in host code. Callers cannot override them in JSON.
func New(scope, src, dst string) wukor.Registration {
	return wukor.Registration{
		Plugin: contract.Declaration{ID: "example.filesync", Release: "1.0.0", Mode: "native", Entry: "filesync.Copy", Provides: []contract.Capability{Capability}},
		Scopes: []string{scope},
		Runtime: native.Factory(func(context.Context, contract.Spec, contract.Caller) (contract.Instance, error) {
			return native.Handler(func(ctx context.Context, _ contract.Request) (json.RawMessage, error) {
				n, err := filesync.Copy(ctx, src, dst)
				if err != nil {
					return nil, err
				}
				return json.Marshal(map[string]int64{"bytes": n})
			}), nil
		}),
	}
}
