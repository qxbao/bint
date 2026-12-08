"""Extract the answer text from a saved `nlm notebook query` output.

Usage: python -I nlm_answer.py <saved output> <answer.md>

Works with `--json` output and with the default output (a JSON object that may be
preceded by other text). Strips Notebook citation markers like [3] or [1, 4-6].
Prints the conversation id (or "no-conv-id") and the answer length.
"""

import json
import re
import sys


def main() -> int:
    src, dst = sys.argv[1], sys.argv[2]
    s = open(src, encoding="utf-8").read()
    key = '"answer": '
    i = s.find(key)
    if i < 0:
        sys.stderr.write("no \"answer\" field in %s; first 400 chars:\n%s\n" % (src, s[:400]))
        return 1
    answer, _ = json.JSONDecoder().raw_decode(s[i + len(key):])
    answer = re.sub(r"\s*\[\d+(?:\s*[,\-–]\s*\d+)*\]", "", answer)
    with open(dst, "w", encoding="utf-8") as f:
        f.write(answer)
    m = re.search(r'"conversation_id": "([^"]+)"', s)
    print(m.group(1) if m else "no-conv-id", len(answer))
    return 0


if __name__ == "__main__":
    sys.exit(main())
