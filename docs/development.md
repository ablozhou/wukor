<p align="center">
  <img src="imgs/logo.png" alt="Wukor logo" width="112" />
</p>

<h1 align="center">Wukor Development Guide</h1>

<p align="center">
  <a href="development_cn.md"><img src="https://img.shields.io/badge/Language-%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-blue.svg" alt="简体中文"></a>
</p>

Design draft v0.1 · 2026-12-23 · Companion documents: [Architecture](ARCHITECTURE.md) and [Product Requirements](PRD.md)

## 1. First runnable path

Start with a Go host. Workspaces A and B initially share an in-process `text.redact.v1` implementation. Enable a Python subprocess for B, preview the change, check permissions and compatibility, then publish the new binding. Business call sites remain unchanged. If the Python handshake fails, both workspaces continue using the original implementation.

Use synthetic text for verification. Replace each consecutive run of ASCII digits with one `[MASK]`; leave all other characters unchanged. The example verifies interface consistency only. A complete implementation also needs the lifecycle, permission and fault tests below.

## 2. Project layout and file plan

### 2.1 Repository tree

The repository currently contains the host core, Native, Process, Remote and optional WASM runtimes, v1 protocol, Python and TypeScript SDKs, examples and tests. The following tree is a target layout, not the current source tree. The Go host and Go plugins share the root Go module; the Python SDK is packaged separately. See the [runtime guide](runtimes.md).

```text
wukor/
├── go.mod
├── README.md
├── .gitignore
├── .github/
│   └── workflows/
│       └── ci.yml
├── wukor.go
├── options.go
├── scope.go
├── caller.go
├── wukor_test.go
├── contract/
│   ├── capability.go
│   ├── manifest.go
│   ├── config.go
│   ├── manager.go
│   ├── runtime.go
│   ├── call.go
│   ├── guard.go
│   └── errors.go
├── internal/
│   ├── catalog/
│   │   ├── registry.go
│   │   └── registry_test.go
│   ├── plan/
│   │   ├── validate.go
│   │   ├── resolve.go
│   │   ├── graph.go
│   │   ├── diff.go
│   │   └── plan_test.go
│   ├── manager/
│   │   ├── manager.go
│   │   ├── scope.go
│   │   ├── instance.go
│   │   ├── snapshot.go
│   │   ├── rollback.go
│   │   └── manager_test.go
│   ├── dispatch/
│   │   ├── dispatcher.go
│   │   ├── authorize.go
│   │   ├── hooks.go
│   │   └── dispatcher_test.go
│   └── observe/
│       ├── events.go
│       ├── diagnostics.go
│       └── observe_test.go
├── runtime/
│   ├── native/
│   │   ├── runtime.go
│   │   ├── instance.go
│   │   └── runtime_test.go
│   ├── process/
│   │   ├── runtime.go
│   │   ├── handshake.go
│   │   ├── transport.go
│   │   ├── supervisor.go
│   │   └── runtime_test.go
│   ├── wasm/
│   │   └── runtime.go
│   └── remote/
│       └── runtime.go
├── protocol/
│   └── v1/
│       ├── spec.md
│       ├── frame.go
│       ├── codec.go
│       ├── codec_test.go
│       └── testdata/
│           ├── session.jsonl
│           └── invalid.jsonl
├── sdk/
│   └── python/
│       ├── pyproject.toml
│       ├── src/
│       │   └── wukor/
│       │       ├── __init__.py
│       │       ├── plugin.py
│       │       ├── protocol.py
│       │       └── runner.py
│       └── tests/
│           ├── test_protocol.py
│           └── test_runner.py
├── examples/
│   └── redact/
│       ├── README.md
│       ├── api/
│       │   └── redact.go
│       ├── hosts/
│       │   ├── exporter/main.go
│       │   └── logger/main.go
│       ├── plugins/
│       │   ├── native/mask.go
│       │   └── python/mask.py
│       └── config/
│           ├── catalog.json
│           ├── shared.json
│           └── split.json
├── tests/
│   └── conformance/
│       ├── contract_test.go
│       ├── switch_test.go
│       ├── failure_test.go
│       ├── benchmark_test.go
│       └── testdata/
│           ├── redact.json
│           └── worker/main.go
└── docs/
    ├── PRD.md
    ├── ARCHITECTURE.md
    ├── development.md
    └── imgs/
        ├── wukor-plugin-topology.svg
        ├── logo.png
        └── logo-text.png
```

