import re

from wukor import serve


def mask(data, settings, cancelled):
    return {"text": re.sub(r"[0-9]+", "[MASK]", data["text"])}


if __name__ == "__main__":
    serve("example.mask-py", "1.0.0", {"text.redact.v1": mask})
