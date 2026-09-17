#!/usr/bin/env sh
# Configure the versioned Beads hooks for this checkout.
set -eu

if ! command -v bd >/dev/null 2>&1; then
  echo "bd is required; install Beads first." >&2
  exit 1
fi

if ! command -v python3 >/dev/null 2>&1; then
  echo "python3 is required to verify the local Beads state." >&2
  exit 1
fi

snapshot=$(mktemp)
trap 'rm -f "$snapshot"' EXIT HUP INT TERM
bd list --all --limit 0 --json > "$snapshot"
python3 - "$snapshot" .beads/issues.jsonl <<'PY'
import json
import sys

database = {
    item["id"]: (item.get("status"), item.get("updated_at"), item.get("external_ref"))
    for item in json.load(open(sys.argv[1]))
}
export = {
    item["id"]: (item.get("status"), item.get("updated_at"), item.get("external_ref"))
    for item in (json.loads(line) for line in open(sys.argv[2]) if line.strip())
}
if database != export:
    print(
        "Refusing to install hooks: local Dolt and .beads/issues.jsonl differ. "
        "Recover the local database from refs/dolt/data (a fresh clone is safest), "
        "then run this installer again.",
        file=sys.stderr,
    )
    sys.exit(1)
PY

# Regenerates the checked-in hook shims when the installed bd version changes,
# then tells this clone to use the shared directory.
bd hooks install --shared
git config core.hooksPath .beads-hooks
bd hooks list
