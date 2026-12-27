// Package artifact supplies optional, digest-pinned HTTPS plugin downloads.
// Only trusted host code selects the source and the runtime adapter.
package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/ablozhou/wukor/contract"
)

type Source struct {
	URL      string
	SHA256   string
	MaxBytes int64
	// Transport may provide private CA roots. Redirects are always disabled.
	Transport http.RoundTripper
}

type loader struct {
	client http.Client
	url    string
	digest [sha256.Size]byte
	limit  int64
	build  func([]byte) contract.Runtime
	gate   chan struct{}
	cached contract.Runtime
}

// New validates a release pin without performing I/O. The first Start fetches
// the artifact. The returned adapter must support concurrent instance starts.
func New(src Source, build func([]byte) contract.Runtime) (contract.Runtime, error) {
	u, err := url.Parse(src.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("expected an approved HTTPS artifact URL")
	}
	digest, err := hex.DecodeString(src.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return nil, errors.New("invalid SHA-256 pin")
	}
	if src.MaxBytes == 0 {
		src.MaxBytes = 32 << 20
	}
	if src.MaxBytes < 1 || src.MaxBytes > 1<<30 || build == nil {
		return nil, errors.New("invalid artifact size limit or adapter")
	}
	return &loader{
		client: http.Client{Transport: src.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		url:    src.URL, digest: [sha256.Size]byte(digest), limit: src.MaxBytes, build: build, gate: make(chan struct{}, 1),
	}, nil
}

func (l *loader) Start(ctx context.Context, spec contract.Spec, deps contract.Caller) (contract.Instance, error) {
	rt, err := l.load(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return rt.Start(ctx, spec, deps)
}

func (l *loader) load(ctx context.Context) (contract.Runtime, error) {
	// Coordinate cold starts across scopes without sharing plugin instances.
	select {
	case l.gate <- struct{}{}:
		defer func() { <-l.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if l.cached != nil {
		return l.cached, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artifact HTTP status %d", resp.StatusCode)
	}
	if resp.ContentLength > l.limit {
		return nil, errors.New("artifact exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, l.limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > l.limit || sha256.Sum256(data) != l.digest {
		return nil, errors.New("invalid artifact size or SHA-256 mismatch")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.cached = l.build(data)
	if l.cached == nil {
		return nil, errors.New("missing artifact runtime")
	}
	return l.cached, nil
}