### 2.2 File responsibilities and interface ownership

Section 3 presents public interfaces together for readability. During implementation, split them as shown below. Define each type only once.

| Directory | Files and responsibilities |
| --- | --- |
| Root package `wukor` | `wukor.go` assembles core modules; `options.go` accepts runtimes and policy options; `scope.go` exposes scope operations; `caller.go` returns a call handle bound to a principal and scope |
| `contract/` | `capability.go` defines Capability; `manifest.go` describes releases and dependencies; `config.go` describes instance configuration and bindings; `manager.go` defines Plan and Manager |
| `contract/` | `runtime.go` defines Spec, Runtime and Instance; `call.go` defines Caller, Request and Result; `guard.go` defines CallMeta and Guard; `errors.go` defines Outcome, execution state and error codes |
| `internal/catalog/` | `registry.go` stores approved releases, factories and entry references and provides a read-only view to preflight |
| `internal/plan/` | `validate.go` validates configuration; `resolve.go` matches providers; `graph.go` calculates startup order and cycles; `diff.go` compares revisions, permissions and data destinations |
| `internal/manager/` | `manager.go` coordinates commits and close; `scope.go` tracks ownership; `instance.go` manages state and in-flight counts; `snapshot.go` publishes bindings; `rollback.go` rolls back uncommitted resources |
| `internal/dispatch/` | `dispatcher.go` leases and dispatches to a target; `authorize.go` checks effective permissions; `hooks.go` runs required checks in order |
| `internal/observe/` | `events.go` manages bounded event queues and subscriptions; `diagnostics.go` emits redacted diagnostics, metrics and call outcomes |
| `runtime/native/` | `runtime.go` creates instances from factories; `instance.go` handles in-process calls, cancellation and resource release |
| `runtime/process/` | `runtime.go` creates managed processes; `handshake.go` verifies identity and versions; `transport.go` manages pipes and request correlation; `supervisor.go` handles exit, timeout and reclamation |
| `protocol/v1/` | `spec.md` documents the message contract in section 5; `frame.go` declares frame types; `codec.go` validates encoding and sizes. Go, Python and TypeScript implementations follow the same wire contract |
| `sdk/python/` | `pyproject.toml` defines build and distribution; `__init__.py` exports the public interface; `plugin.py` registers handlers; `protocol.py` encodes/decodes; `runner.py` manages handshake, calls and cancellation |
| `sdk/typescript/` | `package.json` defines the Node.js package; `src/index.ts` exports the worker API; `src/protocol.ts` bounds and validates frames; `src/runner.ts` manages handshake, calls and cancellation |
| `examples/redact/` | `api/` contains business input/output contracts. Both hosts reuse the same plugins. `catalog.json` corresponds to section 4.1; `shared.json` and `split.json` show configurations before and after switching |
| `tests/conformance/` | `contract_test.go` runs cross-language cases; `switch_test.go` verifies scope switching; `failure_test.go` uses faulty subprocesses; `benchmark_test.go` records performance baselines |
| `runtime/wasm/`, `runtime/remote/` | Extension phases implement module execution and remote endpoint binding separately. Register through the same Runtime interface |

### 2.3 Package dependencies and test boundaries

- `contract` depends only on the Go standard library. The root package assembles modules; the host selects and injects concrete runtimes. Adapters must not import the root package or any `internal/` package.
- `internal/plan` operates only on input snapshots. Manager owns instance leases; Dispatcher obtains leases through a restricted interface. The root package connects them to avoid mutual imports.
- Go runtimes share `contract`. Process additionally uses `protocol/v1`. The Python and TypeScript SDKs implement the same protocol independently; shared protocol samples live in `protocol/v1/testdata/`.
- Unit tests for Go packages live beside the package in `*_test.go`. Cross-package tests use public interfaces. Test subprocesses under `testdata/worker/` are compiled as needed into temporary test directories.
- Business types, plugins and configuration in examples do not belong in framework Core. The two `main.go` files are independently buildable example entry points; an embedded host does not need a separate Wukor service.

### 2.4 Phased file creation

