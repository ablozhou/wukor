<p align="center">
  <img src="imgs/logo.png" alt="Wukor 图标" width="112" />
</p>

<h1 align="center">Wukor 开发指南</h1>

<p align="center">
  <a href="development.md"><img src="https://img.shields.io/badge/Language-English-blue.svg" alt="English"></a>
</p>

设计草案 v0.1 · 2026-12-23 · 配套 [架构设计](ARCHITECTURE_CN.md) 与 [产品需求](PRD_CN.md)

## 1. 第一条可运行路径

先实现一个 Go 宿主。工作区 A 和 B 起初共享进程内的 `text.redact.v1`。为 B 启用 Python 子进程，预览变更，检查权限和兼容性，最后发布新绑定。业务调用代码保持不变。若 Python 握手失败，两个工作区继续使用原实现。

用合成文本验证。每一段连续 ASCII 数字替换为一个 `[MASK]`，其他字符保持不变。示例只检验接口一致性。完整实现需要下文的生命周期、权限和故障测试。

## 2. 项目目录与文件规划

### 2.1 仓库目录树

当前仓库已包含宿主核心、Native、Process、Remote 和可选的 WASM 运行时、v1 协议、Python 及 TypeScript SDK、示例和测试。以下目录树是目标布局，不代表当前源码树。Go 宿主和 Go 插件共用根目录的 Go 模块，Python SDK 独立打包。参见[接入指南](runtimes_cn.md)。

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
    ├── wukor-prd.md
    ├── wukor-architecture.md
    ├── wukor-development.md
    └── imgs/
        ├── wukor-plugin-topology.svg
        ├── logo.png
        └── logo-text.png
