// Package redact supplies an offline demo. Run it from the repository root.
package redact

import (
	"context"
	"errors"
	"fmt"
	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	mask "github.com/ablozhou/wukor/examples/redact/plugins/native"
	"github.com/ablozhou/wukor/runtime/native"
	"github.com/ablozhou/wukor/runtime/process"
	"os"
	"os/exec"
	"path/filepath"
)

const Cap contract.Capability = "text.redact.v1"

func Options(root string, python bool) (wukor.Options, error) {
	guard := contract.GuardFunc(func(_ context.Context, m contract.CallMeta) error {
		if (m.Principal == "exporter" || m.Principal == "logger") && m.Capability == Cap {
			return nil
		}
		return errors.New("not permitted")
	})
	opts := wukor.Options{Guards: []contract.Guard{guard}, Plugins: []wukor.Registration{{
		Plugin:  contract.Declaration{ID: "example.mask-go", Release: "1.0.0", Mode: "native", Entry: "builtin.mask", Provides: []contract.Capability{Cap}},
		Runtime: native.Factory(mask.Start), Scopes: []string{"/app"},
	}}}
	if !python {
		return opts, nil
	}
	path, err := exec.LookPath("python3")
	if err != nil || filepath.Base(path) == "python3.exe" {
		path, err = exec.LookPath("python")
	}
	if err != nil {
		return opts, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return opts, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return opts, err
	}
	rt := process.Runtime{Path: path, Args: []string{"-B", "-S", filepath.Join(root, "examples/redact/plugins/python/mask.py")}, Env: []string{"PYTHONPATH=" + filepath.Join(root, "sdk/python/src")}}
	opts.Plugins = append(opts.Plugins, wukor.Registration{
		Plugin:  contract.Declaration{ID: "example.mask-py", Release: "1.0.0", Mode: "process", Entry: "python.mask", Provides: []contract.Capability{Cap}},
		Runtime: rt, Scopes: []string{"/app/b"},
	})
	return opts, nil
}

func Demo(python bool) error {
	opts, err := Options(".", python)
	if err != nil {
		return err
	}
	h, err := wukor.New(opts)
	if err != nil {
		return err
	}
	ctx := context.Background()
	defer h.Close(ctx)
	names := []string{"shared"}
	if python {
		names = append(names, "split")
	}
	for _, name := range names {
		data, err := os.ReadFile("examples/redact/config/" + name + ".json")
		if err != nil {
			return err
		}
		p, err := h.Preview(ctx, data)
		if err != nil {
			return err
		}
		revision, err := h.Apply(ctx, p.ID)
		if err != nil {
			return err
		}
		fmt.Println("revision", revision, p.Changes)
		for _, scope := range []string{"/app/a", "/app/b"} {
			result := h.Caller(scope, "exporter").Call(ctx, Cap, []byte(`{"text":"ref=1234"}`))
			if result.Code != "OK" {
				return fmt.Errorf("%s: %s", scope, result.Code)
			}
			event := <-h.Events()
			fmt.Printf("%s via %s: %s\n", scope, event.Target, result.Output)
		}
	}
	if err := h.CloseScope(ctx, "/app/b"); err != nil {
		return err
	}
	fmt.Println("B closed, remaining instances:", len(h.Instances()))
	return h.Close(ctx)
}
