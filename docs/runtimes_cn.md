# 1. 把远端服务注入 WASM 插件

[English](runtimes.md)

应用只调用 `wrap.v1`。宿主给 wrapper 注入 `echo.v1`，目标是 cloud。插件之间的调用也经过 Guard。宿主负责加载已批准的模块字节 `moduleBytes` 和凭据 `serviceToken`，将以下注册项和 Guard 一起传给 `wukor.New`。入口、凭据和数据类别不能由实例配置覆盖。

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

`dependencies` 的键必须出现在插件的 `Requires` 或 `Optional` 声明中。指定的实例必须可见且提供该版本的能力。省略目标时，宿主沿用已有的同名绑定，或选择唯一可见的提供者。未满足的可选依赖会出现在预览警告中。显式目标失效、声明冲突和依赖环会阻止启动。私有选择不会为应用创建调用入口。

Preview 列出注入关系和远程目的地。Apply 先启动提供者，再创建消费者。切换失败时旧版本继续服务。旧消费者退出后，其 Caller 失效。Native 工厂使用 `deps.Call(ctx, "echo.v1", req.Input)` 调用依赖，可从 `spec.Dependencies` 查询实际绑定。Process 和 Remote v1 只能提供能力，不能回调宿主。

## 2. WASM v1

运行 `go test -tags wazero ./...` 验证进程内引擎。构建使用该引擎的应用时同样传入 `-tags wazero`。默认构建无需下载引擎。每个实例独享运行时和线性内存，默认上限为 256 页（16 MiB），每次调用最多回调 32 次。用 `MaxMemoryPages` 和 `MaxHostCalls` 调整。没有 WASI 导入。超时、陷阱或无效输出会使实例失效，重新预览并应用可替换它。

模块导出 `memory`、`wukor_buffer() -> i32` 和 `wukor_invoke_v1`。宿主从 buffer 指定的起点连续写入能力名、JSON 输入、JSON 设置。invoke 依次接收三组 i32 指针及字节数。返回 i64 的高 32 位为输出偏移，低 32 位为 JSON 长度。零表示执行失败。业务输入和输出各限 256 KiB。

唯一可用的导入 `wukor.call` 依次接收能力名、输入、输出缓冲区的指针和长度。它返回写入字节数。负值 -1 表示当前无法回调或预算用尽，-2 表示缓冲区无效，-3 表示依赖调用未成功，-4 表示写回失败。后两种情况可能已经产生业务副作用。以下模块把输入转给 echo，并将输出写到偏移 0。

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

将 `remote.Handler(declaration, serviceToken, invoke)` 挂到独立 HTTPS 服务上。服务端负责并发控制和生命周期。客户端默认使用系统根证书，可为私有 CA 提供 `RootCAs`。GET 和 POST 都使用 Bearer 认证，禁止重定向。Guard 应检查 `Mode`、`Destination`、`DataClass` 和调用主体。数据类别来自注册声明，宿主不会自动检查内容或脱敏。

同一 URL 的 GET 返回描述，POST 发送调用并获得结果。三行依次表示握手响应、调用请求、调用响应。

```jsonl
{"wire":1,"plugin":"echo","release":"1","provides":["echo.v1"]}
{"id":"r1","capability":"echo.v1","timeout_ms":2000,"input":42}
{"id":"r1","code":"OK","output":42}
```

请求 ID 必须匹配。服务不接收实例设置。连接中断后结果可能为 `unknown`，宿主不会自动重放。关闭绑定只释放本地连接。参见[跨运行时测试](../runtime/wasm/runtime_test.go)和[切换测试](../tests/conformance/injection_test.go)。

## 4. 按需加载与独立分发

### 4.1 只引入文件同步

[文件同步示例](../examples/filesync)有独立的 go.mod。直接使用 `filesync.Copy` 只依赖 Go 标准库。需要 Wukor 托管时，按[完整示例](../examples/filesync/plugin/plugin_test.go)注册 `plugin.New("/app", src, dst)` 和宿主的权限检查函数。每次调用只单向复制一个文件，不包含目录监听或冲突处理。示例用 replace 指向本地 Core，独立发布前应改为依赖已发布的 Core 版本并移除 replace。新增 Native 代码需要重新编译宿主。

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

Preview 仍会校验版本、配置、作用域和依赖。只有从绑定可达的实例才会分配调用入口。默认情况下，Apply 先启动依赖，再启动消费者，启动失败会回滚。配置 `lazy` 后，只被这条延迟路径使用的依赖也会等到各自首次被调用时启动。若其他预启动路径需要共享依赖，该依赖仍会预启动，除非自身明确配置了 `lazy`。

首次启动成功前，`Instances()` 返回 `Deferred=true, Ready=false`。输入无效或被拒绝的调用不会触发启动。启动受调用超时和启动超时共同约束，同一实例的并发请求返回 `BUSY`。若调用本身未超时或取消，启动失败返回 `UNAVAILABLE` 和 `not_sent`。已发布的修订保持生效，下一次调用可重试启动，框架不会自动重放请求。需要在切换前验证握手的插件应保留默认预启动方式。

### 4.2 从独立地址按需获取插件

宿主可选用 `github.com/ablozhou/wukor/artifact`，从指定的 HTTPS 地址获取发布物。以 WASM 为例，使用 `-tags wazero` 构建，并在调用 `wukor.New` 前设置对应注册项的运行时。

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

由宿主为指定版本固定 URL 和十六进制 SHA-256 摘要，实例 JSON 无权覆盖。下载器拒绝重定向，默认限制为 32 MiB。校验成功后，同一个加载器在内存中复用适配器，各作用域分别创建实例。重启后需重新获取。当前不做磁盘安装、市场搜索或自动升级。Process 仍由宿主指定本地程序，Remote 直接访问已部署的服务。
