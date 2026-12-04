#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Deterministic, offline Beads/ADR views. Never modifies issue state."""
from __future__ import annotations

import argparse
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PREFIX = "ioc-scaling-enforcement-proxy-"


def cell(value):
    return str(value or "—").replace("|", "\\|").replace("\n", " ")


def table(headers, rows):
    return "\n".join([
        "| " + " | ".join(headers) + " |",
        "|" + "|".join("---" for _ in headers) + "|",
        *("| " + " | ".join(cell(v) for v in row) + " |" for row in rows),
    ]) + "\n"


def adr_records(root):
    records = []
    for path in sorted((root / "docs/decisions").glob("[0-9][0-9][0-9][0-9]-*.md")):
        text = path.read_text()
        title = text.splitlines()[0].removeprefix("# ")
        status_line = next(line for line in text.splitlines() if line.startswith("**Status:**"))
        match = re.search(r"\b(Superseded|Proposed|Accepted)\b", status_line)
        if not match:
            raise ValueError(f"Unrecognized ADR status: {path}")
        records.append((path.name, title, match.group(1)))
    return records


def render(root=ROOT):
    issues = [json.loads(line) for line in (root / ".beads/issues.jsonl").read_text().splitlines() if line.strip()]
    issues.sort(key=lambda x: (x.get("priority", 9), x["id"]))
    by_id = {x["id"]: x for x in issues}
    snapshot = max((x.get("updated_at", "") for x in issues), default="unknown")
    adrs = adr_records(root)
    active = [x for x in issues if x["status"] not in {"closed", "deferred"}]

    def blockers(x):
        return [d["depends_on_id"] for d in x.get("dependencies", [])
                if d.get("type") == "blocks" and by_id.get(d["depends_on_id"], {}).get("status") != "closed"]

    def ready(x):
        return x["status"] == "open" and not blockers(x)

    def row(x):
        return ("`" + x["id"].removeprefix(PREFIX) + "`", x["title"], x["status"],
                "P" + str(x["priority"]), x.get("assignee"), (x.get("due_at") or "")[:10])

    def issue_table(xs):
        return table(["ID", "Work", "State", "Priority", "Assignee", "Due"], [row(x) for x in xs]) if xs else "None in this snapshot.\n"

    def page(title):
        return (f"# {title}\n\n<!-- kind: generated · source: .beads/issues.jsonl and docs/decisions/; generator: scripts/docs/generate_docs.py -->\n\n"
                f"Export snapshot: **{snapshot}**. Regenerate with `python3 scripts/docs/generate_docs.py`; do not edit by hand.\n"
                "This is local exported work state, not live remote state or runtime verification.\n\n")

    out = {}
    blocked = [x for x in active if blockers(x) or x["status"] == "blocked"]
    out["status.md"] = page("Status") + (
        f"## Summary\n\n{len(active)} active, {len(blocked)} blocked, "
        f"{sum(x['status'] == 'deferred' for x in issues)} deferred and "
        f"{sum(x['status'] == 'closed' for x in issues)} closed records.\n\n"
        "Accepted ADR 0045 sets December 15 delivery to Sidecar (Kubernetes/Envoy via explicit manifests) and OpenShell middleware, including AgentBridge A2A/MCP over HTTP/1.x on OpenShell. "
        "[ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM integration from OSS instead of postponing it; only Envoy and OpenShell are supported, and `shadi` is rejected without fallback. "
        "[ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) separately retires Envoy boundary activity publication; Envoy uses existing references and rejects `activity_profile: boundary`. "
        "Scoped automatic injection is implemented after PR #347; production identity/release qualification remains open and it stays outside the December gate. "
        "Implementation and validation evidence live in [architecture](architecture.md#progress-against-architecture). "
        "See [team assignments](team-assignments.md#agentbridge-collaboration-with-the-core-team) "
        "for AgentBridge delivery, shared-core/security and contract/audit responsibilities.\n\n"
        "## In Progress\n\n" + issue_table([x for x in active if x["status"] == "in_progress"]) +
        "\n## Ready P1 Work\n\n" + issue_table([x for x in active if ready(x) and x["priority"] <= 1 and x["issue_type"] != "epic"]) +
        "\n## Recently Resolved\n\n" + issue_table(sorted([x for x in issues if x["status"] == "closed"], key=lambda x: x.get("closed_at", x.get("updated_at", "")), reverse=True)[:8]) +
        "\nSee [actions](actions.md), [issues](issues.md), [discussions](discussions.md) and [decision log](decision-log.md).\n")
    out["actions.md"] = page("Actions") + "## Ready Work\n\n" + issue_table([
        x for x in active if ready(x) and x["issue_type"] != "epic" and x["priority"] <= 2])
    out["actions.md"] += "\n## In Progress\n\n" + issue_table([x for x in active if x["status"] == "in_progress"])
    out["actions.md"] += "\n## Blocked Work\n\n" + table(["ID", "Work", "Unmet prerequisite IDs"], [
        (x["id"].removeprefix(PREFIX), x["title"], ", ".join(k.removeprefix(PREFIX) for k in blockers(x)) or "Explicit blocked status; inspect issue")
        for x in blocked if x["issue_type"] != "epic" and x["priority"] <= 2])
    out["actions.md"] += "\nP3 and deferred work remain in Beads; readiness is not a new delivery commitment.\n"
    epics = [x for x in issues if x["issue_type"] == "epic"]
    out["roadmap.md"] = page("Roadmap") + """## Intent

Working prototype and demo on **2026-12-15**. Accepted ADR 0045 amends ADR 0035: Sidecar
(Kubernetes/Envoy via explicit manifests), an OpenShell supervisor-middleware adapter and AgentBridge
A2A/MCP over HTTP/1.x on OpenShell, with allow/block and audit evidence.
[ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its native MCP/SLIM
integration from OSS. Envoy and OpenShell are the only supported adapters; removed selections
fail explicitly without fallback. OpenShell replaces the proxy-owned supervisor. Scoped automatic injection under ADR 0037
is implemented after PR #347; its production qualification remains outside the December gate.
Full trace export remains deferred; Envoy traceparent composition stays required by ADR 0030.
[ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) retires the opt-in
Envoy boundary publisher; application-owned telemetry supplies evidence, and the retired
`activity_profile: boundary` fails explicitly.
October's integration profile is historical evidence, not current adapter support. ADR 0036
supersedes ADR 0033's CF content-input contract. MAS-Lab remains the KPI venue under ADR 0040. Rafael accepted NOA as the
reference scenario on 2026-10-28 (`58t.1` closed), replacing the historical SRE scenario.
ADRs 0039/0041 preserve the retired relay/sender-host rationale and dated evidence; neither
establishes a current SHADi deployment path or future release commitment.

## Generation Rules

Epic status, dates and assignees come from Beads. Overdue dates are preserved, not silently moved.
Accepted scope comes from charter/ADRs. Proposals do not override it. Parent-child edges group work;
only active `blocks` prerequisites determine the blocker table. The AgentBridge milestone view
includes historical delivery records and the OpenShell epic that carries AgentBridge in December.
Historical task rows retain their exported state; they do not override ADR 0051 or restore a
retired flavor. Use `assignee`, not the record's `owner`.

## Delivery Shape

| Stage | Intended outcome |
|---|---|
| Current foundation | Shared Go core, Envoy/OpenShell adapters, direct CFN audit and native installation controllers |
| Historical October integration demo | Then-current A2A sender authorization and NOA Envoy through real CF with disclosed deterministic CE; not current SHADi support or release qualification |
| December prototype | Sidecar (Kubernetes/Envoy via explicit manifests), OpenShell middleware and AgentBridge A2A/MCP over HTTP/1.x on OpenShell, real CE enforcement at their specified coverage; KPIs measured at MAS-Lab (ADR 0040) |
| Implemented outside the December gate | Scoped automatic injection/operator adoption; production qualification remains separate |
| Later / deferred | Cilium, SDK, full tracing and richer dispositions according to Beads; no retained SHADi flavor |

## Active Epics

""" + issue_table([x for x in epics if x["status"] not in {"closed", "deferred"} and x.get("due_at")])
    out["roadmap.md"] += "\n### AgentBridge history and OpenShell milestones\n\n" + issue_table([
        by_id[PREFIX + key] for key in ("02j.9", "02j.1", "02j", "qri3", "qri3.5") if PREFIX + key in by_id])
    out["roadmap.md"] += """
Historical relay acceptance and SHADi integration qualification retain their original scope;
ADR 0051 retires those implementations. December AgentBridge delivery uses OpenShell under
ADR 0045. A2A-only evidence does not close MCP acceptance. The reference-demo data path is
tracked in `58t.2`; overall demo scope and M8 remain separate (`58t`, `58t.7`).
The [team collaboration boundaries](team-assignments.md#agentbridge-collaboration-with-the-core-team)
define the OpenShell implementation lead and upstream relationship, shared-core/security review and
API/audit review. December delivery covers Envoy and OpenShell, including AgentBridge on OpenShell;
AgentBridge is not a third adapter. Scoped operator automation is implemented
outside the December gate. OpenShell replaces the proxy-owned supervisor under ADR 0045.
"""
    out["roadmap.md"] += "\n## Planned (Unscheduled)\n\n" + issue_table([x for x in epics if x["status"] == "deferred" or (x["status"] != "closed" and not x.get("due_at"))])
    out["roadmap.md"] += """
## Critical Path

The published CF activity trace/span contract supports current adapters. Rafael confirmed
pre-decision evidence and exact call/session binding as proven on 2026-10-28 (`2my.4`, `3aam` closed).
Timeout configuration and NOA measurements were confirmed complete by Rafael on 2026-10-28 (`2my.6`).
Remaining production semantic/release qualification and identity agreements stay open.
M8 tracks a MAS-Lab run, protocol KPI item sets/reporting, the supported CFN/production CE
combination and both release deployment profiles. Explicit manifests (`9xf.3`) have controlled
fixture qualification; that does not establish production CE or release qualification.
The [current architecture](architecture.md#progress-against-architecture) records implemented
OpenShell middleware on pinned v0.1.6, authenticated identity binding, and named real-CF
Docker/Minikube campaigns. CFN audit delivery, including OpenShell variants, is implemented
through committed receipts and bounded volatile queues; ADR 0047 removes the proxy database,
UI, BFF and settings/query APIs. The [audit specification](specs/audit-persistence-settings.md#implementation-and-acceptance)
separates those local results from remaining release-profile audit qualification (`hck.2`),
production CFN/CE compatibility (`hck.1`) and packaging/transport qualification (`vpf.2`).
Retired SHADi/SLIM qualification is not a current delivery dependency. CF-owned published
schemas and stored audit history remain unchanged; their compatibility belongs to CF.
Scoped operator adoption and NOA Minikube parity are
implemented; production outbound identity qualification remains separate. Automatic injection
does not gate December. Full CF tracing remains deferred, not a December prerequisite.
Inspect [actions](actions.md) for actual issue prerequisites.

## Completed / Retired Epics

""" + issue_table([x for x in epics if x["status"] == "closed"])
    out["roadmap.md"] += "\n## How To Regenerate\n\nSynchronize the working copy from main, safely export intentional Beads updates, then run `python3 scripts/docs/generate_docs.py` and `make docs-beads-check`.\n"
    risk = lambda x: (x["issue_type"] in {"bug", "decision"} or bool(set(x.get("labels", [])) & {"risk", "disagreement"}) or "RISK:" in x["title"])
    out["issues.md"] = page("Issues and Risks") + "## Open\n\n" + issue_table([x for x in active if risk(x)])
    out["issues.md"] += "\n## Deferred\n\n" + issue_table([x for x in issues if x["status"] == "deferred" and risk(x)])
    out["issues.md"] += "\n## Resolved\n\n" + issue_table([x for x in issues if x["status"] == "closed" and risk(x)])
    discussion = lambda x: (x["issue_type"] == "decision" or bool(set(x.get("labels", [])) & {"discussion", "open-question", "disagreement"}) or x["title"].startswith("[Discussion]"))
    out["discussions.md"] = page("Discussions") + "## Open Topics\n\n" + issue_table([x for x in active if discussion(x)])
    out["discussions.md"] += "\n## Proposed ADRs\n\n" + table(["Record", "State"], [(f"[{title}](decisions/{name})", state) for name, title, state in adrs if state == "Proposed"])
    out["discussions.md"] += "\nBeads topics may include implementation/validation beyond an ADR decision; inspect acceptance criteria before closure.\n"
    out["decision-log.md"] = page("Decision Log") + "## Records\n\n" + table(["Decision", "Status"], [(f"[{title}](decisions/{name})", state) for name, title, state in adrs])
    out["decision-log.md"] += "\n## Pending Work\n\nSee [discussions](discussions.md); a proposed ADR is not an accepted contract. Amendment scopes remain in the individual ADRs.\n"
    out["decisions/README.md"] = """# Decisions (ADRs)

<!-- kind: generated · source: numbered ADRs; generator: scripts/docs/generate_docs.py -->

ADRs own decisions, not live work status. Accepted does not mean implemented or verified.
Proposed records do not supersede accepted decisions. Read the record for exact amendment scope.
Correct factual errors in place with a date; use a new ADR for a changed decision. Keep old IDs.
Regenerate this index with `python3 scripts/docs/generate_docs.py`.

## Current reading path

Start with [0051](0051-retire-shadi-flavor-for-oss.md): Envoy and OpenShell are the two
supported adapters. SHADi, its native MCP/SLIM integration and proxy-owned mappings are
retired, not postponed. Removed selections fail explicitly; CF-owned schemas/history remain.
[0050](0050-retire-envoy-boundary-activity-publication.md) independently retires Envoy
boundary activity publication and rejects its old route profile. 0051 only amends its
retention of SHADi, not that Envoy decision.
Read 0012/0015 for ownership, 0021/0030 for shared components/language as amended by 0051,
0047 for CFN-only audit without a proxy database/UI, 0031/0042 for metadata narrowed by 0051,
and 0034 for demo claims. 0036 supersedes 0033; 0024 still defers tracing.
0045 retains December Sidecar/OpenShell delivery, including AgentBridge on OpenShell;
0051 supersedes its SHADi postponement. 0046's LLM coverage amendment remains Proposed.
0039/0041 preserve historical relay/sender-host rationale; 0027/0028 are historical too.
0040 fixes the KPI venue. Read the charter for current KPI/coverage scope, and each ADR
for its exact amendment or supersession boundary.

## Index

""" + table(["Decision", "Status"], [(f"[{title}]({name})", state) for name, title, state in adrs])
    out["decisions/README.md"] += "\n## Superseded\n\n" + table(["Historical decision", "Status"], [(f"[{title}]({name})", state) for name, title, state in adrs if state == "Superseded"])
    return {root / "docs" / name: text for name, text in out.items()}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    stale = []
    for path, text in render().items():
        if not path.exists() or path.read_text() != text:
            stale.append(str(path.relative_to(ROOT)))
            if not args.check:
                path.write_text(text)
    if args.check and stale:
        print("Stale generated documentation: " + ", ".join(stale))
        return 1
    print("Generated documentation is current." if args.check else f"Updated {len(stale)} generated documents.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
