# NATS for Wukor

[中文指南与完整接入示例](README_CN.md)

This optional Go 1.26 module provides a native registration and a Wukor v1 worker. Neither adds dependencies to Core. Build and test from the Wukor root.

```sh
go -C plugins/nats build -o ../../bin/ ./cmd/...
go -C plugins/nats test ./...
go -C plugins/nats vet ./...
python -m unittest discover -s plugins/nats/examples/loomex
```

Register `natsplugin.New(scope, cfg)` with a guard and explicit bindings, or run `wukor-nats config.json` as a process. See [host.json](examples/loomex/host.json), [system.toml](examples/loomex/system.toml) and [nats.json](examples/loomex/nats.json). Keep instance settings empty. The host fixes the URL, optional `credentials` file path and allowed operations per literal subject. Use separate broker permissions, credentials and TLS outside the loopback demo.

| Capability | Input | Output |
| --- | --- | --- |
| `nats.publish.v1` | `{"subject":"loomex.live","data":42}` | `{"published":true}` or a JetStream acknowledgement with `stream`, `sequence` and `duplicate` |
| `nats.request.v1` | `{"subject":"loomex.echo","data":42}` | `{"data":42}` from an external responder |
| `nats.receive.v1` | `{"subject":"loomex.live","wait_ms":500}` | `null` on an empty poll, otherwise `data` plus `sequence` and `receipt` for durable deliveries |
| `nats.ack.v1` | `{"subject":"astarex.kb.study.source.pending.v1","receipt":"…"}` | `{"acked":true}` |

Core receivers subscribe at startup with a 64-message queue. A flushed publish gives no delivery guarantee. For offline subscribers, provision a stream first, set `stream` and give each independent receiver a distinct `consumer`. A shared name distributes work. The plugin creates or reuses a matching durable with explicit acknowledgements and one outstanding delivery. Set `ack_wait_ms` to cover processing. Include an optional `message_id` on durable publishes for stream-level deduplication. Receipts are local to the receiving instance. Inspect malformed or oversized durable deliveries marked `invalid:true` before explicitly discarding them. Input and output are each limited to 256 KiB. Request and receive accept `wait_ms` from 1 to 5000, defaulting to 5000 and 1000 respectively. Failed calls can have side effects.

## Astarex to Loomex

Use a test Astarex local collection named `study` with an inbox and allowed topics. Install the Loomex Python dependencies and prepare its `examples/kb_intake` Ollama model. Put `bin`, `ax` and `loomex-wukor` on PATH in each terminal. The commands assume a sibling Loomex checkout and Python 3.11+. Run the server, relay and organizer in separate terminals.

```sh
nats-server -a 127.0.0.1 -js -sd ./bin/nats-data
```

```sh
go -C plugins/nats run ./examples/loomex/setup
ax kb inbox --watch study | ax-inbox-nats study plugins/nats/examples/loomex/publisher.json
```

```sh
echo 'Use a stable idempotency key.' | ax kb capture study
python plugins/nats/examples/loomex/demo.py --intake ../loomex/examples/kb_intake
```

The relay converts pending inbox snapshots into one event per new capture, including existing pending IDs at startup. The subject is `astarex.kb.study.source.pending.v1`. Each event contains `type` (`astarex.kb.source.pending.v1`), `collection`, `source_id` and `event_id` (`collection.source_id`). Source text stays in Astarex. This watches local captures only. The sample stream retains up to seven days or 64 MiB with a 24-hour duplicate window.

**The organizer publishes automatically** under an approved topic. Add `--review DIR` to save JSON drafts for manual review instead. `--once` polls once. Run a single publication policy per collection. The organizer acknowledges after publishing or saving the draft, and checks for a prior publication or draft on redelivery. Processing is at least once. On failure, restart the affected command after fixing the cause. Unacknowledged deliveries block that consumer until redelivery, configured here for five minutes. The publisher requires an available broker. The relay re-reads pending captures after restart.
