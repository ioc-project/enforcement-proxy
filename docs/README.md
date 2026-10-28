# Documentation

Start with [architecture](architecture.md) for current components and evidence, then
[charter](charter.md) for commitments and [specifications](specs/README.md) for behavior.

## Ownership and sources of truth

| Document | Category | Owns |
|---|---|---|
| [charter](charter.md) | Stable | Purpose, delivery commitments, KPI definitions |
| [architecture](architecture.md) | Source | Current design, component inventory, coverage, implementation evidence |
| [specs](specs/README.md) | Source | Behavior, shipped wire fields, implementation gaps and proposals |
| [ADRs](decisions/README.md) | Records + generated index | Decisions and their lifecycle; index is generated |
| [dependencies](dependencies.md) | Source | Cross-project relationships; task dependencies stay in Beads |
| [team assignments](team-assignments.md) | Stable | Roster and decision responsibility |
| [glossary](glossary.md) | Source | Project terminology |
| [demos](demos/README.md) | Source | Scenario, profiles and acceptance evidence |
| [roadmap](roadmap.md), [status](status.md), [actions](actions.md) | Generated | Dated Beads snapshots |
| [issues](issues.md), [discussions](discussions.md), [decision log](decision-log.md) | Generated | Risks, pending topics and ADR status |

Beads/Dolt owns work state. JSONL is its passive export. Specs own requirements; code and named
runs establish implementation/verification. A conflict between them is an explicit implementation
gap, not permission to silently weaken a requirement. Accepted ADRs may be unimplemented;
Proposed ADRs do not supersede accepted decisions. CF owns its published schema.

## History and ADR maintenance

Keep ADR IDs and historical rationale. Correct factual errors with dated notes; write a new ADR
for a changed decision and link the exact scope of amendment/supersession. Current specs should
read as current contracts, with links to history rather than accumulated strike-through paragraphs.
The fixed charter/roadmap/team `##` headings remain a TOME contract.

## Generation and checks

After reconciling local Dolt and export, run:

```sh
bd export -o /tmp/proxy-beads-export.jsonl
python3 - <<'PYSAFE'
import json
from pathlib import Path
current = Path(".beads/issues.jsonl")
exported = Path("/tmp/proxy-beads-export.jsonl")
def ids(path):
    return {json.loads(line)["id"] for line in path.read_text().splitlines() if line.strip()}
missing = ids(current) - ids(exported)
if missing:
    raise SystemExit(f"Stop: export would lose IDs: {sorted(missing)}")
current.write_bytes(exported.read_bytes())
PYSAFE
python3 scripts/docs/generate_docs.py
make docs-beads-check
```

`generate_docs.py --check` compares deterministic output without writing. The consistency checker
validates export IDs, generated views, local Markdown links/anchors, matching agent instructions
and required headings. It cannot prove architectural truth or live runtime behavior.
The generated timestamp is derived from the exported records, not the machine clock.

Normal issue synchronization uses Dolt. Never run an export that erases missing local records;
recover first. A local export is not a Dolt push, and neither is a code commit.

## Publication

[.tome/wiki.md](../.tome/wiki.md) owns ingestion rules and points to these sources.
The Confluence publisher reads the same Markdown; offline rendering is available before an
authorized publish. Generated-view checks must pass in publication CI. Editing local sources does
not update already-published Confluence pages, and no external publication is implied by validation.