```

### 2.2 文件职责与接口归属

第 3 节将公共接口集中展示，实施时按下表拆分。每个类型只定义一次。

| 目录 | 文件与职责 |
| --- | --- |
| 根包 `wukor` | `wukor.go` 装配核心模块，`options.go` 接收运行时和策略选项，`scope.go` 暴露作用域操作，`caller.go` 返回绑定主体和作用域的调用入口 |
| `contract/` | `capability.go` 定义 Capability，`manifest.go` 描述发布物及依赖，`config.go` 描述实例配置和绑定，`manager.go` 定义 Plan 与 Manager |
| `contract/` | `runtime.go` 定义 Spec、Runtime、Instance，`call.go` 定义 Caller、Request、Result，`guard.go` 定义 CallMeta、Guard，`errors.go` 定义 Outcome、执行状态和错误码 |
| `internal/catalog/` | `registry.go` 保存批准的发布物、工厂及入口引用，向预检提供只读视图 |
| `internal/plan/` | `validate.go` 校验配置，`resolve.go` 匹配提供方，`graph.go` 计算启动顺序和环路，`diff.go` 比较修订、权限和数据去向 |
| `internal/manager/` | `manager.go` 协调提交与关闭，`scope.go` 跟踪资源归属，`instance.go` 管理状态与在途计数，`snapshot.go` 发布绑定快照，`rollback.go` 撤销未提交资源 |
| `internal/dispatch/` | `dispatcher.go` 租用目标实例并派发，`authorize.go` 检查有效权限，`hooks.go` 顺序执行必需检查 |
| `internal/observe/` | `events.go` 管理有界事件队列和订阅，`diagnostics.go` 输出脱敏诊断、指标和调用结果 |
| `runtime/native/` | `runtime.go` 从工厂创建实例，`instance.go` 处理进程内调用、取消及资源释放 |
| `runtime/process/` | `runtime.go` 创建受管进程，`handshake.go` 核验身份和版本，`transport.go` 管理管道与请求关联，`supervisor.go` 统一处理退出、超时和回收 |
| `protocol/v1/` | `spec.md` 记录第 5 节的消息约定，`frame.go` 声明帧类型，`codec.go` 校验编码和长度。Go、Python 和 TypeScript 实现遵循相同的线协议 |
| `sdk/python/` | `pyproject.toml` 定义构建与分发，`__init__.py` 导出公共接口，`plugin.py` 注册处理函数，`protocol.py` 编解码，`runner.py` 管理握手、请求和取消 |
| `sdk/typescript/` | `package.json` 定义 Node.js 包，`src/index.ts` 导出 worker API，`src/protocol.ts` 限制并校验消息帧，`src/runner.ts` 管理握手、调用和取消 |
| `examples/redact/` | `api/` 放业务输入输出约定。两个宿主复用同一组插件。`catalog.json` 对应第 4.1 节，`shared.json` 与 `split.json` 分别展示切换前后配置 |
| `tests/conformance/` | `contract_test.go` 运行跨语言用例，`switch_test.go` 验证作用域切换，`failure_test.go` 使用故障子进程，`benchmark_test.go` 记录性能基线 |
| `runtime/wasm/`、`runtime/remote/` | 扩展阶段分别实现模块执行和远程端点绑定。通过同一 Runtime 接口注册 |

### 2.3 包依赖与测试边界

- `contract` 仅依赖 Go 标准库。根包负责装配，具体运行时由宿主选择并注入。适配器不能反向导入根包或任何 `internal/` 包。
- `internal/plan` 只处理输入快照。Manager 管理实例租用，Dispatcher 通过受限接口获取租用权。由根包连接二者，避免相互导入。
- Go 运行时共用 `contract`。Process 额外使用 `protocol/v1`。Python 和 TypeScript SDK 按同一协议独立实现，协议样本以仓库内的 `protocol/v1/testdata/` 为准。
- 各 Go 包的单元测试放在同目录的 `*_test.go`。跨包测试通过公开接口运行。测试专用进程在 `testdata/worker/` 下按需编译，输出到测试临时目录。
- 示例里的业务类型、插件和配置不进入框架核心。两个 `main.go` 分别是可独立构建的示例入口，嵌入式宿主无需启动额外的 Wukor 服务。

### 2.4 分阶段创建文件

| 对应第 6 节 | 先创建的文件和目录 | 该阶段的验证入口 |
| --- | --- | --- |
| 1. 契约与预检 | `go.mod`、`README.md`、`.gitignore`、`contract/`、`internal/catalog/`、`internal/plan/` | `go test ./contract/... ./internal/catalog/... ./internal/plan/...` |
| 2. 原生运行 | 根包、`internal/manager/`、`runtime/native/`、两个示例宿主与原生插件 | `go test ./...`，验证启动、回滚与共享引用 |
| 3. 受控调用 | `internal/dispatch/`、`internal/observe/`、`wukor_test.go` | `go test ./internal/dispatch/... ./internal/observe/...` |
| 4. 进程运行 | `protocol/v1/`、`runtime/process/`、故障测试进程及 `failure_test.go` | `go test ./protocol/v1/... ./runtime/process/... ./tests/conformance/...` |
| 5. SDK 与发布验证 | `sdk/python/`、`sdk/typescript/`、插件示例、工作区配置、其余一致性测试、`.github/workflows/ci.yml` | 第 6.2 节的完整检查 |
| 6. 可选扩展 | `runtime/wasm/`、`runtime/remote/` 及对应的适配器测试 | 分别复用第 6.1 节的能力一致性用例 |

## 3. Go 接口草案

下列代码可独立作为 `contract` 包编译。接口限定调用边界，省略配置加载器、策略实现和具体运行时。业务端只接收 `Caller`，应用管理端持有 `Manager`。二者分开交付。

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
    Capability                  Capability
    Generation                  uint64
    Deadline                    time.Time
}

type Guard interface {
    Check(ctx context.Context, meta CallMeta) error
}
```

1. `Preview` 将候选计划的不可变副本留在管理端。调用方只能按授权范围提交计划 ID，不能修改预览结果后直接生效。提交时复核版本、权限和计划归属。
2. `Start` 的 context 只限制启动阶段。实例由独立生命周期管理。成功返回的实例必须就绪，失败时适配器负责清理尚未移交的资源。依赖句柄仅开放该插件已声明且获准使用的能力。
3. `Caller` 绑定主体与作用域。Dispatcher 生成请求 ID，按权限提供受限调用入口。插件无法自行填写可信的主体或作用域。`CallMeta.Target` 由宿主解析为批准过的实例，远程扩展需增加端点和数据类别。
4. `Result.Code` 成功时为 `OK`，失败时使用架构文档第 5 节的稳定分类。即使调用方超时返回，监督者也要继续回收在途资源。
5. `Stop` 必须可重复调用。长期实例退出时，适配器还需向 Manager 报告带代次的退出事件。旧代次事件不得移除新绑定。

## 4. 配置与预览

### 4.1 宿主登记

宿主在构造运行时时登记两个已批准的入口。`builtin.mask` 对应 Go 工厂，`python.mask` 对应受控解释器路径和脚本参数。以下 JSON 是登记数据的示意。执行路径和凭据只保存在宿主侧。

