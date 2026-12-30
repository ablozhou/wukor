<p align="center">
  <img src="imgs/logo.png" alt="Wukor logo" width="112" />
</p>

<h1 align="center">Wukor Architecture</h1>

<p align="center">
  <a href="ARCHITECTURE_CN.md"><img src="https://img.shields.io/badge/Language-%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-blue.svg" alt="简体中文"></a>
</p>

Design draft v0.1 · 2026-12-23 · Requirements: [A01–A08 and B01–B05](PRD.md)

## 1. Overall architecture

Wukor is a plugin runtime embedded in a Go application. Business code holds a call handle bound to a caller and scope, and makes requests by capability name and interface major version. Core selects instances, checks authorization, manages resources and normalizes results. Execution adapters perform calls at the selected location.

![Wukor Core and four runtime types](imgs/wukor-plugin-topology.svg)

The **first deliverable** covers Native and Process. A Go host and the Python or TypeScript worker SDK verify switching between in-process and out-of-process implementations. WASM and Remote retain separate adapter boundaries. Node.js, wazero, Extism and gRPC in the diagram are optional implementation examples. This document describes intended behavior; code and protocol examples are in the [Development Guide](development.md).

### 1.1 Major design choices

Core imports contracts and internal planning and validation packages only. Keep business logic independent of Wukor and publish its adapter separately from Core. Host registrations select runtime implementations and optionally a pinned artifact loader. The planner walks from application bindings through dependencies. An explicit lazy instance ends eager traversal along that path. Providers shared with an eager path still start during Apply unless explicitly lazy. The resulting snapshot contains routable slots for deferred instances. Each slot starts under its existing call lease after guards pass. See [runtime semantics](runtimes.md#4-on-demand-loading-and-distribution).

| Question | Proposal | Trade-offs and conditions |
| --- | --- | --- |
| How to embed | Link the Go library directly; the host explicitly registers factories and available runtimes | New native code requires rebuilding the host. Switching among registered implementations does not |
| How to organize plugins | Borrow service dependencies, scopes and revocable registrations from Cordis; keep Core dependent only on Go interfaces | Existing JavaScript plugins need adaptation. The host does not need a resident Node.js process |
| How to communicate locally | In the first version, the host starts a subprocess and exchanges one JSON object per line over bidirectional standard streams | No port allocation. Suited to bounded request/response calls, not audio streams or large files |
| How to integrate existing plugins | Add adapters for specific services already using HashiCorp go-plugin | Reuse existing clients and protocols; map each service to capabilities rather than assuming arbitrary plugins load directly |
| How to extend | Optionally use wazero or Extism for WASM, and gRPC for remote adapters | Add independently for concrete use cases. Core and native applications do not depend on them in the first version |

### 1.2 Modules and data flow

Management operations create a new binding snapshot. Requests read only the published snapshot; they do not re-resolve dependencies or read configuration files during a call.

```mermaid
flowchart TB
    Config["Host configuration and plugin catalog"] --> Plan["Validation and dependency resolution"]
    Plan --> Manager["Instance lifecycle management"]
    Manager --> Snapshot["Ready instances and binding snapshot"]
    App["Business module"] --> Call["Call handle"]
    Snapshot --> Call
    Call --> Guard["Authorization and pre-dispatch checks"]
    Guard -->|Allow| Runtime["Execution adapter"]
    Guard -->|Deny| Result["Unified result and diagnostics"]
    Runtime --> Result
```

| Module | State or behavior it exclusively owns | Constraint |
| --- | --- | --- |
| Catalog | Trusted plugin declarations, versions, available factories and entry references | Host registrations only. Workspace configuration cannot specify arbitrary commands or override declarations |
| Planner | Normalize configuration, resolve dependencies, calculate impact and startup order | Pure computation: does not start plugins, access remote systems or retrieve secrets |
| Manager | Instance state, startup batches, replacement and close | Serialize configuration commits per host. Do not hold registry locks while calling plugins |
| Scope | Scope tree, inheritance boundaries, resource ownership and in-flight requests | Sharing grants use, not destruction; the creator owns destruction |
| Dispatcher | Select binding, pre-call checks, deadlines, errors and outcome certainty | Business code and plugins use this entry point; do not expose underlying instance references |
| Runtime | Prepare instances, execute requests, cancel and clean up | Receives only an already selected instance. Must not select a fallback provider or retry |
| Observer | Redacted diagnostics, metrics and event subscriptions | Bounded queues; subscriber failure cannot change call results |

## 2. Objects and versions

| Object | Example identifier | Rule |
| --- | --- | --- |
| Plugin release | `example.mask-go`, `1.2.0` | Uniquely identifies a trusted implementation. Installation and approval are performed by the host |
| Capability | `text.redact.v1` | Exact major-version matching. The capability owner defines input, output and error contracts |
| Communication protocol | `wire=1` | Used only between processes. The capability set is also checked after a successful handshake |
| Scope | `/app/workspaces/b` | The host creates an unforgeable internal handle; the path is only for configuration and diagnostics |
| Instance | `/app/workspaces/b + mask` | Names are unique within a scope. One release may have multiple configured instances |
| Instance generation | `mask#7` | Each replacement or restart gets a new generation; a late response cannot complete a call for a new generation |
| Binding | `(scope, consumer, capability) → (owner, instance, generation)` | Each single-provider capability binds to exactly one ready instance. Caller identity comes from the host, never from business payloads |

The host supplies three kinds of input. A plugin declaration describes provided and required capabilities, configuration constraints and requested permissions. Instance configuration selects releases, execution modes and settings. Host policy decides which programs may start, who may call what and which controlled resources plugins can access.

## 3. Configuration, dependencies and transaction boundaries

### 3.1 Resolution rules

1. Merge declaration defaults, host settings and current-scope overrides while recording each field's source. Do not allow configuration to change host-managed entry points or permission ceilings. Unknown keys, duplicate keys, type errors and missing fields return a field path.
2. Index by instance ID and capability. Candidates include only enabled instances in the current scope and explicitly shared parent instances, then are filtered by interface major version, platform and execution mode.
3. Explicit bindings take precedence; fail if a selected target is unavailable. With no explicit target, bind a unique candidate automatically and return a sorted candidate list when ambiguous. Inject an unavailable state for a missing optional dependency; selected optional dependencies still participate in cycle detection.
4. Starting from host-declared call roots and resident instances, compute reachable dependencies. Edges point from provider to consumer. Sort by stable ID and topologically order. Use depth-first search on remaining nodes to report closed cycles and the capability on each edge. Static errors must result in zero new processes.
5. Produce a plan with its base revision, listing additions, retained instances, replacements, removals, caller changes, permission differences, data destinations and conditions requiring runtime verification. If catalog, configuration or policy versions change before commit, reject the stale plan and require a new preview.

### 3.2 Publication and rollback

For example, switch workspace B from a shared Go plugin to a private Python instance while leaving A's binding and shared instance unchanged.

```mermaid
sequenceDiagram
    participant H as Host
    participant M as Manager
    participant P as NewInstance
    participant S as Snapshot
    H->>M: Submit confirmed plan
    M->>P: Start and verify protocol and capabilities
    alt New instance is ready and plan is current
        P-->>M: Ready
        M->>S: Publish one snapshot
        M-->>H: Return new revision
        M->>M: Drain old calls and clean unreferenced instances
    else Startup fails or plan expires
        M->>P: Roll back resources created by this batch, in reverse order
        M-->>H: Keep old snapshot and return the cause
    end
```

- **Before publication.** The new batch uses private bindings. Start consumers only after their dependencies are ready. Preparation may initialize resources but must not perform external business writes. On failure, clean up resources acquired by the failing instance, then roll back newly created instances in reverse order.
- **At publication.** Publish all affected bindings in one immutable snapshot. When acquiring an instance lease, verify its generation and accepting state. If a switch occurs before dispatch, select once more and re-authorize. Dispatched calls remain on the old instance.
- **After publication.** Stop accepting calls for the old generation and wait for in-flight calls. On timeout, signal cancellation and record unfinished work. Report cleanup errors separately; do not roll back the new binding. If exclusive resources cannot coexist, identify the required downtime in the preview and do not promise zero-downtime rollback.

Rollback covers only bindings and registrations managed by Wukor. Business interfaces define compensation for external operations that have already committed.

## 4. Lifecycle and concurrency

| State | Accepts new requests | Entry and exit conditions |
| --- | --- | --- |
| Planned | No | Preflight is complete; waiting to execute |
| Starting | No | Create resources, handshake and prepare dependencies. Success becomes Ready; failure becomes Failed |
| Ready | Only when published and authorized | May be leased. Replacement or disable enters Draining; abnormal exit enters Failed |
| Draining | No | Wait for in-flight calls and cancel on timeout. After cleanup, enter Stopped |
| Failed | No | Preserve root cause, remove routes and clean residual resources. Restart creates a new generation |
| Stopped | No | Terminal state. Repeated close returns the first cleanup result |

### 4.1 Ownership and shutdown order

Scopes are layered by application, workspace and session. Each instance registers its cancellation functions, subscriptions, temporary files and managed processes. Register cleanup immediately after acquiring a resource so partially completed startup can also roll back in reverse order.

On close, mark the scope as closing, reject new leases and subscriptions, recursively close child scopes, cancel in-flight work and release instances in reverse dependency order. Destroy a private instance only after its final reference is released. Closing a child returns borrowed parent resources without destroying them. Before explicitly closing a shared provider, identify its consumers and unbind or rebind them.

### 4.2 Concurrency constraints

- Read paths briefly lock an instance to check state and increment its lease count. Never hold locks while running plugins, hooks, event callbacks, network I/O or waiting for process exit.
- Each request completes at most once. When timeout races with a normal response, the first completion notifies the caller; late results are used only for resource reclamation. If native code ignores cancellation, retain its resource lease until it actually exits.
- The manifest sets a per-instance concurrency ceiling, which the host may tighten. In the first version, each local process handles one request at a time and immediately returns `BUSY` when occupied. Different instances may run concurrently.
- The Planner blocks static dependency cycles. Runtime nested calls inherit deadlines and check visited instances and maximum depth. Authorization uses a separate restricted call path and must not recursively trigger itself.

## 5. Call flow

```mermaid
sequenceDiagram
    participant C as Caller
    participant D as Dispatcher
    participant G as Guard
    participant R as Runtime
    C->>D: Call(ctx, capability, input)
    D->>D: Validate input, then select and lease instance
    D->>G: Check principal, scope, resources and destination
    alt Check is missing, denied or timed out
        G-->>D: Denial
        D-->>C: Not dispatched
    else All checks pass
        G-->>D: Allow
        D->>R: Dispatch once
        R-->>D: Response, error or connection loss
        D-->>C: Result and execution outcome
    end
    D->>D: Record diagnostics and schedule cleanup
```

### 5.1 Permission and data boundaries

1. The host issues a caller handle bound to a scope. Effective permissions are constrained by the parent ceiling, local grants and caller identity. Plugin-declared permissions are requests only.
2. Before a call, check caller eligibility, host resources available to the provider, data categories and destination, then run required hooks in configured order. Denial, missing checks, errors or timeouts stop dispatch. When unauthorized, the target must receive zero business bytes.
3. Bind each decision to caller, instance generation, policy revision, capability and target address. If any changes before dispatch, discard the decision. Canceling a dispatched call cannot retract data already transmitted.
4. Native plugins are trusted code. Separate processes isolate lifecycle and some failures. To restrict filesystem or network access, deployment must provide a separate identity and system-level restrictions. The first version does not run programs from untrusted sources.

### 5.2 Errors and execution outcomes

Separate the error cause from execution outcome. Callers use the outcome to decide whether to query business state; Wukor does not replay business requests by default.

| Outcome | Meaning | Typical causes |
| --- | --- | --- |
| `not_sent` | Confirmed not to have entered target processing | No binding, denied, oversized input, startup failure, canceled before dispatch |
| `completed` | Received and validated the target's final result; it may be success or failure | Normal response, explicit plugin business error |
| `unknown` | Dispatch was attempted but no trustworthy terminal result is available | Interrupted write, timeout during execution, process crash, invalid response |

Unified error categories include `CONFIG`, `DEPENDENCY`, `VERSION`, `DENIED`, `INVALID_INPUT`, `BUSY`, `CANCELED`, `DEADLINE`, `UNAVAILABLE`, `PROTOCOL` and `EXECUTION`. An incompatible handshake is `VERSION/not_sent`. A malformed response after dispatch is `PROTOCOL/unknown`. A request ID alone does not provide business idempotency.

## 6. Execution adapters

### 6.1 Native

The host registers Go factories and creates handlers per instance. The contract package performs capability-specific type conversion. The first version uses UTF-8 JSON as the shared business payload; Go passes a read-only byte view directly to avoid transport overhead. Copy or transfer ownership when crossing concurrency boundaries. Future typed convenience APIs must use the same check path.

Recoverable panics are caught in the call goroutine, recorded as redacted diagnostics and returned with an unknown outcome. Plugins manage goroutines they create. Go context signals cancellation; it does not prove that a handler has exited.

### 6.2 Process

- Obtain absolute executable paths, argument arrays, working directories and minimal environment variables from host-approved entries. Start the process directly; never concatenate user input into a command. Each instance generation owns a pipe pair and process handle.
- Standard input and output carry protocol frames only. Continuously drain stderr and retain only a limited, redacted summary. The handshake verifies startup identity, generation, plugin ID, release, protocol and capabilities. A random correlation value identifies stale responses but does not prove executable provenance.
- Use an independent read loop for responses and serialize writes with deadlines. Control frames must not be blocked by business handlers. On cancellation after dispatch, return to the caller first, then wait for the plugin or terminate that generation. Do not reuse the instance slot before a terminal state is confirmed.
- One supervisor owns shutdown and process waiting. On normal shutdown, stop new calls, send the stop frame, close input, drain output and stderr, then wait for exit. On blocked pipes or timeout, terminate the managed process, close remaining handles and record the exit. Do not claim that terminating one process also cleans up its process tree.

The TypeScript worker SDK exposes `serve(pluginId, release, handlers, configure?)`. Handlers receive decoded JSON input, instance settings and an `AbortSignal`; the SDK owns the v1 handshake, bounded JSONL framing, cancellation and stop acknowledgement. Worker code must keep stdout exclusively for protocol frames.

### 6.3 WASM and Remote

The current adapters use in-process wazero and JSON over HTTPS. See the [runtime guide](runtimes.md).

| Aspect | WASM extension | Remote extension |
| --- | --- | --- |
| Enablement | Match module format, exports, memory limits and host-import allowlist | Match service address, identity, capability version, data category and authorization |
| Calls | Adapter converts input/output and limits memory, execution time and host calls | Send minimal metadata, request ID and remaining deadline over an authenticated encrypted connection |
| Faults | Isolate a trapped or timed-out instance; recreate before reuse | Distinguish pre-connection failure from post-dispatch interruption; never silently fall back to another destination |
| Release | Release module instances and reference-count shared compiled caches | Release local connections or leases without stopping a shared remote service |

WASM requires a module ABI. wazero provides a runtime; Extism plugins must follow its interface contract. For remote gRPC, verify retry settings in clients, proxies and gateways to prevent redispatch of operations with unknown outcomes. Wukor binds endpoints; external service discovery may supply their addresses.

## 7. Observability and troubleshooting

| Signal | Minimum fields | Use |
| --- | --- | --- |
| Instance snapshot | Scope, instance, generation, mode, binding, state, in-flight count and latest error | Explain why an implementation was selected and whether it can be disabled |
| Call record | Request ID, policy revision, target, latency, error code and outcome | Distinguish authorization denial, handshake failure and unknown business result |
| Metrics | Requests, latency, denials, abnormal exits and dropped events by mode and low-cardinality error category | Detect systemic failures. Do not use request IDs or workspace paths as metric labels |
| Events | Type, time, scope, instance generation and redacted summary | Bounded asynchronous delivery. Count/alert on ordinary event backlog; never implement mandatory authorization via ordinary events |

By default, diagnostics do not retain inputs, outputs, raw exception text, credentials, environment variables or full configuration. Readers see only authorized scopes. Core exposes observation interfaces; the host chooses logging, metrics and OpenTelemetry exporters.

The current implementation exposes `Host.DroppedEvents()` to report events discarded when the bounded event buffer is full.

## 8. External interfaces to verify during implementation

- [Go context](https://pkg.go.dev/context#CancelFunc) and [os/exec](https://pkg.go.dev/os/exec#Cmd.StdoutPipe) for cancellation and process-pipe shutdown order.
- [HashiCorp go-plugin](https://github.com/hashicorp/go-plugin) for the boundary to existing local plugins.
- [wazero RuntimeConfig](https://pkg.go.dev/github.com/tetratelabs/wazero#RuntimeConfig) and [Extism Go SDK](https://github.com/extism/go-sdk) for module restrictions and host functions.
- [gRPC authentication](https://grpc.io/docs/guides/auth/) and [retry semantics](https://grpc.io/docs/guides/retry/) for remote identity and replay behavior.
