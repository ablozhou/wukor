<p align="center">
  <img src="../../docs/imgs/logo.png" alt="Wukor 图标" width="112" />
</p>

<h1 align="center">本地插件协议 v1</h1>

<p align="center">
  <a href="spec.md"><img src="https://img.shields.io/badge/Language-English-blue.svg" alt="English"></a>
</p>

## 1. 消息封装

每个受管进程使用独立的一对管道。消息为以 LF 结尾的 UTF-8 JSON 对象，每帧写入后必须刷新。包含换行符在内的帧最大为 1 MiB；业务载荷最大为 256 KiB。任一时刻最多有一个活动请求。标准错误不是协议通道。

## 2. 启动

宿主发送 `hello`。工作进程在 `ready` 中回显线协议版本、随机会话标识和代次，并提供准确的插件 ID、发布版本和能力集合。宿主验证后才发送 `configure`。工作进程回复 `configured`。握手无效或不完整时，激活失败。

`ready.provides` 和 `call.capability` 中的能力标识必须以 `.v` 和十进制主版本号结尾。主版本号为无前导零的正整数。宿主按完整标识精确匹配，`text.redact.v1` 和 `text.redact.v2` 是两个不同的能力。省略版本号会被拒绝。插件发布版本、线协议版本和能力主版本彼此独立。

## 3. 调用

以下示例中，奇数行由宿主发送。会话标识已缩写。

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

工作进程对每个请求返回一个匹配的 `OK` 结果和 JSON 输出，或返回诸如 `EXECUTION` 的错误。操作是从未派发、已完成还是结果未知，由宿主判断。

## 4. 取消与关闭

超时时，调用方可以先于资源清理返回。对于已派发的请求，进程运行时会尝试发送 `{"type":"cancel","id":"r1"}`，等待最终帧最多 500 毫秒，然后回收该进程，避免复用状态不确定的实例。空闲工作进程收到 `stop` 后应返回 `stopped` 并退出。监督者等待受管进程结束；关闭超时时会强制终止进程。本版本不负责管理其后代进程。