```json
{
  "catalog": [
    {
      "id": "example.mask-go", "release": "1.0.0", "mode": "native",
      "entry": "builtin.mask", "provides": ["text.redact.v1"],
      "requires": [], "optional": [], "permissions": []
    },
    {
      "id": "example.mask-py", "release": "1.0.0", "mode": "process",
      "entry": "python.mask", "provides": ["text.redact.v1"],
      "requires": [], "optional": [], "permissions": []
    }
  ]
}
```

### 4.2 切换后的期望配置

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

路径加 `#` 加实例名是配置引用，实例名禁止使用 `#` 和 `/`。运行时另持有不可复用的代次号。配置中的 `revision` 是预期基础修订。管理员需在宿主侧单独批准两个作用域中的 exporter 调用脱敏能力及 B 启动指定程序的权限。

### 4.3 预期结果

| 检查点 | 预期 |
| --- | --- |
| 基础修订 7 | A、B 都绑定共享实例，尚无 Python 进程 |
| Preview | 只新增 B 的 python 实例，B 的绑定从 shared 切换到 python，列出新增的进程启动要求，数据仍在本机 |
| Apply 成功 | 修订变为 8，A 的实例和代次不变，B 的下一次调用命中新进程 |
| Apply 握手失败 | 修订仍为 7，新增子进程被回收，两边仍使用 shared |
| 关闭 B | 释放 B 的绑定及其私有进程，A 可以继续使用 shared |
| 重发旧计划 | 返回修订冲突，要求重新预览，不能再次启动进程 |

## 5. 本地进程协议 v1

### 5.1 传输规则

宿主为每个实例创建独立管道，标准输入和标准输出每行一个 UTF-8 JSON 对象，以 LF 结束，写完立即刷新。读取时兼容 CRLF。当前实现未接入标准错误管道，子进程的标准错误会被丢弃；如需诊断，应另行实现有界且经过脱敏的收集。首版只支持单次请求和单次响应。子进程反向调用宿主服务、流式数据与批量并行处理暂不纳入 v1。进程插件若声明必须回调的宿主依赖，预检返回不支持的模式。

| 约束 | 建议初值 | 处理行为 |
| --- | --- | --- |
| 单帧上限 | 1 MiB，含结束符 | 有界读取，超长或非法输出立即终止该代实例，禁止无限缓存 |
| 跨运行时业务输入与输出 | 各 256 KiB，按 UTF-8 JSON 编码计算 | Native 和 Process 共用校验器，发送前再检查完整帧长度 |
| 启动时限 | 5 秒 | 包含进程启动、握手和配置确认，超时清理 |
| 调用时限 | 默认 10 秒 | 取调用方和宿主时限中较早者，排队及 Hook 耗时计入 |
| 取消与退出宽限 | 各 2 秒 | 取消后仍未返回则结束该代进程，正常停用超时也强制回收 |
| 单实例并发 | 1 | 执行中收到第二次调用时由 Core 返回 BUSY，不将第二帧交给插件 |

这些值是待压测的初始配置。宿主可收紧限制。拒绝重复键、未知消息类型、缺少必填字段、错误数据类型和非法编码。未知可选字段只能在协议定义允许的扩展对象内出现。

### 5.2 消息顺序

下列样例按行交替展示宿主和插件发送的正常帧。为便于阅读，启动关联值使用短字符串，运行时应为每次启动生成新的随机值。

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

- `ready` 仅声明对端身份和能力。宿主核验进程句柄、会话、代次、版本和能力集合后才下发获准的配置。收到 `configured` 后实例才能转入 Ready。
- `timeout_ms` 是派发时的剩余预算。宿主继续执行本地时限，剩余不足 1 毫秒时直接返回 `DEADLINE/not_sent`。插件不能自行延长调用时间。
- 对已经发出的请求，宿主用 `{"type":"cancel","id":"r1"}` 通知取消。插件收到后通知处理器，停止后返回一次终态。宿主已向调用方报告超时的，迟到响应只用于释放槽位。
- 业务拒绝示例为 `{"type":"result","id":"r1","code":"EXECUTION","reason":"RULE_MISSING"}`。只接收已知错误字段。结果确定性由宿主结合派发阶段判断，插件不能用错误码宣称请求从未发送。
- 错误请求 ID、重复终态、握手阶段收到业务帧等视为协议错误。断开该连接并清理对应代次。正常 stop 流程须等待进程实际退出。

### 5.3 可运行的 Python 协议样例

将以下片段保存成临时的 `mask.py`，由父进程逐行发送 5.2 节的第 1、3、5、7 行即可验证正常握手、脱敏和退出。样例使用标准库，只处理顺序成功路径。正式 SDK 还需要独立读写循环、取消、配置验证以及上述限制。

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

