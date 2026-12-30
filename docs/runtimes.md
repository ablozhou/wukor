# 1. Inject an HTTPS provider into a WASM plugin

[简体中文](runtimes_cn.md)

The application calls only `wrap.v1`. The wrapper receives `echo.v1` from cloud. Both calls pass through guards. Load the approved module bytes and token in the host and pass these registrations and guards to `wukor.New`. Instance configuration cannot override the endpoint, credentials or data class.

```go
plugins := []wukor.Registration{
    {
        Plugin: contract.Declaration{
            ID: "wrap", Release: "1", Mode: "wasm", Entry: "wrap.wasm",
            Provides: []contract.Capability{"wrap.v1"},
            Requires: []contract.Capability{"echo.v1"},
        },
        Runtime: wasm.Runtime{Module: moduleBytes},
        Scopes: []string{"/app"},
    },
    {
        Plugin: contract.Declaration{
            ID: "echo", Release: "1", Mode: "remote",
            Entry: "https://plugins.example.org/echo", DataClass: "public",
            Provides: []contract.Capability{"echo.v1"},
        },
        Runtime: remote.Runtime{Token: serviceToken},
        Scopes: []string{"/app"},
    },
}
```

```json
{
  "revision": 0,
  "instances": [
    {"scope":"/app","name":"wrapper","plugin":"wrap","release":"1",
     "dependencies":{"echo.v1":"/app#cloud"}},
    {"scope":"/app","name":"cloud","plugin":"echo","release":"1"}
  ],
  "bindings": [
    {"scope":"/app","consumer":"client","capability":"wrap.v1"}
  ]
}
```

Keys in `dependencies` must appear in `Requires` or `Optional`. Targets must be visible and provide the requested version. Without an override, an existing matching binding or a unique visible provider wins. Missing optional providers produce preview warnings. Invalid explicit targets, conflicting choices and reachable cycles prevent startup. Private choices create no application routes.

Preview reports injections and remote destinations. Apply starts providers first and retains the old revision on startup failure. Retiring a consumer revokes its caller. Native factories can inspect `spec.Dependencies` and use `deps.Call(ctx, "echo.v1", req.Input)`. Process and Remote v1 can provide capabilities only.

## 2. WASM v1

Use `go test -tags wazero ./...` and build applications with `-tags wazero`. Default builds need no engine download. Each instance has its own runtime and linear memory. Defaults are 256 pages (16 MiB) and 32 callbacks per invocation, configurable with `MaxMemoryPages` and `MaxHostCalls`. No WASI imports are available. A trap, timeout or invalid output retires the guest. Preview and apply again to replace it.

Export `memory`, `wukor_buffer() -> i32` and `wukor_invoke_v1`. The host writes the capability, JSON input and JSON settings consecutively at the buffer offset. Invoke receives three i32 pointer/byte-count pairs in that order. Return an i64 containing the output offset in the high 32 bits and JSON length in the low 32 bits. Zero indicates execution failure. Input and output limits are 256 KiB each.

The only available import, `wukor.call`, takes pointer/length pairs for the capability, input and output buffer. It returns the byte count written, -1 for unavailable callback context or exhausted budget, -2 for invalid buffers, -3 for a failed dependency call or -4 for a failed write back. The last two cases may have produced side effects. This example forwards input to echo and writes the result at offset zero.

```wat
(module
  (import "wukor" "call" (func $call (param i32 i32 i32 i32 i32 i32) (result i32)))
  (memory (export "memory") 16)
  (data (i32.const 262144) "echo.v1")
  (func (export "wukor_buffer") (result i32) i32.const 262160)
  (func (export "wukor_invoke_v1")
    (param i32 i32 i32 i32 i32 i32) (result i64)
    (local $n i32)
    i32.const 262144 i32.const 7
    local.get 2 local.get 3
    i32.const 0 i32.const 262144
    call $call local.tee $n
    i32.const 0 i32.lt_s
    if (result i64)
      i64.const 0
    else
      local.get $n i64.extend_i32_u
    end))
```

## 3. Remote v1

Mount `remote.Handler(declaration, serviceToken, invoke)` on a separate HTTPS server. The service owns concurrency and lifetime. The client uses system roots by default or a private `RootCAs` pool. GET and POST require bearer authentication. Redirects are disabled. Guards should check `Mode`, `Destination`, `DataClass` and principal. The host relies on the registered data class and performs no automatic payload classification or redaction.

GET returns a description. POST invokes the same URL. The lines below show the description, request and result in order.

```jsonl
{"wire":1,"plugin":"echo","release":"1","provides":["echo.v1"]}
{"id":"r1","capability":"echo.v1","timeout_ms":2000,"input":42}
{"id":"r1","code":"OK","output":42}
```

IDs must match. The service receives no instance settings. Interrupted calls may have an unknown outcome and are never replayed automatically. Closing the binding releases local connections only. See the [cross-runtime test](../runtime/wasm/runtime_test.go) and [switch test](../tests/conformance/injection_test.go).

## 4. On-demand loading and distribution

### 4.1 Native plugins

The [file sync module](../examples/filesync) has its own go.mod. Import its root package to call `filesync.Copy` with only standard library dependencies. To use Wukor, register `plugin.New("/app", src, dst)` and the host's guards as in the [integration test](../examples/filesync/plugin/plugin_test.go). The example copies one file per call. It does not watch directories or resolve conflicts. The local replace directive is for development. Before publishing a module, require an available Core release and remove that directive. New Native code requires a rebuild.

```json
{
  "revision": 0,
  "instances": [
    {"scope":"/app","name":"sync","plugin":"example.filesync","release":"1.0.0","lazy":true}
  ],
  "bindings": [
    {"scope":"/app","consumer":"client","capability":"file.sync.v1"}
  ]
}
```

Preview validates releases, settings, scopes and dependencies even for lazy instances. Only nodes reachable from bindings get slots. By default Apply starts providers before consumers and rolls back on startup failure. A lazy route also defers its private dependency chain. Each provider starts on its own first call unless another eager route needs it. Explicit `lazy` takes precedence, including for shared providers.

`Instances()` reports `Deferred=true, Ready=false` until startup succeeds. Invalid or denied calls do not start the plugin. Startup runs within both the call and start deadlines. A concurrent call returns `BUSY`. A startup failure returns `UNAVAILABLE` with `not_sent` unless the call itself expired or was canceled. The published revision stays active. A new call may retry startup. No request is replayed. Keep eager startup for releases that must pass a handshake before publication.

### 4.2 Independently hosted artifacts

Use the optional `github.com/ablozhou/wukor/artifact` package for a host-approved HTTPS release. For a WASM registration, build with `-tags wazero` and set its runtime before calling `wukor.New`.

```go
rt, err := artifact.New(artifact.Source{
    URL: approvedURL, SHA256: approvedDigest,
}, func(data []byte) contract.Runtime {
    return wasm.Runtime{Module: data}
})
if err != nil {
    return err
}
registration.Runtime = rt
```

Pin the SHA-256 hex digest in the trusted registration alongside the exact release. Instance JSON cannot change the URL or digest. The loader blocks redirects and enforces a size limit (32 MiB by default). Each loader caches the adapter in memory after verification. Separate scopes start independent instances. A restart fetches again. There is no disk installation, marketplace search or automatic update. Process plugins still use an approved local executable. Remote providers run on their own server.
