#!/bin/sh
# Extract the answer text from a saved `nlm notebook query` output.
#
# Usage: sh nlm-answer.sh <saved output> <answer.md>
#
# Works with `--json` output and with the default output (a JSON object that may be
# preceded by other text). Strips Notebook citation markers like [3] or [1, 4-6].
# Prints the conversation id (or "no-conv-id") and the answer length.
# Shell wrapper on purpose: a .py file published with the skill would make
# test selection treat every repository as a Python project.
set -eu
if [ "$#" -ne 2 ]; then
	echo "usage: sh nlm-answer.sh <saved output> <answer.md>" >&2
	exit 2
fi
PY=
for c in python3 python py; do
	if command -v "$c" >/dev/null 2>&1 && "$c" -c 'import sys; sys.exit(sys.version_info[0] != 3)' 2>/dev/null; then
		PY=$c
		break
	fi
done
if [ -z "$PY" ]; then
	echo "nlm-answer.sh: Python 3 not found (python3/python/py)" >&2
	exit 1
fi
exec "$PY" -I - "$1" "$2" <<'EOF'
import json
import re
import sys

src, dst = sys.argv[1], sys.argv[2]
s = open(src, encoding="utf-8").read()
key = '"answer": '
i = s.find(key)
if i < 0:
    sys.stderr.write('no "answer" field in %s; first 400 chars:\n%s\n' % (src, s[:400]))
    sys.exit(1)
answer, _ = json.JSONDecoder().raw_decode(s[i + len(key):])
answer = re.sub(r"\s*\[\d+(?:\s*[,\-–]\s*\d+)*\]", "", answer)
with open(dst, "w", encoding="utf-8") as f:
    f.write(answer)
m = re.search(r'"conversation_id": "([^"]+)"', s)
print(m.group(1) if m else "no-conv-id", len(answer))
EOF
