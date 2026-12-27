// Package remote binds a pre-deployed HTTPS service to a local plugin slot.
package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
	v1 "github.com/ablozhou/wukor/protocol/v1"
)

// Runtime authenticates with a host-owned credential. Nil roots use system roots.
type Runtime struct {
	Token   string
	RootCAs *x509.CertPool
}

type binding struct {
	endpoint, token string
	client          *http.Client
	closed          atomic.Bool
}

type description struct {
	Wire     int                   `json:"wire"`
	Plugin   string                `json:"plugin"`
	Release  string                `json:"release"`
	Provides []contract.Capability `json:"provides"`
}

type call struct {
	ID         string              `json:"id"`
	Capability contract.Capability `json:"capability"`
	TimeoutMS  int64               `json:"timeout_ms"`
	Input      json.RawMessage     `json:"input"`
}

type result struct {
	ID     string          `json:"id"`
	Code   string          `json:"code"`
	Output json.RawMessage `json:"output,omitempty"`
}

func (r Runtime) Start(ctx context.Context, s contract.Spec, _ contract.Caller) (contract.Instance, error) {
	u, err := url.Parse(s.EntryRef)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || r.Token == "" || s.Mode != "remote" || s.DataClass == "" || len(s.Dependencies) > 0 {
		return nil, errors.New("invalid remote endpoint, credential or declaration")
	}
	var settings map[string]any
	if len(s.Settings) > 0 && (json.Unmarshal(s.Settings, &settings) != nil || len(settings) != 0) {
		return nil, errors.New("remote v1 does not transmit instance settings")
	}
	transport := &http.Transport{
		TLSClientConfig:    &tls.Config{RootCAs: r.RootCAs, MinVersion: tls.VersionTLS12},
		DisableCompression: true, MaxResponseHeaderBytes: 16 << 10, IdleConnTimeout: 90 * time.Second,
	}
	b := &binding{endpoint: s.EntryRef, token: r.Token, client: &http.Client{
		Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	var desc description
	_, err = b.exchange(ctx, http.MethodGet, nil, &desc)
	expected := slices.Clone(s.Provides)
	slices.Sort(expected)
	slices.Sort(desc.Provides)
	if err != nil || desc.Wire != 1 || desc.Plugin != s.PluginID || desc.Release != s.Release || !slices.Equal(desc.Provides, expected) {
		b.Stop(ctx)
		if err != nil {
			return nil, err
		}
		return nil, errors.New("incompatible remote handshake")
	}
	return b, nil
}

func decode(r io.Reader, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r, v1.MaxFrame+1))
	if err != nil {
		return err
	}
	if len(body) > v1.MaxFrame || strict.Decode(body, dst) != nil {
		return v1.ErrFrame
	}
	return nil
}

// A connection acquired for a POST may have carried part or all of the call.
func (b *binding) exchange(ctx context.Context, method string, body []byte, dst any) (bool, error) {
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, method, b.endpoint, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.GetBody = nil
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return connected.Load(), err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return true, errors.New("remote returned " + http.StatusText(resp.StatusCode))
	}
	return true, decode(resp.Body, dst)
}

func (b *binding) Alive() bool { return !b.closed.Load() }
func (b *binding) Stop(context.Context) error {
	b.closed.Store(true)
	b.client.CloseIdleConnections()
	return nil
}

func (b *binding) Invoke(ctx context.Context, q contract.Request) contract.Result {
	if !b.Alive() {
		return contract.Result{Code: "UNAVAILABLE", Outcome: contract.NotSent}
	}
	if ctx.Err() != nil {
		return contract.Result{Code: contract.ErrorCode(ctx), Outcome: contract.NotSent}
	}
	ms := int64(10000)
	if d, ok := ctx.Deadline(); ok {
		ms = time.Until(d).Milliseconds()
	}
	if ms < 1 {
		return contract.Result{Code: "DEADLINE", Outcome: contract.NotSent}
	}
	body, err := v1.Encode(call{q.ID, q.Capability, ms, q.Input})
	if err != nil || len(q.Input) > contract.MaxPayload {
		return contract.Result{Code: "INVALID_INPUT", Outcome: contract.NotSent}
	}
	var res result
	sent, err := b.exchange(ctx, http.MethodPost, body, &res)
	if err != nil {
		r := contract.Result{Code: "UNAVAILABLE", Outcome: contract.Unknown}
		if !sent {
			r.Outcome = contract.NotSent
		}
		if errors.Is(err, v1.ErrFrame) {
			r.Code = "PROTOCOL"
		}
		if ctx.Err() != nil {
			r.Code = contract.ErrorCode(ctx)
		}
		return r
	}
	if res.ID != q.ID || !res.valid() {
		return contract.Result{Code: "PROTOCOL", Outcome: contract.Unknown}
	}
	return contract.Result{Code: res.Code, Outcome: contract.Completed, Output: res.Output}
}

func (r result) valid() bool {
	switch r.Code {
	case "OK":
		return len(r.Output) > 0 && len(r.Output) <= contract.MaxPayload
	case "EXECUTION", "INVALID_INPUT", "CANCELED", "DEADLINE", "DENIED", "BUSY", "UNAVAILABLE":
		return len(r.Output) == 0
	}
	return false
}
