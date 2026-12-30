# Wukor NATS 插件

[English](README.md)

Astarex 保存原文。`ax-inbox-nats` 从本地知识库收件箱读取待整理清单，将每个新 ID 发布到 JetStream。Loomex 在线时收到消息即可分类入库，离线时由 JetStream 在保留期内保存消息。搜索、审计等订阅者可独立消费。

## 运行 Astarex → Loomex

以下命令从 Wukor 根目录执行，假设 `../astarex` 和 `../loomex` 是同级源码目录。插件独立使用 Go 1.26，示例中的 Astarex 需要 Go 1.26.5+。请用装有 Loomex 依赖的 Python 3.11+，准备好本地 Ollama 和 Loomex `examples/kb_intake` 使用的模型，默认 `qwen3.5:4b`。示例复用该项目现有的英文学习笔记模板，单份原文上限为 12000 个 UTF-8 字节。

1. 在 PowerShell 7 构建。每个终端都要将 `bin` 放到 PATH 前面。其他系统去掉 `.exe`，按平台设置 PATH。

```powershell
go -C plugins/nats build -o ../../bin/ ./cmd/...
go -C plugins/nats build -o ../../bin/nats-server.exe github.com/nats-io/nats-server/v2
go -C ../astarex build -o "$PWD/bin/ax.exe" ./cmd/ax
go -C ../loomex/bridge/wukor build -o "$PWD/bin/loomex-wukor.exe" .
$env:PATH = "$(Resolve-Path bin);$env:PATH"
nats-server -a 127.0.0.1 -js -sd ./bin/nats-data
```

2. 在新终端创建示例流，配置 Astarex 本地集合后启动转发。首次启动会转发**所有尚未发布的原文 ID**。请先使用测试集合。以下示例为 `ASTAREX_HOME/kb.yaml` 的内容，需提前创建 study 目录，收件箱、知识目录和 Astarex 配置目录互不重叠。

```yaml
collections:
  study:
    directory: 'C:/Notes/study'
    inbox: 'C:/Notes/originals'
    topics: [engineering, design]
```

```powershell
$env:PATH = "$(Resolve-Path bin);$env:PATH"
go -C plugins/nats run ./examples/loomex/setup
ax kb inbox --watch study | ax-inbox-nats study plugins/nats/examples/loomex/publisher.json
```

3. 在第三个终端添加资料并启动整理程序。两者可以任意先后启动。默认自动发布，模型只能从集合允许的主题中选择。`ax kb publish` 保留原文，笔记位于 `<主题>/note-<来源ID>.md`。

```powershell
$env:PATH = "$(Resolve-Path bin);$env:PATH"
'Reuse the same idempotency key for retries.' | ax kb capture study
python plugins/nats/examples/loomex/demo.py --intake ../loomex/examples/kb_intake
```

**可选审核**　在启动整理程序时追加 `--review ./bin/review`，将建议主题和 Markdown 写入 JSON 草稿，保存成功即确认事件，原文仍在待发布清单中。审核通过后可用 `ax kb publish study <来源ID> <主题>` 从标准输入写入批准的正文。`--once` 只拉取一次。为同一个集合选择一种发布策略，避免与直接监听该集合的自动发布程序同时运行。示例不设置开机自启。

### 事件和消费进度

[转发配置](examples/loomex/publisher.json)只授予发布权限。[Loomex 配置](examples/loomex/nats.json)在 `astarex.kb.study.source.pending.v1` 上使用持久消费者 `loomex-organize`。消息只含引用，示例 ID 已缩写。

```json
{"type":"astarex.kb.source.pending.v1","collection":"study","source_id":"abc…","event_id":"study.abc…"}
```

- 这一事件来自 `ax kb capture` 的收件箱，表示仍待整理。它不覆盖 `ax kb add` 的托管集合写入。集合名限 1–64 个 ASCII 字母、数字、下划线或连字符。实际来源 ID 为 64 位小写十六进制。更换集合时同时调整转发参数、流、两份配置和 `--collection`。
- 同一订阅者重启后沿用消费者名。其他订阅者为相同主题配置不同的 `consumer`，各自确认。共享名称会分摊任务。普通 NATS 客户端也可直接订阅该主题获取在线通知。
- 示例流使用文件存储，保留 7 天或 64 MiB，先到者为准，消息 ID 去重窗口为 24 小时。转发器在当前清单内去重，重启会重读待整理集合。投递至少一次，处理程序以事件 ID、已发布标记或草稿文件去重。
- 发布需要能连接 NATS。转发或整理失败时程序报错退出，恢复服务后重启对应命令。未确认事件会在确认超时后重投，示例为 5 分钟。每个持久消费者只允许一条未确认消息，持续失败会阻塞该消费者，需修复或单独处理。已确认的事件不会随模式切换重新投递。
- 仅本机演示使用无认证连接。部署时由宿主提供受保护的配置文件、TLS 地址及 `credentials` 凭据文件路径，用 NATS 权限隔离发布者、订阅者与集合。能够接收 ID 的进程仍需自行获得读取原文的权限。

## 通用接口

Go 应用可使用 `natsplugin.New(scope, cfg)` 得到 `wukor.Registration`，配合宿主 Guard 和显式绑定。进程插件命令为 `wukor-nats config.json`，参见 [host.json](examples/loomex/host.json) 与 [system.toml](examples/loomex/system.toml)。宿主固定连接、具体主题和各项操作授权。实例设置留空，调用不能指定任意地址、通配符或确认主题。

| 能力 | JSON 输入示例 | 成功结果 |
| --- | --- | --- |
| `nats.publish.v1` | `{"subject":"loomex.live","data":{"x":1}}` | Core 返回 `{"published":true}`，JetStream 返回 `stream`、`sequence` 和 `duplicate` |
| `nats.request.v1` | `{"subject":"loomex.echo","data":42}` | `{"data":42}`，需外部应答服务 |
| `nats.receive.v1` | `{"subject":"loomex.live","wait_ms":500}` | 空轮询返回 `null`，消息返回 `data`，持久消息另含 `sequence` 和 `receipt` |
| `nats.ack.v1` | `{"subject":"astarex.kb.study.source.pending.v1","receipt":"…"}` | `{"acked":true}` |

不填 `stream` 时使用 Core NATS，实例启动后订阅，最多排队 64 条。发布成功只表示已刷新连接，离线或队列满可能丢消息。指定 `stream` 时需先建流，接收方还需配置 `consumer`，可设 `ack_wait_ms`。JetStream 发布可带 `message_id` 用于流内去重。确认凭据只在接收实例内有效。外部非法或超限消息会标为 `invalid:true`，人工确认丢弃前应先检查。输入输出各限 256 KiB。`wait_ms` 范围为 1–5000，接收默认 1000，请求默认 5000。失败时操作可能已产生副作用，避免无条件重试。

```sh
go -C plugins/nats test ./...
go -C plugins/nats vet ./...
python -m unittest discover -s plugins/nats/examples/loomex
```
