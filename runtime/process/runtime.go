// Package process manages local v1 plugins. stdout is reserved for frames.
package process

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/ablozhou/wukor/contract"
	v1 "github.com/ablozhou/wukor/protocol/v1"
)

type Runtime struct {
	Path      string
	Args, Env []string
	Dir       string
}
type worker struct {
	cmd     *exec.Cmd
	in, out *os.File
	reader  *bufio.Reader
	exited  chan struct{}
}

func (r Runtime) Start(ctx context.Context, s contract.Spec, _ contract.Caller) (contract.Instance, error) {
	if !filepath.IsAbs(r.Path) || s.Mode != "process" {
		return nil, errors.New("expected approved absolute process path")
	}
	cmd := exec.Command(r.Path, r.Args...)
	cmd.Dir = r.Dir
	cmd.Env = append([]string{}, r.Env...)
	if root := os.Getenv("SystemRoot"); root != "" {
		cmd.Env = append(cmd.Env, "SystemRoot="+root)
	}
	stdin, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	out, stdout, err := os.Pipe()
	if err != nil {
		stdin.Close()
		in.Close()
		return nil, err
	}
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	w := &worker{cmd: cmd, in: in, out: out, reader: bufio.NewReaderSize(out, v1.MaxFrame), exited: make(chan struct{})}
	err = cmd.Start()
	stdin.Close()
	stdout.Close()
	if err != nil {
		w.close()
		return nil, err
	}
	go func() { _ = cmd.Wait(); close(w.exited) }()
	var nonce [16]byte
	_, err = rand.Read(nonce[:])
	if err != nil {
		w.kill()
		return nil, err
	}
	session := hex.EncodeToString(nonce[:])
	var ready struct {
		Type, Session, Plugin, Release string
		Generation                     uint64
		Wire                           int
		Provides                       []contract.Capability
	}
	hello := map[string]any{"type": "hello", "wire": 1, "session": session, "instance": s.InstanceID, "generation": s.Generation}
	if err := w.exchange(ctx, hello, &ready, ""); err != nil {
		w.kill()
		return nil, fmt.Errorf("hello: %w", err)
	}
	expected := slices.Clone(s.Provides)
	slices.Sort(expected)
	slices.Sort(ready.Provides)
	if ready.Type != "ready" || ready.Wire != 1 || ready.Session != session || ready.Generation != s.Generation || ready.Plugin != s.PluginID || ready.Release != s.Release || !slices.Equal(expected, ready.Provides) {
		w.kill()
		return nil, errors.New("incompatible plugin handshake")
	}
	var ack struct{ Type string }
	if err := w.exchange(ctx, map[string]any{"type": "configure", "settings": s.Settings}, &ack, ""); err != nil || ack.Type != "configured" {
		w.kill()
		return nil, errors.New("configuration failed")
	}
	return w, nil
}
func (w *worker) Alive() bool {
	select {
	case <-w.exited:
		return false
	default:
		return true
	}
}
func (w *worker) close() { w.in.Close(); w.out.Close() }
func (w *worker) kill() {
	if w.Alive() {
		_ = w.cmd.Process.Kill()
	}
	w.close()
	<-w.exited
}

// Only one exchange runs per worker. Cancel cannot overlap a frame write.
func (w *worker) exchange(ctx context.Context, msg, out any, id string) error {
	frame, err := v1.Encode(msg)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	result := make(chan error, 1)
	written := make(chan struct{})
	go func() {
		_, err := w.in.Write(frame)
		if err == nil {
			close(written)
			err = v1.Read(w.reader, out)
		}
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		if id != "" {
			select {
			case <-written:
				cancel, _ := v1.Encode(map[string]any{"type": "cancel", "id": id})
				go func() { _, _ = w.in.Write(cancel) }()
				select {
				case <-result:
				case <-time.After(500 * time.Millisecond):
				}
			default:
			}
		}
		// Discard this generation so a late response cannot satisfy a new request.
		w.kill()
		return ctx.Err()
	}
}
func (w *worker) Invoke(ctx context.Context, q contract.Request) contract.Result {
	if !w.Alive() {
		return contract.Result{Code: "UNAVAILABLE", Outcome: contract.NotSent}
	}
	limit := int64(10000)
	if d, ok := ctx.Deadline(); ok {
		limit = time.Until(d).Milliseconds()
	}
	if limit < 1 {
		return contract.Result{Code: "DEADLINE", Outcome: contract.NotSent}
	}
	var response struct {
		Type, ID, Code, Reason string
		Output                 json.RawMessage
	}
	msg := map[string]any{"type": "call", "id": q.ID, "capability": q.Capability, "timeout_ms": limit, "input": q.Input}
	err := w.exchange(ctx, msg, &response, q.ID)
	if err != nil {
		w.kill()
		code := "UNAVAILABLE"
		if errors.Is(err, v1.ErrFrame) {
			code = "PROTOCOL"
		}
		if ctx.Err() != nil {
			code = contract.ErrorCode(ctx)
		}
		return contract.Result{Code: code, Outcome: contract.Unknown}
	}
	if response.Type != "result" || response.ID != q.ID || !slices.Contains([]string{"OK", "EXECUTION", "INVALID_INPUT", "CANCELED", "DEADLINE"}, response.Code) ||
		(response.Code == "OK" && (len(response.Output) == 0 || len(response.Output) > contract.MaxPayload)) {
		w.kill()
		return contract.Result{Code: "PROTOCOL", Outcome: contract.Unknown}
	}
	return contract.Result{Code: response.Code, Outcome: contract.Completed, Output: response.Output}
}
func (w *worker) Stop(ctx context.Context) error {
	defer w.close()
	if !w.Alive() {
		return nil
	}
	var ack struct{ Type string }
	if err := w.exchange(ctx, map[string]any{"type": "stop"}, &ack, ""); err != nil || ack.Type != "stopped" {
		w.kill()
		return errors.New("plugin stop failed")
	}
	w.in.Close()
	select {
	case <-w.exited:
		return nil
	case <-ctx.Done():
		w.kill()
		return ctx.Err()
	}
}
