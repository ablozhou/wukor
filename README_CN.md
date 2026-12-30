<p align="center">
  <img src="docs/imgs/logo.png" alt="Wukor 图标" width="128" />
</p>

<h1 align="center">Wukor</h1>

<p align="center">
  <strong>通用、语言无关的插件框架，支持可组合组件、依赖注入、统一生命周期管理，以及 Native、WASM、进程和远程执行。</strong>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="许可证"></a>
  <a href="README.md"><img src="https://img.shields.io/badge/Language-English-blue.svg" alt="English README"></a>
  <a href="docs/PRD_CN.md"><img src="https://img.shields.io/badge/PRD-产品需求-brightgreen.svg" alt="产品需求"></a>
  <a href="docs/ARCHITECTURE_CN.md"><img src="https://img.shields.io/badge/Architecture-架构-orange.svg" alt="架构设计"></a>
  <a href="docs/development_cn.md"><img src="https://img.shields.io/badge/Developer-开发指南-teal.svg" alt="开发指南"></a>
</p>

Wukor 是可嵌入 Go 应用的插件宿主。调用方按版本化能力（如 `text.redact.v1`）发起请求，工作区绑定选择 Go 实现、托管的本地进程、进程内 WASM 模块或 HTTPS 服务。应用只需引入用到的插件和运行时。

独立的 [NATS 插件](plugins/nats/README_CN.md)支持即时通信与 JetStream 离线补收。Astarex 收到新知识来源后，Loomex 可以自动分类入库，也可保存草稿待审。其他订阅者能独立消费同一事件。

[文件同步示例](examples/filesync)是独立的 Go 模块，只注册一个 Native 插件。在实例配置中设置 `"lazy": true`，首次通过权限检查的调用才会启动它。详见[按需加载与独立分发](docs/runtimes_cn.md#4-按需加载与独立分发)。

```sh
go -C examples/filesync test ./...
```

![Wukor Core 与四种运行时](docs/imgs/wukor-plugin-topology.svg)

## 1. 运行示例

需要 Go 1.22 或更新版本。进程示例和集成测试还要求 PATH 中有 Python 3.10 或更新版本。请从仓库根目录运行。不需要外部服务、Go 模块下载或安装 Python 包。

```sh
go run ./examples/redact/hosts/exporter
go run ./examples/redact/hosts/logger
```

exporter 会依次应用两份完整配置，并在切换前后执行相同调用。

| 修订 | 工作区 A | 工作区 B |
| --- | --- | --- |
| 1 | 共享 Go 实例 | 共享 Go 实例 |
| 2 | 同一 Go 实例 | 私有 Python 进程 |

两种实现都会把 `ref=1234` 转为 `ref=[MASK]`。关闭 B 会释放 Python 进程，同时保留共享实例。logger 在另一个宿主中使用同一个 Go 工厂。该遮盖规则仅用于测试，不是生产级脱敏策略。

只运行 Go 实现时，使用 `go run ./examples/redact/hosts/exporter -native-only`。

## 2. 嵌入宿主

[demo.go](examples/redact/demo.go) 中的可运行示例登记了获准的运行时、入口、启动作用域和必需 Guard。这些设置由宿主管理。只向应用业务代码提供绑定到已认证主体的作用域化 `contract.Caller`。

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

- 关闭应用时始终调用 `host.Close`。使用 `CloseScope` 移除指定作用域及其子作用域。
- 先应用 [shared.json](examples/redact/config/shared.json)，再应用 [split.json](examples/redact/config/split.json)。每份配置都携带预期的当前修订号，初始值为零。
- 成功的 Preview 会取代之前尚未提交的计划；Apply 只能消费一次。发布前失败会回滚新实例。发布后清理失败会返回已提交的修订号。
- 显式绑定按作用域、调用方和能力解析。只有提供方唯一时才能省略目标。共享提供方必须显式列出每个子作用域。
- Native 插件收到的 Caller 仅能调用其声明的依赖。插件必须配合 context 取消。不要在生命周期钩子中重入管理操作。
- Guard 在派发前按顺序执行。拒绝的请求不会到达处理器。`Events()` 是有界、尽力而为的单读者通道，不包含载荷，并在宿主生命周期内保持打开。`Instances()` 报告当前代次和运行方式。可用 `DroppedEvents()` 查询因事件缓冲区已满而丢弃的事件数。
- 同时检查 `Outcome` 和 `Code`。结果未知时，操作可能已产生副作用。Wukor 不会自动重放请求。

## 3. 编写进程插件

参见 [mask.py](examples/redact/plugins/python/mask.py)。示例将 PYTHONPATH 指向本地 SDK。独立使用时，可在隔离环境中安装 `sdk/python`。处理器会收到已解码的 JSON 输入、实例设置和取消事件。标准输出必须专用于 [v1 协议](protocol/v1/spec_CN.md)。

TypeScript SDK 位于 `sdk/typescript`。运行 `npm --prefix sdk/typescript install` 和 `npm --prefix sdk/typescript run build` 构建。其 `serve` 函数接收能力处理器；处理器会收到已解码的输入、实例设置和 `AbortSignal`。标准输出必须专用于协议帧，需要 Node.js 22.6 或更新版本。

## 4. 依赖注入与运行时选择

插件用 `Declaration.Requires` 和 `Optional` 声明必需和可选能力。可见范围内只有一个提供者时，宿主自动注入。有多个时，在消费方实例上写 `"dependencies":{"echo.v1":"/app#cloud"}` 指定目标。这个选择仅供插件内部使用，应用只能访问 `bindings` 中开放的入口。

Native 工厂通过受限的 Caller 调用依赖，可从 `Spec.Dependencies` 查看可用提供者。WASM 模块通过 `wukor.call` 调用依赖。Process 和 Remote v1 可提供能力，暂不支持回调宿主。

[接入指南](docs/runtimes_cn.md)包含注册方式、WASM ABI 和 HTTPS 协议。[集成测试](tests/conformance/injection_test.go)演示如何将依赖从 Go 切换到 HTTPS，以及握手失败时如何回滚。

## 5. 验证

```sh
go test ./...
go vet ./...
python -m unittest discover -s sdk/python/tests -v
npm --prefix sdk/typescript test
npm --prefix sdk/typescript run typecheck
```

运行 `go test -tags wazero ./...` 可包含进程内 WASM 引擎和 WASM 调用 HTTPS 的测试。首次构建需要下载 wazero。CI 配置覆盖 Windows、macOS 和 Linux。在支持 cgo 且装有 C 编译器的系统上，还应运行 `go test -race ./...`。

## 6. 当前版本范围

这是面向可信插件的开发版本。每个实例同一时刻只处理一个调用，使用有界的一元 JSON 消息、逐次调用 Guard 和显式配置变更。实例繁忙时返回 `BUSY`。进程因故障或调用取消而丢失后，可在当前修订上重新预览并应用目标配置来替换。

Native 插件与宿主共享权限。子进程不是操作系统沙箱。由宿主决定信任哪些程序和环境。本版本尚未实现宿主资源授权、进程到宿主回调、自动重启、分布式发现和流式处理。

[产品需求](docs/PRD_CN.md)、[架构设计](docs/ARCHITECTURE_CN.md)和[开发指南](docs/development_cn.md)描述了更广泛的目标。本版本将一些规划中的包合并实现。另见 [LICENSE](LICENSE) 和 [NOTICE](NOTICE)。
