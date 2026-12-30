// Package contract defines the boundary between hosts, plugins and runtimes.
package contract

import (
	"context"
	"encoding/json"
	"regexp"
	"time"
)

// Capability is an exact name and interface major, for example text.redact.v1.
type Capability string

var capabilityRE = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*\.v[1-9][0-9]*$`)

func (c Capability) Valid() bool { return capabilityRE.MatchString(string(c)) }

type Outcome string

const (
	NotSent   Outcome = "not_sent"
	Completed Outcome = "completed"
	Unknown   Outcome = "unknown"
)

type Result struct {
	RequestID string
	Outcome   Outcome
	Code      string
	Output    json.RawMessage
}

type Caller interface {
	Call(ctx context.Context, capability Capability, input json.RawMessage) Result
}

type Plan struct {
	ID           string
	BaseRevision uint64
	Changes      []string
	Warnings     []string
}

type Manager interface {
	Preview(ctx context.Context, config json.RawMessage) (Plan, error)
	Apply(ctx context.Context, planID string) (revision uint64, err error)
	CloseScope(ctx context.Context, scope string) error
}

type Spec struct {
	PluginID   string
	Release    string
	InstanceID string
	Generation uint64
	Mode       string
	EntryRef   string
	DataClass  string
	Provides   []Capability
	// Dependencies maps available capabilities to their bound instance IDs.
	Dependencies map[Capability]string
	Settings     json.RawMessage
}

type Request struct {
	ID         string
	Capability Capability
	Input      json.RawMessage
}

type Runtime interface {
	Start(ctx context.Context, spec Spec, dependencies Caller) (Instance, error)
}

type Instance interface {
	Invoke(ctx context.Context, req Request) Result
	Stop(ctx context.Context) error
}

type CallMeta struct {
	ID, Principal, Scope, Target string
	Mode, Destination, DataClass string
	Capability                   Capability
	Generation                   uint64
	Deadline                     time.Time
}

type Guard interface {
	Check(ctx context.Context, meta CallMeta) error
}

type GuardFunc func(context.Context, CallMeta) error

func (g GuardFunc) Check(ctx context.Context, m CallMeta) error { return g(ctx, m) }

type Declaration struct {
	ID, Release, Mode, Entry string
	// DataClass identifies the data approved for a remote endpoint.
	DataClass                    string
	Provides, Requires, Optional []Capability
	Permissions                  []string
}

type Config struct {
	Revision  uint64           `json:"revision"`
	Instances []ConfigInstance `json:"instances"`
	Bindings  []Binding        `json:"bindings"`
}
type ConfigInstance struct {
	Scope        string                `json:"scope"`
	Name         string                `json:"name"`
	Plugin       string                `json:"plugin"`
	Release      string                `json:"release"`
	Lazy         bool                  `json:"lazy,omitempty"`
	ShareWith    []string              `json:"shareWith,omitempty"`
	Dependencies map[Capability]string `json:"dependencies,omitempty"`
	Settings     json.RawMessage       `json:"settings,omitempty"`
}
type Binding struct {
	Scope      string     `json:"scope"`
	Consumer   string     `json:"consumer"`
	Capability Capability `json:"capability"`
	Target     string     `json:"target,omitempty"`
}

const MaxPayload = 256 << 10

func ErrorCode(ctx context.Context) string {
	if ctx.Err() == context.DeadlineExceeded {
		return "DEADLINE"
	}
	return "CANCELED"
}

type Health interface{ Alive() bool }