| Phase (section 6) | Initial files and directories | Verification entry point |
| --- | --- | --- |
| 1. Contract and preflight | `go.mod`, `README.md`, `.gitignore`, `contract/`, `internal/catalog/`, `internal/plan/` | `go test ./contract/... ./internal/catalog/... ./internal/plan/...` |
| 2. Native runtime | Root package, `internal/manager/`, `runtime/native/`, two example hosts and native plugin | `go test ./...`; verify startup, rollback and shared references |
| 3. Controlled calls | `internal/dispatch/`, `internal/observe/`, `wukor_test.go` | `go test ./internal/dispatch/... ./internal/observe/...` |
| 4. Process runtime | `protocol/v1/`, `runtime/process/`, fault-test process and `failure_test.go` | `go test ./protocol/v1/... ./runtime/process/... ./tests/conformance/...` |
| 5. SDK and release verification | `sdk/python/`, `sdk/typescript/`, plugin examples, workspace configurations, remaining conformance tests and `.github/workflows/ci.yml` | Full checks in section 6.2 |
| 6. Optional extensions | `runtime/wasm/`, `runtime/remote/` and adapter tests | Reuse capability-conformance cases from section 6.1 |

## 3. Go interface draft

The following code can compile independently as a `contract` package. Interfaces constrain call boundaries; configuration loading, policy implementations and concrete runtimes are omitted. Business code receives only `Caller`; application management code holds `Manager`. Deliver these separately.

npm --prefix sdk/typescript install
npm --prefix sdk/typescript run build
npm --prefix sdk/typescript test
npm --prefix sdk/typescript run typecheck
```go
package contract

import (
    "context"
    "encoding/json"
    "time"
)

type Capability string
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
    Provides   []Capability
    Settings   json.RawMessage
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
    Capability                   Capability
    Generation                   uint64
    Deadline                     time.Time
}

type Guard interface {
    Check(ctx context.Context, meta CallMeta) error
}

type Declaration struct {
    ID, Release, Mode, Entry     string
    Provides, Requires, Optional []Capability
    Permissions                  []string
}

type Config struct {
    Revision  uint64           `json:"revision"`
    Instances []ConfigInstance `json:"instances"`
    Bindings  []Binding        `json:"bindings"`
}

type ConfigInstance struct {
    Scope     string          `json:"scope"`
    Name      string          `json:"name"`
    Plugin    string          `json:"plugin"`
    Release   string          `json:"release"`
    ShareWith []string        `json:"shareWith,omitempty"`
    Settings  json.RawMessage `json:"settings,omitempty"`
}

type Binding struct {
    Scope      string     `json:"scope"`
    Consumer   string     `json:"consumer"`
    Capability Capability `json:"capability"`
    Target     string     `json:"target,omitempty"`
}
```

The production contract may add typed convenience APIs without changing the capability boundary. Permission grants remain host-owned; a declaration is a request, not an authorization.

## 4. Options and initialization

### 4.1 Host registration

Register only approved plugin entries in host code. The following is illustrative: `builtin.mask` is a Go factory, while `python.mask` points to an approved interpreter path and script arguments. Executable paths and credentials remain on the host.

```go
options := wukor.Options{
    Plugins: []wukor.Registration{
        {
            Plugin: contract.Declaration{
                ID: "example.mask-go", Release: "1.0.0", Mode: "native",
                Entry: "builtin.mask", Provides: []contract.Capability{"text.redact.v1"},
            },
            Runtime: native.Factory(mask.Start),
            Scopes:  []string{"/app"},
        },
        {
            Plugin: contract.Declaration{
                ID: "example.mask-py", Release: "1.0.0", Mode: "process",
                Entry: "python.mask", Provides: []contract.Capability{"text.redact.v1"},
            },
            Runtime: process.Runtime{Path: approvedPython, Args: scriptArgs, Env: minimalEnv},
            Scopes:  []string{"/app/b"},
        },
    },
    Guards: []contract.Guard{authorization},
}
```

The host must require explicit guards, check that a guard failure never reaches the target, keep the management object private to trusted code, and provide business code only with appropriately scoped callers.

### 4.2 Configuration after switching

```json
{
  "revision": 7,
  "instances": [
    {
      "scope": "/app", "name": "shared", "plugin": "example.mask-go",
      "release": "1.0.0", "shareWith": ["/app/a", "/app/b"]
    },
    {
      "scope": "/app/b", "name": "python", "plugin": "example.mask-py",
      "release": "1.0.0"
    }
  ],
  "bindings": [
    {
      "scope": "/app/a", "consumer": "exporter",
      "capability": "text.redact.v1", "target": "/app#shared"
    },
    {
      "scope": "/app/b", "consumer": "exporter",
      "capability": "text.redact.v1", "target": "/app/b#python"
    }
  ]
}
```

