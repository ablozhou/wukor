import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, Mock

from demo import organize


class TestOrganizer(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.source = "a" * 64
        self.event = dict(type="astarex.kb.source.pending.v1", event_id="study." + self.source,
                          collection="study", source_id=self.source)
        self.args = SimpleNamespace(ax="ax", collection="study", review=None, model="fixture")
        item = dict(id=self.source, topics=["engineering"], text="example")
        self.ax = Mock(side_effect=[item, dict(capture_id=self.source, source_id="note.md"),
                                    dict(item, published=True)])
        self.intake = SimpleNamespace(ax=self.ax, draft=AsyncMock(), render=Mock(return_value=("engineering", "note")))

    async def test_default_publishes_once(self):
        await organize(self.event, self.args, self.intake)
        self.ax.assert_called_with("ax", "publish", "study", self.source, "engineering", text="note")
        await organize(self.event, self.args, self.intake)
        self.intake.draft.assert_awaited_once()

    async def test_review_does_not_publish(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.args.review = Path(tmp)
            await organize(self.event, self.args, self.intake)
            await organize(self.event, self.args, self.intake)
            self.ax.assert_called_once_with("ax", "inbox", "study", self.source)
            draft, = self.args.review.glob("*.json")
            self.assertEqual(json.loads(draft.read_text())["markdown"], "note")

    async def test_wrong_collection(self):
        with self.assertRaises(ValueError):
            await organize(dict(self.event, collection="other"), self.args, self.intake)
        self.ax.assert_not_called()

    async def test_topic_outside_collection(self):
        self.intake.render.return_value = ("other", "note")
        with self.assertRaises(ValueError):
            await organize(self.event, self.args, self.intake)
        self.ax.assert_called_once()
