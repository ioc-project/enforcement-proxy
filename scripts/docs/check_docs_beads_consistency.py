#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Validate the Beads export and documentation contracts used by TOME."""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
DOCS = ROOT / "docs"
GENERATED_DOCS = {
    "actions.md",
    "decision-log.md",
    "discussions.md",
    "issues.md",
    "roadmap.md",
    "status.md",
}
HEADING_CONTRACTS = {
    "charter.md": {
        "Problem Statement", "Why Now", "Alignment", "Scope, Assumptions & Boundaries",
        "Ideal Customer Profile (ICP)", "Goals", "KPIs", "Blast Radius", "Optionality",
        "Outcome / Exit Condition",
    },
    "roadmap.md": {
        "Intent", "Generation Rules", "Delivery Shape", "Active Epics", "Critical Path",
        "Completed / Retired Epics", "How To Regenerate",
    },
    "team-assignments.md": {
        "Roster", "Leadership & Decision Responsibility", "Advisors",
        "External / Partner Engagement Owners", "Peer T3s in the Area",
    },
}
LINK = re.compile(r"(?<!!)\[[^]]*]\(([^)\s]+)(?:\s+[^)]*)?\)")
HEADING = re.compile(r"^#{1,6}\s+(.+?)\s*#*\s*$", re.MULTILINE)


def slug(value: str) -> str:
    value = value.lower().strip()
    value = re.sub(r"[`*_]", "", value)
    value = re.sub(r"[^a-z0-9\s-]", "", value)
    return re.sub(r"[\s-]+", "-", value).strip("-")


def fail(errors: list[str], message: str) -> None:
    errors.append(message)


def validate_export(errors: list[str]) -> None:
    seen: set[str] = set()
    path = ROOT / ".beads/issues.jsonl"
    for number, line in enumerate(path.read_text().splitlines(), start=1):
        try:
            record = json.loads(line)
        except json.JSONDecodeError as exc:
            fail(errors, f"{path}:{number}: invalid JSON: {exc.msg}")
            continue
        identifier = record.get("id")
        if not isinstance(identifier, str) or not identifier:
            fail(errors, f"{path}:{number}: missing Beads id")
        elif identifier in seen:
            fail(errors, f"{path}:{number}: duplicate Beads id {identifier}")
        else:
            seen.add(identifier)
        if not record.get("title"):
            fail(errors, f"{path}:{number}: {identifier}: missing title")
        if record.get("status") not in {"open", "in_progress", "blocked", "closed", "deferred"}:
            fail(errors, f"{path}:{number}: {identifier}: invalid status")


def validate_docs(errors: list[str]) -> None:
    markdown = list(DOCS.rglob("*.md")) + list(ROOT.glob("*.md"))
    for directory in ("backend", "deployments", "frontend", "sdk", "wasm", "scripts", ".tome"):
        markdown.extend((ROOT / directory).rglob("*.md"))
    # Dependency and build output can contain third-party Markdown with links
    # that are intentionally outside this repository's documentation contract.
    markdown = sorted(path for path in set(markdown)
                      if not {"node_modules", "dist", ".yarn"}.intersection(path.relative_to(ROOT).parts))
    anchors: dict[Path, set[str]] = {}
    for path in markdown:
        text = path.read_text()
        anchors[path] = {slug(heading) for heading in HEADING.findall(text)}
        if path.name in GENERATED_DOCS and "<!-- kind: generated" not in text:
            fail(errors, f"{path.relative_to(ROOT)}: generated document lacks its source marker")

    for name, required in HEADING_CONTRACTS.items():
        actual = anchors[DOCS / name]
        missing = sorted(slug(item) for item in required if slug(item) not in actual)
        if missing:
            fail(errors, f"docs/{name}: missing TOME heading(s): {', '.join(missing)}")

    for path in markdown:
        for target in LINK.findall(path.read_text()):
            if target.startswith(("http://", "https://", "mailto:")):
                continue
            relative, _, anchor = target.partition("#")
            destination = (path.parent / relative).resolve() if relative else path.resolve()
            if not destination.exists():
                fail(errors, f"{path.relative_to(ROOT)}: broken link {target}")
            elif anchor and destination.suffix == ".md" and slug(anchor) not in anchors.get(destination, set()):
                fail(errors, f"{path.relative_to(ROOT)}: broken anchor {target}")

    if (ROOT / "AGENTS.md").read_text() != (ROOT / "CLAUDE.md").read_text():
        fail(errors, "AGENTS.md and CLAUDE.md must remain mirrored")

    # All generated views are reproducible from the checked-in export/ADRs.
    if __package__:
        from .generate_docs import render
    else:
        from generate_docs import render
    for path, expected in render(ROOT).items():
        if not path.exists() or path.read_text() != expected:
            fail(errors, f"{path.relative_to(ROOT)}: stale; run scripts/docs/generate_docs.py")


def main() -> int:
    errors: list[str] = []
    validate_export(errors)
    validate_docs(errors)
    if errors:
        print("Documentation/Beads consistency check failed:", file=sys.stderr)
        print("\n".join(f"- {error}" for error in errors), file=sys.stderr)
        return 1
    print("Documentation/Beads consistency check passed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
