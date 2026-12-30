package natsplugin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type input struct {
	Subject   string          `json:"subject"`
	Data      json.RawMessage `json:"data"`
	WaitMS    int             `json:"wait_ms"`
	Receipt   string          `json:"receipt"`
	MessageID string          `json:"message_id"`
}

var invalid = contract.Result{Code: "INVALID_INPUT", Outcome: contract.NotSent}

func result(v any) contract.Result {
	data, err := json.Marshal(v)
	if err != nil || len(data) > contract.MaxPayload || strict.Decode(data, new(json.RawMessage)) != nil {
		return contract.Result{Code: "EXECUTION", Outcome: contract.Completed}
	}
	return contract.Result{Code: "OK", Outcome: contract.Completed, Output: data}
}

func failed(ctx context.Context) contract.Result {
	code := "EXECUTION"
	if ctx.Err() != nil {
		code = contract.ErrorCode(ctx)
	}
	// Losing a reply does not establish that the operation had no effect.
	return contract.Result{Code: code, Outcome: contract.Unknown}
}

// Invoke runs under Wukor's exclusive per-instance call lease.
func (p *instance) Invoke(ctx context.Context, q contract.Request) contract.Result {
	var in input
	if len(q.Input) > contract.MaxPayload || strict.Decode(q.Input, &in) != nil {
		return invalid
	}
	r := p.routes[in.Subject]
	if r == nil || (q.Capability != Ack && in.Receipt != "") {
		return invalid
	}
	if in.WaitMS < 0 || in.WaitMS > 5000 || (in.WaitMS != 0 && q.Capability != Receive && q.Capability != Request) {
		return invalid
	}
	if in.MessageID != "" && (q.Capability != Publish || r.Stream == "" || len(in.MessageID) > 192 || !literal.MatchString(in.MessageID)) {
		return invalid
	}
	if ctx.Err() != nil {
		return contract.Result{Code: contract.ErrorCode(ctx), Outcome: contract.NotSent}
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	if !p.nc.IsConnected() {
		return contract.Result{Code: "EXECUTION", Outcome: contract.NotSent}
	}
	switch q.Capability {
	case Publish:
		if !r.Publish || in.Data == nil {
			return invalid
		}
		if r.Stream != "" {
			opts := []jetstream.PublishOpt{jetstream.WithExpectStream(r.Stream), jetstream.WithRetryAttempts(0)}
			if in.MessageID != "" {
				opts = append(opts, jetstream.WithMsgID(in.MessageID))
			}
			ack, err := p.js.Publish(ctx, in.Subject, in.Data, opts...)
			if err != nil {
				return failed(ctx)
			}
			return result(map[string]any{"stream": ack.Stream, "sequence": ack.Sequence, "duplicate": ack.Duplicate})
		}
		if p.nc.Publish(in.Subject, in.Data) != nil || p.nc.FlushWithContext(ctx) != nil {
			return failed(ctx)
		}
		return result(map[string]bool{"published": true})
	case Request:
		if !r.Request || in.Data == nil {
			return invalid
		}
		if in.WaitMS == 0 {
			in.WaitMS = 5000
		}
		wait, cancel := context.WithTimeout(ctx, time.Duration(in.WaitMS)*time.Millisecond)
		defer cancel()
		reply, err := p.nc.RequestWithContext(wait, in.Subject, in.Data)
		if err != nil {
			return failed(wait)
		}
		return message(reply.Data)
	case Receive:
		if !r.Receive || in.Data != nil {
			return invalid
		}
		if in.WaitMS == 0 {
			in.WaitMS = 1000
		}
		return r.receive(ctx, in.Subject, time.Duration(in.WaitMS)*time.Millisecond)
	case Ack:
		if in.Data != nil || r.pending == nil || in.Receipt != r.receipt {
			return invalid
		}
		if err := r.pending.DoubleAck(ctx); err != nil {
			return failed(ctx)
		}
		r.pending, r.receipt = nil, ""
		return result(map[string]bool{"acked": true})
	default:
		return invalid
	}
}

func message(data []byte) contract.Result {
	if len(data) > contract.MaxPayload || strict.Decode(data, new(json.RawMessage)) != nil {
		return contract.Result{Code: "EXECUTION", Outcome: contract.Completed}
	}
	return result(map[string]any{"data": json.RawMessage(data)})
}

func (r *route) receive(ctx context.Context, subject string, wait time.Duration) contract.Result {
	poll, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var err error
	if r.live != nil {
		var msg *nats.Msg
		msg, err = r.live.NextMsgWithContext(poll)
		if err == nil {
			return message(msg.Data)
		}
	} else {
		var msg jetstream.Msg
		msg, err = r.durable.Next(jetstream.FetchContext(poll))
		if err == nil {
			meta, e := msg.Metadata()
			if e != nil || msg.Subject() != subject || meta.Stream != r.Stream || meta.Consumer != r.Consumer {
				return failed(ctx)
			}
			r.pending, r.receipt = msg, rand.Text()
			out := map[string]any{"sequence": meta.Sequence.Stream, "receipt": r.receipt}
			data := msg.Data()
			if len(data) <= contract.MaxPayload && strict.Decode(data, new(json.RawMessage)) == nil {
				out["data"] = json.RawMessage(data)
				if res := result(out); res.Code == "OK" {
					return res
				}
				delete(out, "data")
			}
			// A malformed external message must not permanently block this consumer.
			// The application can explicitly discard it by acknowledging its receipt.
			out["invalid"] = true
			return result(out)
		}
	}
	if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout)) {
		return result(nil)
	}
	return failed(ctx)
}