The path, `#` and instance name form a configuration reference; instance names cannot contain `#` or `/`. Runtime generations are separate and non-reusable. `revision` is the expected base revision. The host separately approves the `exporter` principal for the capability in both scopes and approves starting the specified program in B.

### 4.3 Expected outcomes

| Checkpoint | Expected result |
| --- | --- |
| Base revision 7 | A and B both bind to the shared instance; no Python process exists |
| Preview | Add only B's Python instance, show B's binding changing from shared to Python, list process startup requirements, and confirm data remains local |
| Successful Apply | Revision becomes 8; A's instance and generation remain unchanged; B's next call reaches the new process |
| Apply with failed handshake | Revision remains 7; reclaim the new subprocess; both workspaces continue using the shared instance |
| Close B | Remove B's binding and private process; A continues using the shared instance |
| Reuse an old plan | Return a revision conflict and require a new preview; do not start another process |

## 5. Local process protocol v1

### 5.1 Transport rules

The host creates a dedicated pipe pair for each instance. Standard input and output carry one UTF-8 JSON object per line, terminated by LF; flush after writing. Accept CRLF while reading. The current implementation does not connect a stderr pipe, so subprocess stderr is discarded. If diagnostics are required, implement bounded and redacted collection separately. Version 1 supports one request and one response at a time. Host callbacks, streaming and parallel batches are out of scope. Preflight rejects process plugins that require host callbacks.

| Constraint | Initial value | Behavior |
| --- | --- | --- |
| Maximum frame | 1 MiB, including terminator | Bounded read; terminate that generation on oversized or invalid output rather than buffering without limit |
| Business input and output across runtimes | 256 KiB each, measured as UTF-8 JSON | Native and Process share validation; also check the complete frame size before sending |
| Startup deadline | 5 seconds | Includes process start, handshake and configuration acknowledgment; clean up on timeout |
| Call deadline | 10 seconds by default | Use the earlier of caller and host deadlines; include queueing and hooks |
| Cancellation and shutdown grace | 2 seconds each | Terminate that generation if it does not return after cancellation; forcibly reclaim on shutdown timeout |
| Per-instance concurrency | 1 | Core returns `BUSY` when occupied; do not send a second frame |

These are initial values to validate under load. A host may tighten the limits. Reject duplicate keys, unknown message types, missing required fields, invalid types and invalid encoding. Unknown optional fields are allowed only in protocol-defined extension objects.

### 5.2 Message sequence

The following transcript alternates host and plugin frames. The session value is shortened for readability; implementations should generate a fresh random value for every process start.

```jsonl
{"type":"hello","wire":1,"session":"s7","instance":"/app/b#python","generation":1}
{"type":"ready","wire":1,"session":"s7","generation":1,"plugin":"example.mask-py","release":"1.0.0","provides":["text.redact.v1"]}
{"type":"configure","settings":{}}
{"type":"configured"}
{"type":"call","id":"r1","capability":"text.redact.v1","timeout_ms":8000,"input":{"text":"ref=1234"}}
{"type":"result","id":"r1","code":"OK","output":{"text":"ref=[MASK]"}}
{"type":"stop"}
{"type":"stopped"}
```

- `ready` declares the peer's identity and capabilities. The host verifies the process handle, session, generation, release and capability set before sending approved configuration. The instance becomes Ready only after `configured`.
- `timeout_ms` is the remaining budget at dispatch. The host continues enforcing its local deadline; if less than 1 ms remains, return `DEADLINE/not_sent` immediately. A plugin cannot extend the deadline.
- For an already dispatched request, the host sends `{"type":"cancel","id":"r1"}`. The plugin notifies the handler and returns one terminal result after stopping. If the host has already reported a timeout to the caller, a late response is used only to release the slot.
- A business failure may be `{"type":"result","id":"r1","code":"EXECUTION","reason":"RULE_MISSING"}`. Accept only known error fields. The host determines outcome certainty from the dispatch phase; a plugin cannot claim a request was never sent using an error code.
- A wrong request ID, duplicate terminal result or business frame during handshake is a protocol error. Disconnect and clean up that generation. Normal stop must wait for the process to actually exit.

### 5.3 Runnable Python protocol sketch

Save the following as a temporary `mask.py`. The parent sends lines 1, 3, 5 and 7 from section 5.2 to verify a successful handshake, redaction and exit. It uses only the standard library and handles the sequential success path. A production SDK also needs independent read/write loops, cancellation, configuration validation and the limits above.

