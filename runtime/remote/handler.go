package remote

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
)

// Handler exposes an existing service. The owner manages its concurrency and lifetime.
func Handler(d contract.Declaration, token string, invoke func(context.Context, contract.Request) contract.Result) http.Handler {
	desc := description{1, d.ID, d.Release, slices.Clone(d.Provides)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(desc)
		case http.MethodPost:
			var c call
			if decode(r.Body, &c) != nil || c.ID == "" || len(c.ID) > 128 || !slices.Contains(desc.Provides, c.Capability) || len(c.Input) == 0 || len(c.Input) > contract.MaxPayload || c.TimeoutMS < 1 || c.TimeoutMS > int64((1<<63-1)/time.Millisecond) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), time.Duration(c.TimeoutMS)*time.Millisecond)
			defer cancel()
			out := invoke(ctx, contract.Request{ID: c.ID, Capability: c.Capability, Input: c.Input})
			res := result{c.ID, out.Code, out.Output}
			if out.Outcome != contract.Completed || !res.valid() || (res.Code == "OK" && strict.Decode(res.Output, new(json.RawMessage)) != nil) {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			json.NewEncoder(w).Encode(res)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}
