"""Classify and publish Astarex captures with Loomex, optionally saving drafts for review."""
import argparse
import asyncio
import json
import os
from pathlib import Path
import re
import sys
import tempfile
import tomllib


async def organize(event, args, intake):
    source = event["source_id"]
    key = args.collection + "." + source
    if (event["type"] != "astarex.kb.source.pending.v1"
            or event["collection"] != args.collection
            or not re.fullmatch("[a-f0-9]{64}", source)
            or event["event_id"] != key):
        raise ValueError("Unexpected source event")
    # A redelivery after saving the draft but before ack must not invoke the model again.
    target = args.review / (key + ".json") if args.review else None
    if target and target.is_file():
        return
    item = await asyncio.to_thread(intake.ax, args.ax, "inbox", args.collection, source)
    if item["id"] != source:
        raise ValueError("Wrong capture")
    if item.get("published"):
        return
    card = await intake.draft(item["text"], item["topics"], args.model)
    topic, note = intake.render(card, item["topics"])
    if topic not in item["topics"] or not note.strip():
        raise ValueError("Invalid note or topic")
    if not target:
        result = await asyncio.to_thread(intake.ax, args.ax, "publish", args.collection, source, topic, text=note)
        if result["capture_id"] != source:
            raise ValueError("Wrong publication")
        print("Published", result["source_id"], flush=True)
        return
    args.review.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=args.review) as staging:
        draft = Path(staging) / "draft.json"
        with draft.open("w", encoding="utf-8") as tmp:
            json.dump({"event_id": key, "topic": topic, "markdown": note}, tmp, ensure_ascii=False)
            tmp.flush()
            os.fsync(tmp.fileno())
        os.replace(draft, target)
    print("Draft ready", target, flush=True)


async def subscribe(args, intake):
    from loomex.wukor import WukorBridge

    base = Path(__file__).resolve().parent
    config = tomllib.loads((base / "system.toml").read_text(encoding="utf-8"))["wukor"]
    bus = WukorBridge(config, base)
    subject = f"astarex.kb.{args.collection}.source.pending.v1"
    try:
        while True:
            msg = await bus.call(config["tools"]["nats://receive"], {"subject": subject, "wait_ms": 2000})
            if msg is None:
                if args.once:
                    return
                continue
            if msg.get("invalid"):
                raise ValueError("Invalid event, inspect the stream before acknowledging")
            await organize(msg["data"], args, intake)
            await bus.call(config["tools"]["nats://ack"], {"subject": subject, "receipt": msg["receipt"]})
            if args.once:
                return
    finally:
        await bus.on_shutdown()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--intake", type=Path, required=True, help="Trusted Loomex examples/kb_intake directory")
    parser.add_argument("--review", type=Path, metavar="DIR", help="Save drafts here instead of publishing")
    parser.add_argument("--collection", default="study")
    parser.add_argument("--ax", default="ax")
    parser.add_argument("--model", default="qwen3.5:4b")
    parser.add_argument("--once", action="store_true")
    args = parser.parse_args()
    sys.path.insert(0, str(args.intake.resolve(strict=True)))
    import intake

    asyncio.run(subscribe(args, intake))
