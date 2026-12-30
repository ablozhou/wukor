package plugin_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/examples/filesync/plugin"
)

func TestOnlyFileSync(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source"), filepath.Join(dir, "copy")
	if err := os.WriteFile(src, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	guard := contract.GuardFunc(func(_ context.Context, m contract.CallMeta) error {
		if m.Scope != "/app" || m.Principal != "client" || m.Capability != plugin.Capability {
			return errors.New("denied")
		}
		return nil
	})
	h, err := wukor.New(wukor.Options{
		Plugins: []wukor.Registration{plugin.New("/app", src, dst)},
		Guards:  []contract.Guard{guard},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defer h.Close(ctx)
	p, err := h.Preview(ctx, []byte(`{
  "revision":0,
  "instances":[{"scope":"/app","name":"sync","plugin":"example.filesync","release":"1.0.0","lazy":true}],
  "bindings":[{"scope":"/app","consumer":"client","capability":"file.sync.v1"}]
 }`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Apply(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if instances := h.Instances(); len(instances) != 1 || !instances[0].Deferred {
		t.Fatal(instances)
	}
	r := h.Caller("/app", "client").Call(ctx, plugin.Capability, []byte("{}"))
	if r.Code != "OK" || string(r.Output) != `{"bytes":5}` || !h.Instances()[0].Ready {
		t.Fatal(r)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "hello" {
		t.Fatal(string(data), err)
	}
}
