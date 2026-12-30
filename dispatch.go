package wukor

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/plan"
	"github.com/ablozhou/wukor/internal/strict"
)

type slot struct {
	spec        contract.Spec
	runtime     contract.Runtime
	host        *Host
	scope       string
	deps        map[contract.Capability]*slot
	inst        contract.Instance
	caller      *bound
	mu          sync.Mutex
	stopping    bool
	busy        bool
	callerScope string
	done        chan struct{}
	cancel      context.CancelFunc
}

func (s *slot) state() (cold, healthy bool) {
	s.mu.Lock()
	inst := s.inst
	s.mu.Unlock()
	return inst == nil, alive(inst)
}

func alive(inst contract.Instance) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	v, check := inst.(contract.Health)
	return !check || v.Alive()
}

func (s *slot) healthy() bool {
	_, healthy := s.state()
	return healthy
}

// Start before publication or under the exclusive call lease. A failed
// attempt must not retain a usable dependency caller or mutate a retry.
func (s *slot) start(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, s.host.opts.StartTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	caller := &bound{host: s.host, scope: s.scope, principal: s.spec.InstanceID, deps: s.deps}
	spec := s.spec
	spec.Provides = slices.Clone(spec.Provides)
	spec.Settings = slices.Clone(spec.Settings)
	spec.Dependencies = maps.Clone(spec.Dependencies)
	inst, err := startInstance(ctx, s.runtime, spec, caller)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && inst == nil {
		err = errors.New("empty instance")
	}
	if err == nil && !alive(inst) {
		err = errors.New("instance not ready")
	}
	if err != nil {
		caller.revoked.Store(true)
		if inst != nil {
			err = errors.Join(err, stopWithin(s.host.opts.StopTimeout, func() contract.Instance { return inst }))
		}
		return err
	}
	s.mu.Lock()
	s.inst, s.caller = inst, caller
	s.mu.Unlock()
	return nil
}
func (s *slot) acquire(scope string, cancel context.CancelFunc) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return "UNAVAILABLE"
	}
	if s.busy {
		return "BUSY"
	}
	s.done = make(chan struct{})
	s.cancel = cancel
	s.callerScope = scope
	s.busy = true
	return ""
}
func (s *slot) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	s.cancel = nil
	s.callerScope = ""
	close(s.done)
}
func (s *slot) stop(timeout time.Duration) error {
	s.mu.Lock()
	s.stopping = true
	done := s.done
	cancelCall := s.cancel
	cold := !s.busy && s.inst == nil
	s.mu.Unlock()
	if cold {
		return nil
	}
	// Let requests using the old generation finish before canceling them.
	if cancelCall != nil {
		select {
		case <-done:
		case <-time.After(timeout):
			cancelCall()
		}
	}
	return stopWithin(timeout, func() contract.Instance {
		if done != nil {
			<-done
		}
		if s.caller != nil {
			s.caller.revoked.Store(true)
		}
		return s.inst
	})
}

func stopWithin(timeout time.Duration, drain func() contract.Instance) error {
	stopped := make(chan error, 1)
	go func() {
		defer func() {
			if recover() != nil {
				stopped <- errors.New("plugin stop panic")
			}
		}()
		inst := drain()
		if inst == nil {
			stopped <- nil
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		stopped <- inst.Stop(ctx)
	}()
	select {
	case err := <-stopped:
		return err
	case <-time.After(timeout):
		return context.DeadlineExceeded
	}
}

type bound struct {
	host             *Host
	scope, principal string
	deps             map[contract.Capability]*slot
	revoked          atomic.Bool
}
type Event struct {
	contract.CallMeta
	Code    string
	Outcome contract.Outcome
	Elapsed time.Duration
}

// Events is a bounded, best-effort stream. It never contains payloads.
func (h *Host) Events() <-chan Event { return h.events }

func (b *bound) Call(parent context.Context, cap contract.Capability, input json.RawMessage) (res contract.Result) {
	start := time.Now()
	h := b.host
	ctx, cancel := context.WithTimeout(parent, h.opts.CallTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	m := contract.CallMeta{ID: uniqueID(), Principal: b.principal, Scope: b.scope, Capability: cap, Deadline: deadline}
	defer func() {
		res.RequestID = m.ID
		select {
		case h.events <- Event{m, res.Code, res.Outcome, time.Since(start)}:
		default:
			h.droppedEvents.Add(1)
		}
	}()
	fail := func(code string) contract.Result { return contract.Result{Code: code, Outcome: contract.NotSent} }
	if !cap.Valid() || len(input) > contract.MaxPayload || strict.Decode(input, new(json.RawMessage)) != nil {
		cancel()
		return fail("INVALID_INPUT")
	}
	if ctx.Err() != nil {
		cancel()
		return fail(contract.ErrorCode(ctx))
	}
	h.mu.RLock()
	var s *slot
	if b.deps != nil {
		if !b.revoked.Load() {
			s = b.deps[cap]
		}
	} else {
		name := h.active.graph.Routes[plan.Key{Scope: b.scope, Consumer: b.principal, Capability: cap}]
		s = h.active.slots[name]
	}
	if s == nil {
		h.mu.RUnlock()
		cancel()
		return fail("UNAVAILABLE")
	}
	m.Target = s.spec.InstanceID
	m.Mode = s.spec.Mode
	if m.Mode == "remote" {
		m.Destination = s.spec.EntryRef
		m.DataClass = s.spec.DataClass
	}
	m.Generation = s.spec.Generation
	code := s.acquire(b.scope, cancel)
	h.mu.RUnlock()
	if code != "" {
		cancel()
		return fail(code)
	}
	if !s.healthy() {
		s.release()
		return fail("UNAVAILABLE")
	}
	q := contract.Request{ID: m.ID, Capability: cap, Input: slices.Clone(input)}
	// The worker retains the lease even if the caller times out.
	reply := make(chan contract.Result, 1)
	// The caller and worker compete for a single dispatch decision.
	const (
		pending = iota
		dispatched
		aborted
	)
	var phase atomic.Int32
	go func() {
		r := fail("DENIED")
		defer func() {
			if recover() != nil {
				if phase.Load() == dispatched {
					r = contract.Result{Outcome: contract.Unknown, Code: "EXECUTION"}
				} else {
					r = fail("DENIED")
				}
			}
			s.release()
			reply <- r
		}()
		for _, guard := range h.opts.Guards {
			if ctx.Err() != nil || guard.Check(ctx, m) != nil {
				return
			}
		}
		if s.inst == nil {
			if err := s.start(ctx); err != nil {
				r = fail("UNAVAILABLE")
				if ctx.Err() != nil {
					r = fail(contract.ErrorCode(ctx))
				}
				return
			}
		}
		if ctx.Err() != nil || !phase.CompareAndSwap(pending, dispatched) {
			r = fail(contract.ErrorCode(ctx))
			return
		}
		r = s.inst.Invoke(ctx, q)
		if r.Code == "OK" && (r.Outcome != contract.Completed || len(r.Output) > contract.MaxPayload || strict.Decode(r.Output, new(json.RawMessage)) != nil) {
			r = contract.Result{Code: "PROTOCOL", Outcome: contract.Unknown}
		}
		if r.Code != "OK" {
			r.Output = nil
		}
	}()
	select {
	case r := <-reply:
		return r
	case <-ctx.Done():
		select {
		case r := <-reply:
			return r
		default:
		}
		if phase.CompareAndSwap(pending, aborted) {
			return fail(contract.ErrorCode(ctx))
		}
		return contract.Result{Code: contract.ErrorCode(ctx), Outcome: contract.Unknown}
	}
}