```python
import json
import re
import sys


def send(frame):
    data = json.dumps(frame, ensure_ascii=False, separators=(",", ":"))
    sys.stdout.buffer.write(data.encode("utf-8") + b"\n")
    sys.stdout.buffer.flush()


for line in sys.stdin.buffer:
    msg = json.loads(line.decode("utf-8"))
    kind = msg["type"]
    if kind == "hello" and msg["wire"] == 1:
        send({"type": "ready", "wire": 1, "session": msg["session"],
              "generation": msg["generation"], "plugin": "example.mask-py",
              "release": "1.0.0", "provides": ["text.redact.v1"]})
    elif kind == "configure":
        send({"type": "configured"})
    elif kind == "call" and msg["capability"] == "text.redact.v1":
        value = re.sub(r"[0-9]+", "[MASK]", msg["input"]["text"])
        send({"type": "result", "id": msg["id"], "code": "OK",
              "output": {"text": value}})
    elif kind == "stop":
        send({"type": "stopped"})
        break
    else:
        sys.exit(2)
```

## 6. Development order and delivery criteria

| Phase | Implementation tasks | Demonstrable result | Requirements |
| --- | --- | --- | --- |
| 1. Contract and preflight | Fix version semantics, declarations, configuration, candidate ordering, dependency graph and diagnostic format | Print bindings and configuration differences without starting instances; accurately locate missing dependencies, conflicts and cycles | A01, A02, A07 |
| 2. Native runtime | Go factories, instance state, scopes, shared references, atomic switching and fault rollback | Two hosts use the same plugin package; closing B does not affect A; failure retains the old snapshot | A03, A04, A08 |
| 3. Controlled calls | Caller handles, permissions, hooks, events, deadlines and request tracing | In denial tests, target invocation count and received payload bytes are zero; logs contain no input text | A05, A06, A07, B03 |
| 4. Process runtime | Bounded codec, startup supervision, handshake, cancellation, exit and error mapping | Go tests simulate process exit, hangs and invalid frames; host can still handle unrelated calls | B01–B04 |
| 5. SDK and release verification | Python SDK, shared test data, two complete example hosts and cross-platform CI | Switch B from Go to Python without recompiling the host; record all required test results | A08, B01, B05 |
| 6. Optional extensions | Verify WASM import permissions/resource limits and remote service identity/data-egress authorization separately | Conformance cases pass across adapters; removing a local binding does not stop a shared remote service | Extension targets |

### 6.1 Requirements-to-test mapping

| ID | Required scenario | Acceptance assertion |
| --- | --- | --- |
| A01 | Unknown configuration, missing fields, duplicate instances and out-of-range settings | Return the exact path; start count is zero |
| A02 | Shuffle registration order 100 times; test multiple candidates, missing optional dependencies and cycles | Bindings/errors are stable; cycle starts and ends with the same node; missing optional dependency does not prevent startup |
| A03 | Third of three dependent instances fails to start, then close repeatedly | Clean up the failed instance first, then stop the first two once each in reverse order; retain old snapshot |
| A04 | Open and close a private scope 100 times while calling a shared service | Private resources, subscriptions and managed processes return to baseline; shared service is uninterrupted |
| A05 | Missing, denied, timed-out or stale authorization check | Deliver no business data to target; child scope cannot expand permission |
| A06 | First of two checks denies; event subscriber fails | Do not execute the second check; subscriber failure does not change business result |
| A07 | Put synthetic secrets and raw input in test requests and exceptions | Request ID finds instance and generation; default logs and metrics contain no sensitive values |
| A08 | Run two example hosts offline | Reuse the same plugin package without a management service |
| B01 | Switch only workspace B; candidate execution mode is unsupported | A retains its binding on success; no silent fallback on failure |
| B02 | Wrong session, generation, protocol, release or capability | Do not leak configuration or payload; subprocess exits; old binding remains |
| B03 | Empty string, non-ASCII text, oversized input, cancellation and late response | Go and Python results/error categories match; each call completes at most once |
| B04 | No response, crash, partial frame, wrong ID and stop timeout | Return within deadline; report unknown after dispatch without terminal result; never replay automatically |

Record cold start, warmed direct Go call, Native and Process separately. Use the same 1 KiB and 64 KiB payloads and report concurrency, sample count, p50, p95, throughput, memory and exit latency. Percentiles require timed samples and cannot be inferred from a single average. Archive the report before release and list platforms not tested and why.
