import io
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "src"))
from wukor import serve
from wukor.protocol import MAX_FRAME, receive, send


class ProtocolTest(unittest.TestCase):
    def test_invalid_capabilities_before_handshake(self):
        for name in ("echo@1", "echo", ".v1", "echoXv1", "echo.v0", "echo.v01", "echo.v1.0", "echo.v1\n"):
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, "invalid capability"):
                serve("demo", "1.0.0", {name: lambda *_: None})

    def test_invalid_frames(self):
        for frame in [b'{"type":"a","type":"b"}\n', b'{"type":NaN}\n',
                      b'{"type":"x"}', b'\xff\n', b' ' * MAX_FRAME + b'\n']:
            with self.assertRaises(ValueError):
                receive(io.BytesIO(frame))

    def test_round_trip(self):
        value = {"type": "call", "text": "\u4e2d\u6587\n"}
        stream = io.BytesIO()
        send(stream, value)
        stream.seek(0)
        self.assertEqual(receive(stream), value)
