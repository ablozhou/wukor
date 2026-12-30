// Package natsplugin provides bounded JSON messaging over Core NATS and JetStream.
package natsplugin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"time"

	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	ID                          = "wukor.nats"
	Release                     = "1.0.0"
	Publish contract.Capability = "nats.publish.v1"
	Request contract.Capability = "nats.request.v1"
	Receive contract.Capability = "nats.receive.v1"
	Ack     contract.Capability = "nats.ack.v1"
)

func Capabilities() []contract.Capability {
	return []contract.Capability{Publish, Request, Receive, Ack}
}

// Config is supplied by the host, never by a business call or instance settings.
type Config struct {
	URL         string             `json:"url"`
	Credentials string             `json:"credentials,omitempty"`
	Subjects    map[string]Subject `json:"subjects"`
}

// Subject grants operations on one literal subject. Stream selects JetStream.
// A durable receiver needs a Consumer name unique to its subscription.
type Subject struct {
	Publish   bool   `json:"publish,omitempty"`
	Request   bool   `json:"request,omitempty"`
	Receive   bool   `json:"receive,omitempty"`
	Stream    string `json:"stream,omitempty"`
	Consumer  string `json:"consumer,omitempty"`
	AckWaitMS int    `json:"ack_wait_ms,omitempty"`
}

var (
	literal = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*$`)
	name    = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

func (cfg Config) validate() error {
	if cfg.URL == "" || len(cfg.Subjects) == 0 {
		return errors.New("NATS URL and subjects required")
	}
	for subject, s := range cfg.Subjects {
		if !literal.MatchString(subject) || !(s.Publish || s.Request || s.Receive) ||
			(s.Stream == "" && s.Consumer != "") ||
			(s.Stream != "" && (!name.MatchString(s.Stream) || s.Request || s.Receive != (s.Consumer != ""))) ||
			(s.Consumer != "" && !name.MatchString(s.Consumer)) ||
			(s.AckWaitMS != 0 && (s.Consumer == "" || s.AckWaitMS < 1 || s.AckWaitMS > 86400000)) {
			return fmt.Errorf("invalid NATS subject configuration for %q", subject)
		}
	}
	return nil
}

// New registers a native plugin with a private copy of the host's grants.
func New(scope string, cfg Config) (wukor.Registration, error) {
	if err := cfg.validate(); err != nil {
		return wukor.Registration{}, err
	}
	cfg.Subjects = maps.Clone(cfg.Subjects)
	return wukor.Registration{
		Plugin: contract.Declaration{ID: ID, Release: Release, Mode: "native", Entry: ID, Provides: Capabilities()},
		Scopes: []string{scope},
		Runtime: native.Factory(func(ctx context.Context, _ contract.Spec, _ contract.Caller) (contract.Instance, error) {
			return start(ctx, cfg)
		}),
	}, nil
}

type instance struct {
	nc     *nats.Conn
	js     jetstream.JetStream
	routes map[string]*route
}

type route struct {
	Subject
	live    *nats.Subscription
	durable jetstream.Consumer
	// MaxAckPending=1 bounds retained delivery state to one message per consumer.
	pending jetstream.Msg
	receipt string
}

// Start opens a standalone instance for the stdio worker. Serialize Invoke calls.
func Start(ctx context.Context, cfg Config) (contract.Instance, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return start(ctx, cfg)
}

func start(ctx context.Context, cfg Config) (contract.Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	timeout := 2 * time.Second
	if d, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(d))
	}
	opts := []nats.Option{
		nats.Name(ID), nats.Timeout(timeout), nats.MaxReconnects(-1),
		nats.ReconnectBufSize(-1), nats.SyncQueueLen(64),
	}
	if cfg.Credentials != "" {
		opts = append(opts, nats.UserCredentials(cfg.Credentials))
	}
	nc, err := nats.Connect(cfg.URL, opts...)
	if err != nil {
		return nil, errors.New("NATS connection failed")
	}
	p := &instance{nc: nc, routes: make(map[string]*route)}
	if err := p.setup(ctx, cfg); err != nil {
		nc.Close()
		return nil, err
	}
	return p, nil
}

func (p *instance) setup(ctx context.Context, cfg Config) error {
	var err error
	p.js, err = jetstream.New(p.nc)
	if err != nil {
		return err
	}
	for subject, s := range cfg.Subjects {
		r := &route{Subject: s}
		p.routes[subject] = r
		if !s.Receive {
			continue
		}
		if s.Stream == "" {
			r.live, err = p.nc.SubscribeSync(subject)
		} else {
			// CreateConsumer reuses a matching durable and rejects incompatible ones.
			r.durable, err = p.js.CreateConsumer(ctx, s.Stream, jetstream.ConsumerConfig{
				Durable: s.Consumer, FilterSubject: subject, DeliverPolicy: jetstream.DeliverAllPolicy,
				AckPolicy: jetstream.AckExplicitPolicy, MaxAckPending: 1,
				AckWait: time.Duration(s.AckWaitMS) * time.Millisecond,
			})
		}
		if err != nil {
			return fmt.Errorf("subscribe %s: %w", subject, err)
		}
	}
	return p.nc.FlushWithContext(ctx)
}

func (p *instance) Alive() bool { return !p.nc.IsClosed() }
func (p *instance) Stop(context.Context) error {
	p.nc.Close()
	return nil
}
