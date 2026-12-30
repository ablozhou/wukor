<p align="center">
  <img src="../../docs/imgs/logo.png" alt="Wukor logo" width="112" />
</p>

<h1 align="center">Local plugin protocol v1</h1>

<p align="center">
  <a href="spec_CN.md"><img src="https://img.shields.io/badge/Language-%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-blue.svg" alt="简体中文"></a>
</p>

## 1. Envelope

Each managed process has a private pair of pipes. UTF-8 JSON objects end with LF. Flush each frame. The maximum frame including the newline is 1 MiB. Business payloads are limited to 256 KiB. Only one request may be active. Standard error is not a protocol channel.

## 2. Startup

The host sends hello. The worker echoes the wire version, random session and generation in ready, together with the exact approved plugin ID, release and capability set. Only after validation does the host send configure. The worker replies configured. An invalid or incomplete handshake fails activation.

Every capability in `ready.provides` and `call.capability` must end in `.v` followed by a positive decimal major version without leading zeros. For example, `text.redact.v1` and `text.redact.v2` are distinct capabilities. The host matches the full identifier exactly. There is no implicit version. The plugin release and wire version are independent of the capability version.

## 3. Calls

In the following transcript the host sends odd-numbered lines. The session is abbreviated.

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

The worker returns one matching result with OK and a JSON output, or an error such as EXECUTION. The host determines whether the operation was never dispatched, completed or has an unknown outcome.

## 4. Cancellation and shutdown

On timeout the caller can return before cleanup completes. For a dispatched request the process runtime attempts to send `{"type":"cancel","id":"r1"}`, waits up to 500 ms for a final frame, and retires the process to avoid reusing uncertain state. An idle worker receives stop and must exit after stopped. The supervisor waits for the managed process and forcibly terminates it if shutdown times out. Descendant processes are outside this version's ownership model.