## 6. 开发顺序与交付条件

| 阶段 | 实现任务 | 可演示结果 | 需求 |
| --- | --- | --- | --- |
| 1. 契约与预检 | 固定版本语义、清单、配置、候选排序、依赖图与诊断结构 | 不启动任何实例即可打印绑定和配置差异，缺依赖、冲突和环路定位准确 | A01、A02、A07 |
| 2. 原生运行 | Go 工厂、实例状态、作用域、共享引用、原子切换和故障回滚 | 两个宿主使用同一插件包，关闭 B 不影响 A，失败保留旧快照 | A03、A04、A08 |
| 3. 受控调用 | 调用者句柄、权限、Hook、事件、超时与请求追踪 | 拒绝测试中目标调用计数和收到的正文长度均为零，日志无原文 | A05、A06、A07、B03 |
| 4. 进程运行 | 有界编解码、启动监督、握手、取消、退出与错误映射 | Go 测试子进程能模拟异常退出、挂起和非法帧，宿主仍可处理其他调用 | B01、B02、B03、B04 |
| 5. SDK 与发布验证 | Python SDK、共享测试数据、两个完整示例宿主、跨平台 CI | B 从 Go 切到 Python，无需重新编译宿主，所有必测用例有记录 | A08、B01、B05 |
| 6. 扩展验证 | 分别验证 WASM 导入权限、资源限制和远程服务身份、数据外发授权 | 同一契约的测试用例跨适配器通过，停止本地绑定不关闭共享远程服务 | 扩展目标 |

### 6.1 需求与测试对照

| 编号 | 必测场景 | 验收断言 |
| --- | --- | --- |
| A01 | 未知配置、缺失字段、重复实例、越界设置 | 返回准确路径，启动次数为 0 |
| A02 | 乱序登记 100 次，多候选、可选缺失和依赖环 | 绑定或错误稳定，环路首尾相同，缺失可选项仍能启动 |
| A03 | 三个依赖实例中第三个启动失败，随后重复关闭 | 先清失败者，前两个逆序各清理一次，旧快照不变 |
| A04 | 开关私有作用域 100 次，同时调用共享服务 | 私有资源、订阅和受管进程数回到基线，共享服务无中断 |
| A05 | 检查缺失、拒绝、超时、策略过期 | 不向目标交付业务数据，权限不得通过子作用域扩大 |
| A06 | 两个检查中第一个拒绝，事件订阅者异常 | 第二项未执行，订阅异常不改变业务结果 |
| A07 | 将合成密钥和原文写入测试请求与异常 | 可凭请求 ID 找到实例和代次，默认日志与指标中无敏感值 |
| A08 | 两个示例宿主断网运行 | 同一插件包原样复用，无需管理服务 |
| B01 | 只切换工作区 B，候选运行方式不支持 | 成功时 A 保持原绑定，失败时无静默切换 |
| B02 | 错误会话、代次、协议、发布版本或能力 | 无配置和正文泄露，子进程已退出，旧绑定保留 |
| B03 | 空字符串、中文、超限、取消、迟到响应 | Go、Python 和 TypeScript 结果及错误分类一致，每次调用只完成一次 |
| B04 | 未响应、崩溃、半帧、错误 ID、停止超时 | 时限内返回，已派发无终态时报告 unknown，业务执行无自动重放 |
| B05 | 三平台运行同一输入集并比较结果 | 记录 OS、Go、Python、协议版本、插件发布版本和差异 |

### 6.2 本地与持续集成检查

有源码和测试后，从模块根执行以下命令。Windows、macOS、Linux 各运行一次正常测试。竞态检测在具备对应编译工具链的运行器上执行。Python SDK 使用 src 布局，运行测试前在项目虚拟环境中执行 `python -m pip install -e ./sdk/python`。TypeScript SDK 要求 Node.js 22.6 或更新版本。

```sh
go test ./...
go vet ./...
go test -race ./...
go test -bench=. -benchmem ./...
python -m unittest discover -s sdk/python/tests
npm --prefix sdk/typescript install
npm --prefix sdk/typescript run build
npm --prefix sdk/typescript test
npm --prefix sdk/typescript run typecheck
```

性能报告分开记录冷启动、预热后的直接 Go 调用、Native 和 Process。使用同一份 1 KiB 与 64 KiB 载荷，记录并发度、样本数、p50、p95、吞吐、内存与退出耗时。分位数需要额外的计时采样，不能从单个平均耗时推断。发布前归档测试报告，并列出尚未运行的平台及原因。
