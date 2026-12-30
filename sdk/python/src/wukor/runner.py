"""One active call per plugin instance, with an independent control loop."""
import re
import sys
import threading

from .protocol import MAX_PAYLOAD, encode, receive, send

_CAPABILITY = re.compile(r"[a-zA-Z0-9_][a-zA-Z0-9_.-]*\.v[1-9][0-9]*")


def serve(plugin_id, release, handlers, configure=None):
    """Handlers receive (input, settings, cancellation_event)."""
    for name in handlers:
        if not isinstance(name, str) or not _CAPABILITY.fullmatch(name):
            raise ValueError(f"invalid capability {name!r}, expected name.v1")
    src, dst = sys.stdin.buffer, sys.stdout.buffer
    hello = receive(src)
    if hello["type"] != "hello" or hello.get("wire") != 1:
        raise ValueError("incompatible protocol")
    send(dst, dict(type="ready", wire=1, plugin=plugin_id, release=release,
                   session=hello["session"], generation=hello["generation"],
                   provides=sorted(handlers)))
    config = receive(src)
    if config["type"] != "configure" or not isinstance(config["settings"], dict):
        raise ValueError("expected settings")
    settings = config["settings"]
    if configure:
        settings = configure(settings)
    send(dst, {"type": "configured"})

    lock = threading.Lock()
    active = {}

    def run(msg, cancelled):
        reply = dict(type="result", id=msg["id"])
        timer = threading.Timer(msg["timeout_ms"] / 1000, cancelled.set)
        timer.daemon = True
        timer.start()
        try:
            handler = handlers[msg["capability"]]
            output = handler(msg["input"], settings, cancelled)
            if cancelled.is_set():
                reply.update(code="CANCELED")
            elif len(encode(output)) > MAX_PAYLOAD:
                reply.update(code="EXECUTION")
            else:
                reply.update(code="OK", output=output)
        except Exception:
            reply.update(code="EXECUTION")
        finally:
            timer.cancel()
        with lock:
            active.clear()
            send(dst, reply)

    while True:
        try:
            msg = receive(src)
        except EOFError:
            break
        with lock:
            kind = msg["type"]
            if kind == "stop":
                for event in active.values():
                    event.set()
                send(dst, {"type": "stopped"})
                break
            if kind == "cancel":
                if msg["id"] in active:
                    active[msg["id"]].set()
                continue
            if kind != "call" or active or msg["timeout_ms"] <= 0:
                raise ValueError("unexpected frame")
            event = threading.Event()
            active[msg["id"]] = event
            threading.Thread(target=run, args=(msg, event), daemon=True).start()
