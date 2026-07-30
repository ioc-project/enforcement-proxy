#!/usr/bin/env python3
"""Build a safe, curated publication plan for Beads → GitHub Issues.

The workflow owns side effects. This helper only reads Beads and GitHub JSON and
emits a deterministic plan, which makes the publication policy testable.
"""

from __future__ import annotations

import argparse
import json
import re
from pathlib import Path
from typing import Any


ISSUE_URL = re.compile(r"^https://github\.com/(?P<repo>[^/]+/[^/]+)/issues/(?P<number>\d+)$")
AUTO_TYPES = {"epic", "bug", "decision"}
MANAGED_LABEL = "beads:managed"
RETIRED_LABEL = "beads:retired"
MARKER = "<!-- beads-github-sync:metadata -->"
BATCH_SIZE = 50


def load(path: str) -> list[dict[str, Any]]:
    return json.loads(Path(path).read_text())


def issue_number(bead: dict[str, Any], repository: str) -> int | None:
    value = bead.get("external_ref")
    if not isinstance(value, str):
        return None
    match = ISSUE_URL.match(value)
    if not match or match.group("repo") != repository:
        return None
    return int(match.group("number"))


def is_eligible(bead: dict[str, Any]) -> bool:
    if bead.get("status") != "open":
        return False
    labels = set(bead.get("labels") or [])
    return (
        bead.get("issue_type") in AUTO_TYPES
        or "risk" in labels
        or "publish:github" in labels
    )


def metadata(bead: dict[str, Any]) -> str:
    labels = set(bead.get("labels") or [])
    parent = bead.get("parent") or "—"
    due = bead.get("due_at") or "—"
    owner = bead.get("owner") or "unassigned"
    return "\n".join(
        [
            MARKER,
            "**Managed by Beads.** Beads is the canonical source for this work item; GitHub is for visibility and comments.",
            f"- Beads ID: `{bead['id']}`",
            f"- Type: `{bead.get('issue_type', 'task')}` · Priority: `P{bead.get('priority', '—')}`",
            f"- Owner: {owner}",
            f"- Parent: `{parent}` · Due: {due}",
            f"- Publication: {'explicit (`publish:github`)' if 'publish:github' in labels else 'policy-selected'}",
        ]
    )


def batches(items: list[str], size: int = BATCH_SIZE) -> list[list[str]]:
    return [items[start : start + size] for start in range(0, len(items), size)]


def plan(beads: list[dict[str, Any]], issues: list[dict[str, Any]], repository: str, scope: set[str], cleanup_legacy: bool) -> dict[str, Any]:
    by_number = {item["number"]: item for item in issues}
    linked_numbers = {number for bead in beads if (number := issue_number(bead, repository)) is not None}
    candidates = [bead for bead in beads if is_eligible(bead) and (not scope or bead["id"] in scope)]
    # A manual `only_issues` dispatch is a safe smoke-test scope: do not
    # reconcile or retire unrelated linked records during that run.
    linked = [
        bead for bead in beads
        if issue_number(bead, repository) is not None and (not scope or bead["id"] in scope)
    ]

    managed = []
    retire = []
    for bead in linked:
        number = issue_number(bead, repository)
        assert number is not None
        github = by_number.get(number)
        if not github:
            continue
        # A linked closed Bead is legitimate history. Keep it visibly managed;
        # only *unlinked* closed records are candidates for legacy retirement.
        if is_eligible(bead) or bead.get("status") == "closed":
            managed.append({"id": bead["id"], "number": number, "state": bead["status"], "metadata": metadata(bead)})
        elif bead.get("status") == "open":
            retire.append({"id": bead["id"], "number": number, "close": github.get("state") == "OPEN", "reason": "no longer eligible for automatic publication"})

    # Legacy records have no Beads link. Only a manual migration may touch them,
    # and only if they carry the labels produced by the old mirror.
    # Legacy records have no Bead ID, so they cannot participate in a scoped
    # smoke test. Require an unscoped, explicitly opted-in migration.
    if cleanup_legacy and not scope:
        for github in issues:
            labels = {label["name"] for label in github.get("labels", [])}
            if (
                github["number"] not in linked_numbers
                and github.get("state") == "CLOSED"
                and ("type::task" in labels or "type::epic" in labels or "type::decision" in labels)
                and any(label.startswith("priority::") for label in labels)
            ):
                retire.append({"id": None, "number": github["number"], "close": False, "reason": "legacy unlinked Beads mirror"})

    return {
        "candidate_ids": [bead["id"] for bead in candidates],
        "candidate_batches": batches([bead["id"] for bead in candidates]),
        "managed": managed,
        "retire": retire,
        "summary": {
            "candidates": len(candidates),
            "managed": len(managed),
            "retire": len(retire),
            "retire_open": sum(item["close"] for item in retire),
            "scope_skipped": sum(1 for bead in beads if is_eligible(bead) and scope and bead["id"] not in scope),
        },
    }


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--beads", required=True)
    parser.add_argument("--issues", required=True)
    parser.add_argument("--repository", required=True)
    parser.add_argument("--only-issues", default="")
    parser.add_argument("--cleanup-legacy", action="store_true")
    args = parser.parse_args()
    scope = {item.strip() for item in args.only_issues.split(",") if item.strip()}
    print(json.dumps(plan(load(args.beads), load(args.issues), args.repository, scope, args.cleanup_legacy), indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
