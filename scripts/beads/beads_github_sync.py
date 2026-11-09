#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Publish the committed Beads export to GitHub, without a CI Dolt database.

Existing links are updated automatically. Only publish:github opts an unlinked
Bead into creation. A marker in the created issue makes retries idempotent even
before its URL is copied back into the local Beads database.
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import tempfile
from pathlib import Path
from typing import Any

ISSUE_URL = re.compile(r"^https://github\.com/(?P<repo>[^/]+/[^/]+)/issues/(?P<number>\d+)$")
IDENTITY = re.compile(r"<!-- beads-github-sync:id=([^\s<>]+) -->")
PUBLISHED_STATE = re.compile(r"<!-- beads-github-sync:state=([a-z_]+) -->")
MARKER = "<!-- beads-github-sync:metadata -->"
MANAGED_LABEL = "beads:managed"
ACTIVE = {"open", "in_progress", "blocked"}


def load_export(path: str) -> list[dict[str, Any]]:
    records = [json.loads(line) for line in Path(path).read_text().splitlines() if line.strip()]
    seen = set()
    for record in records:
        identifier = record.get("id")
        if not isinstance(identifier, str) or not identifier or re.search(r"[\s<>]", identifier):
            raise ValueError("invalid Beads ID")
        if identifier in seen:
            raise ValueError("duplicate Beads ID: " + identifier)
        seen.add(identifier)
    return records


def issue_number(bead: dict[str, Any], repository: str) -> int | None:
    value = bead.get("external_ref")
    match = ISSUE_URL.match(value) if isinstance(value, str) else None
    return int(match.group("number")) if match and match.group("repo") == repository else None


def metadata(bead: dict[str, Any]) -> str:
    return "\n".join([
        f"<!-- beads-github-sync:id={bead['id']} -->",
        f"<!-- beads-github-sync:state={bead['status']} -->",
        MARKER,
        f"Beads: `{bead['id']}` · State: `{bead['status']}` · Priority: `P{bead.get('priority', '—')}`",
        "Managed from the Beads export committed to main. Update work state in Beads, then commit/export it; GitHub comments remain available for discussion.",
    ])


def body(bead: dict[str, Any]) -> str:
    parts = [bead.get("description") or ""]
    if bead.get("acceptance_criteria"):
        parts.append("## Acceptance criteria\n\n" + bead["acceptance_criteria"])
    parts.append(metadata(bead))
    return "\n\n".join(part for part in parts if part)


def plan(beads: list[dict[str, Any]], issues: list[dict[str, Any]], repository: str, scope: set[str]) -> dict[str, Any]:
    by_number = {item["number"]: item for item in issues}
    by_id = {}
    for github in issues:
        for identifier in IDENTITY.findall(github.get("body") or ""):
            if identifier in by_id:
                raise ValueError("duplicate publication marker: " + identifier)
            by_id[identifier] = github["number"]

    managed, creates = [], []
    linked_numbers = set()
    for bead in beads:
        identifier = bead["id"]
        if scope and identifier not in scope:
            continue
        status = bead.get("status")
        if status not in ACTIVE | {"closed", "deferred"}:
            raise ValueError("invalid Beads status: " + identifier)
        explicit = "publish:github" in (bead.get("labels") or [])
        reference, marked = issue_number(bead, repository), by_id.get(identifier)
        if reference is not None and marked is not None and reference != marked:
            raise ValueError("conflicting publication links: " + identifier)
        number = reference if reference is not None else marked
        if number is None:
            if explicit and status in ACTIVE:
                if bead.get("external_ref"):
                    raise ValueError("publication reference belongs to another tracker: " + identifier)
                creates.append({"id": identifier, "title": bead["title"], "body": body(bead)})
            continue
        if number in linked_numbers:
            raise ValueError("multiple Beads link the same GitHub issue")
        linked_numbers.add(number)
        github = by_number.get(number)
        if github is None:
            raise ValueError("linked GitHub issue is missing: " + identifier)
        markers = IDENTITY.findall(github.get("body") or "")
        if markers and markers != [identifier]:
            raise ValueError("conflicting publication links: " + identifier)
        # Deferral is not completion; preserve its existing GitHub state.
        state = github["state"].lower()
        if status == "closed":
            state = "closed"
        elif status in ACTIVE and (explicit or PUBLISHED_STATE.findall(github.get("body") or "") == ["closed"]):
            # Intent survives skipped runs. Explicit publication remains
            # canonical; otherwise only undo a closure published by this tool.
            state = "open"
        title, rendered = bead["title"], body(bead)
        # Existing human/legacy text is left alone when it already carries
        # the current description. A real field change remains detectable even
        # when several main pushes occur before the next publication.
        plain = rendered.split("<!-- beads-github-sync:id=", 1)[0].strip()
        legacy_current = (github.get("body") or "").strip() == plain
        edit = title != github.get("title") or (rendered != github.get("body") if markers else not legacy_current)
        if state == "closed" and state != github["state"].lower():
            edit = True  # Persist the tool-owned closure for future resumption.
        managed.append({
            "id": identifier, "number": number, "state": state,
            "title": title, "body": rendered,
            "edit": edit,
            "change_state": state != github["state"].lower(),
        })
    return {"candidate_ids": [item["id"] for item in creates], "creates": creates,
            "managed": managed, "retire": [],
            "summary": {"create": len(creates), "linked": len(managed),
                        "edit": sum(item["edit"] for item in managed),
                        "change_state": sum(item["change_state"] for item in managed)}}


def apply(publication: dict[str, Any], repository: str) -> None:
    def gh(*args: str) -> None:
        # Keep stdout reserved for the JSON plan, including when gh prints a URL.
        result = subprocess.run(["gh", *args], text=True, capture_output=True)
        if result.returncode:
            raise RuntimeError(result.stderr.strip() or "GitHub update failed")

    with tempfile.TemporaryDirectory(prefix="beads-github-") as directory:
        path = Path(directory) / "body.md"
        if publication["creates"]:
            gh("label", "create", MANAGED_LABEL, "--repo", repository, "--color", "1d76db",
               "--description", "Published and managed by Beads", "--force")
        for item in publication["managed"]:
            number = str(item["number"])
            edit_args = ("issue", "edit", number, "--repo", repository, "--title", item["title"], "--body-file", str(path))
            if item["edit"]:
                path.write_text(item["body"])
            # Persist close intent before closing. Retain it during a reopen
            # until the state change succeeds, so partial retries cannot lose it.
            if item["edit"] and item["state"] == "closed":
                gh(*edit_args)
            if item["change_state"]:
                command = "close" if item["state"] == "closed" else "reopen"
                gh("issue", command, number, "--repo", repository)
            if item["edit"] and item["state"] != "closed":
                gh(*edit_args)
        for item in publication["creates"]:
            path.write_text(item["body"])
            gh("issue", "create", "--repo", repository, "--title", item["title"],
               "--body-file", str(path), "--label", MANAGED_LABEL)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--export", required=True, dest="export_path")
    parser.add_argument("--issues", required=True)
    parser.add_argument("--repository", required=True)
    parser.add_argument("--only-issues", default="")
    parser.add_argument("--apply", action="store_true", help="write the validated plan; default is read-only")
    args = parser.parse_args()
    scope = {item.strip() for item in args.only_issues.split(",") if item.strip()}
    try:
        publication = plan(load_export(args.export_path), json.loads(Path(args.issues).read_text()), args.repository, scope)
        if args.apply:
            apply(publication, args.repository)
    except (ValueError, RuntimeError) as error:
        parser.exit(1, f"Publication refused: {error}\n")
    print(json.dumps(publication, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
