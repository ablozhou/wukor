"""Bounded JSON lines for local Wukor plugins."""
import json

MAX_FRAME = 1 << 20
MAX_PAYLOAD = 256 << 10


def _unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate field")
        result[key] = value
    return result


def _reject(value):
    raise ValueError("invalid numeric literal")


def receive(stream):
    data = stream.readline(MAX_FRAME + 1)
    if not data:
        raise EOFError()
    if len(data) > MAX_FRAME or not data.endswith(b"\n"):
        raise ValueError("invalid frame")
    msg = json.loads(data.decode("utf-8"), object_pairs_hook=_unique,
                     parse_constant=_reject)
    if not isinstance(msg, dict) or not isinstance(msg.get("type"), str):
        raise ValueError("invalid frame")
    return msg


def encode(obj):
    return json.dumps(obj, ensure_ascii=False, allow_nan=False,
                      separators=(",", ":")).encode("utf-8")


def send(stream, msg):
    data = encode(msg) + b"\n"
    if len(data) > MAX_FRAME:
        raise ValueError("oversize frame")
    stream.write(data)
    stream.flush()
