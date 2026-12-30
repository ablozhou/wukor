<p align="center">
  <img src="docs/imgs/logo.png" alt="Wukor icon" width="128" />
</p>

<h1 align="center">Wukor</h1>

<p align="center">
  <strong>A universal, language-agnostic plugin framework with composable components, dependency injection, unified lifecycle management, and native, WASM, process and remote execution.</strong>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="License"></a>
  <a href="README_CN.md"><img src="https://img.shields.io/badge/Language-%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-blue.svg" alt="简体中文"></a>
  <a href="docs/PRD.md"><img src="https://img.shields.io/badge/PRD-Document-brightgreen.svg" alt="Product Requirements"></a>
  <a href="docs/ARCHITECTURE.md"><img src="https://img.shields.io/badge/Architecture-Specification-orange.svg" alt="Architecture"></a>
  <a href="docs/development.md"><img src="https://img.shields.io/badge/Developer-Guide-teal.svg" alt="Developer Guide"></a>
</p>

Wukor is an embeddable Go plugin host. A caller requests a versioned capability such as `text.redact.v1`. Workspace bindings select linked Go code, a managed local process, an in-process WASM module or an HTTPS service. Import only the adapters and plugins you use.

The optional [NATS plugin](plugins/nats) supports live messaging and offline delivery via JetStream. Loomex can classify and publish new Astarex sources or save drafts for review. Other subscribers can consume the same events independently.

The [standalone file sync module](examples/filesync) demonstrates a single native plugin. Set `"lazy": true` on its instance to defer startup until the first authorized call. See [on-demand loading and distribution](docs/runtimes.md#4-on-demand-loading-and-distribution).

```sh
go -C examples/filesync test ./...
```

![Wukor Core and four runtime types](docs/imgs/wukor-plugin-topology.svg)

## 1. Run the example

Use Go 1.22 or newer. The process example and integration tests require Python 3.10 or newer on PATH. Run from the repository root. No external service, Go module download or Python package installation is required.

```sh
go run ./examples/redact/hosts/exporter
go run ./examples/redact/hosts/logger
```

The exporter applies two complete configurations. The same calls are made before and after the switch.

| Revision | Workspace A | Workspace B |
| --- | --- | --- |
| 1 | Shared Go instance | Shared Go instance |
| 2 | Same Go instance | Private Python process |

Both implementations convert `ref=1234` to `ref=[MASK]`. Closing B releases the Python process while the shared instance stays available. The logger uses the same Go factory in another host. The masking rule is a test fixture, not a production redaction policy.

For a Go-only run use `go run ./examples/redact/hosts/exporter -native-only`.

## 2. Embed the host

The working example in [demo.go](examples/redact/demo.go) registers the approved runtime, entry point, launch scopes and required guards. The host owns these settings. Give application code only a scoped `contract.Caller` created for an authenticated principal.

```go
p, err := host.Preview(ctx, config)
if err != nil {
    return err
}
if _, err = host.Apply(ctx, p.ID); err != nil {
    return err
}
caller := host.Caller("/app/b", "exporter")
r := caller.Call(ctx, "text.redact.v1", json.RawMessage(`{"text":"ref=1234"}`))
```

- Always call `host.Close` during shutdown. Use `CloseScope` to remove a scope and its descendants.
- Start with [shared.json](examples/redact/config/shared.json), then apply [split.json](examples/redact/config/split.json). Each configuration carries the expected current revision, starting at zero.
- A successful preview supersedes the previous plan. Apply consumes it once. A failure before publication rolls back new instances. A cleanup error after publication returns the committed revision.
- Explicit bindings are resolved by scope, consumer and capability. Omit the target only when the provider is unambiguous. Shared providers must explicitly list every child scope.
- Native plugins receive a caller restricted to declared dependencies. Plugins must cooperate with context cancellation. Do not reenter management operations from lifecycle hooks.
- Guards run in order before dispatch. A denied request never reaches the handler. `Events()` is a bounded best-effort channel for a single reader. It omits payloads and stays open for the lifetime of the host. `DroppedEvents()` reports events discarded when the buffer is full. `Instances()` reports the active generation and runtime.
- Check `Outcome` as well as `Code`. An unknown outcome may already have produced side effects. Wukor does not replay it.

## 3. Write a process plugin

See [mask.py](examples/redact/plugins/python/mask.py). The example sets PYTHONPATH to the local SDK. For standalone use install `sdk/python` in an isolated environment. A handler receives the decoded JSON input, instance settings and a cancellation event. Keep stdout exclusively for the [v1 protocol](protocol/v1/spec.md).

The TypeScript SDK is in `sdk/typescript`. Build it with `npm --prefix sdk/typescript install` and `npm --prefix sdk/typescript run build`. Its `serve` function accepts capability handlers that receive decoded input, settings and an `AbortSignal`; stdout remains reserved for protocol frames. Node.js 22.6 or newer is required.

## 4. Inject dependencies and select runtimes

Declare dependencies in `Declaration.Requires` and `Optional`. The planner selects a unique visible provider. When several match, set `"dependencies":{"echo.v1":"/app#cloud"}` on the consuming instance. This selection stays private. The application gets only the routes listed in `bindings`.

Native factories receive a scoped caller and a snapshot of available providers in `Spec.Dependencies`. WASM guests can call providers through `wukor.call`. Process and Remote v1 can supply capabilities but cannot call back into the host.

See the [runtime guide](docs/runtimes.md) for registration, the WASM ABI and the HTTPS contract. The [integration test](tests/conformance/injection_test.go) switches a dependency from Go to HTTPS and exercises rollback.

## 5. Verify

```sh
go test ./...
go vet ./...
python -m unittest discover -s sdk/python/tests -v
npm --prefix sdk/typescript test
npm --prefix sdk/typescript run typecheck
```

Run `go test -tags wazero ./...` to include the in-process WASM engine and WASM-to-HTTPS test. This build downloads wazero on first use. CI is configured for Windows, macOS and Linux. On a supported system with cgo and a C compiler, also run `go test -race ./...`.

## 6. Scope of this build

This is a development build for trusted plugins. It supports one in-flight call per instance, bounded unary JSON messages, per-call guards and explicit configuration changes. A busy instance returns BUSY. A process lost to a fault or canceled call can be replaced by previewing and applying the desired configuration again at the current revision.

Native plugins share the host's permissions. A subprocess is not an OS sandbox. The host decides which programs and environments to trust. This version does not implement host resource grants, process-to-host callbacks, automatic restart, distributed discovery or streaming.

The [PRD](docs/PRD.md), [architecture](docs/ARCHITECTURE.md) and [development guide](docs/development.md) describe the wider target. Some planned packages are combined in this build. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
