# 1. Inject an HTTPS provider into a WASM plugin

[简体中文](runtimes_cn.md)

The application calls only `wrap@1`. The wrapper receives `echo@1` from cloud. Both calls pass through guards. Load the approved module bytes and token in the host and pass these registrations and guards to `wukor.New`. Instance configuration cannot override the endpoint, credentials or data class.

```go
plugins := []wukor.Registration{
    {
        Plugin: contract.Declaration{
            ID: "wrap", Release: "1", Mode: "wasm", Entry: "wrap.wasm",
            Provides: []contract.Capability{"wrap@1"},
            Requires: []contract.Capability{"echo@1"},
        },
        Runtime: wasm.Runtime{Module: moduleBytes},
        Scopes: []string{"/app"},
    },
    {
        Plugin: contract.Declaration{
            ID: "echo", Release: "1", Mode: "remote",
            Entry: "https://plugins.example.org/echo", DataClass: "public",
            Provides: []contract.Capability{"echo@1"},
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
     "dependencies":{"echo@1":"/app#cloud"}},
    {"scope":"/app","name":"cloud","plugin":"echo","release":"1"}
  ],
  "bindings": [
    {"scope":"/app","consumer":"client","capability":"wrap@1"}
  ]
}
```

Keys in `dependencies` must appear in `Requires` or `Optional`. Targets must be visible and provide the requested version. Without an override, an existing matching binding or a unique visible provider wins. Missing optional providers produce preview warnings. Invalid explicit targets, conflicting choices and reachable cycles prevent startup. Private choices create no application routes.

Preview reports injections and remote destinations. Apply starts providers first and retains the old revision on startup failure. Retiring a consumer revokes its caller. Native factories can inspect `spec.Dependencies` and use `deps.Call(ctx, "echo@1", req.Input)`. Process and Remote v1 can provide capabilities only.

## 2. WASM v1

Use `go test -tags wazero ./...` and build applications with `-tags wazero`. Default builds need no engine download. Each instance has its own runtime and linear memory. Defaults are 256 pages (16 MiB) and 32 callbacks per invocation, configurable with `MaxMemoryPages` and `MaxHostCalls`. No WASI imports are available. A trap, timeout or invalid output retires the guest. Preview and apply again to replace it.

Export `memory`, `wukor_buffer() -> i32` and `wukor_invoke_v1`. The host writes the capability, JSON input and JSON settings consecutively at the buffer offset. Invoke receives three i32 pointer/byte-count pairs in that order. Return an i64 containing the output offset in the high 32 bits and JSON length in the low 32 bits. Zero indicates execution failure. Input and output limits are 256 KiB each.

The only available import, `wukor.call`, takes pointer/length pairs for the capability, input and output buffer. It returns the byte count written, -1 for unavailable callback context or exhausted budget, -2 for invalid buffers, -3 for a failed dependency call or -4 for a failed write back. The last two cases may have produced side effects. This example forwards input to echo and writes the result at offset zero.

```wat
(module
  (import "wukor" "call" (func $call (param i32 i32 i32 i32 i32 i32) (result i32)))
  (memory (export "memory") 16)
  (data (i32.const 262144) "echo@1")
  (func (export "wukor_buffer") (result i32) i32.const 262160)
  (func (export "wukor_invoke_v1")
    (param i32 i32 i32 i32 i32 i32) (result i64)
    (local $n i32)
    i32.const 262144 i32.const 6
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
{"wire":1,"plugin":"echo","release":"1","provides":["echo@1"]}
{"id":"r1","capability":"echo@1","timeout_ms":2000,"input":42}
{"id":"r1","code":"OK","output":42}
```

IDs must match. The service receives no instance settings. Interrupted calls may have an unknown outcome and are never replayed automatically. Closing the binding releases local connections only. See the [cross-runtime test](../runtime/wasm/runtime_test.go) and [switch test](../tests/conformance/injection_test.go).
