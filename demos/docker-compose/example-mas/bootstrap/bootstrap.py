#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Prepare the management plane for the example MAS demo. Standard library only; it runs on the host against the
management plane the CF stack publishes (http://localhost:9000), so no image is built for it.

  bootstrap.py bind   --config FILE   bind the workspace to the online CFN; prints "bound" or "unchanged"

Both retry until the management plane answers (--timeout seconds) and fail with the last reason otherwise.
CFN_NAME, or --cfn-name, narrows which online CFN is chosen.
"""
import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.request

REQUIRED = ("workspace", "mas_name", "mas_description", "ce_type", "ce_address")
OPTIONAL = ()


class Pending(Exception):
    """Something the management plane may still provide (a CFN coming online, a CE registering)."""


def load_config(path):
    with open(path, encoding="utf-8") as source:
        config = json.load(source)
    unknown = set(config) - set(REQUIRED) - set(OPTIONAL)
    if unknown:
        sys.exit(f"bootstrap configuration has unknown fields: {sorted(unknown)}")
    for key in REQUIRED:
        if not str(config.get(key, "")).strip():
            sys.exit(f"bootstrap configuration requires {key}")
    if config["workspace"] != "default":
        sys.exit("bootstrap workspace must be default")
    return config


class Management:
    def __init__(self, base):
        self.base = base.rstrip("/")

    def call(self, path, method="GET", body=None, accept=()):
        request = urllib.request.Request(
            self.base + path,
            method=method,
            data=None if body is None else json.dumps(body).encode(),
            headers={"Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(request, timeout=5) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            if error.code in accept:
                return None
            raise Pending(f"{method} {path}: HTTP {error.code}")
        except (OSError, ValueError):
            raise Pending(f"{method} {path}: request failed or returned invalid JSON") from None


def bind_workspace(management, config, cfn_name):
    """Bind the workspace to the one online CFN (the management plane refuses CE associations otherwise)."""
    if config.get("workspace") != "default":
        raise ValueError("bootstrap workspace must be default")
    workspaces = [
        w
        for w in management.call("/api/workspaces")["workspaces"]
        if w["name"] == "Default Workspace"
    ]
    if len(workspaces) != 1:
        raise Pending("exactly one built-in default workspace is required")
    workspace = workspaces[0]
    online = [
        n
        for n in management.call("/api/cognition-fabric-nodes")["nodes"]
        if n["status"] == "online" and (not cfn_name or n["name"] == cfn_name)
    ]
    if len(online) != 1:
        raise Pending(
            f"{len(online)} online CFNs match {cfn_name!r}" + (" (set CFN_NAME)" if online else "")
        )
    if workspace.get("cfn_id") == online[0]["id"]:
        return workspace["id"], False
    if workspace.get("cfn_id"):
        raise ValueError(
            "default workspace is already bound to a different CFN; refusing to retarget it"
        )
    management.call("/api/workspaces/" + workspace["id"], "PUT", {"cfn_id": online[0]["id"]})
    return workspace["id"], True


def associate_ce(management, workspace_id, mas_id, config):
    engines = management.call("/api/cognition-engines")["cognition_engines"]
    workspace = next(
        (w for w in management.call("/api/workspaces")["workspaces"] if w["id"] == workspace_id), {}
    )
    matching = [
        e
        for e in engines
        if e.get("ce_type") == config["ce_type"]
        and e.get("enforcing_url") == config["ce_address"]
        and e.get("cfn_id") == workspace.get("cfn_id")
        and e.get("status") == "online"
    ]
    if len(matching) != 1:
        raise Pending(f"expected exactly one online CE for the bound CFN; found {len(matching)}")
    engine = matching[0]
    management.call(
        f"/api/workspaces/{workspace_id}/multi-agentic-systems/{mas_id}/cognition-engines",
        "POST",
        {"ce_id": engine["id"]},
        accept=(409,),
    )


def retry(step, timeout):
    deadline, last = time.time() + timeout, "nothing tried"
    while True:
        try:
            return step()
        except Pending as pending:
            last = str(pending)
        remaining = deadline - time.time()
        if remaining <= 0:
            sys.exit(f"bootstrap failed: {last}")
        print(f"bootstrap pending: {last}", file=sys.stderr)
        time.sleep(min(2, remaining))


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("command", choices=("bind",))
    parser.add_argument("--config", required=True)
    parser.add_argument("--mgmt", default=os.getenv("DEMO_MGMT_URL", "http://localhost:9000"))
    parser.add_argument("--cfn-name", default=os.getenv("CFN_NAME", ""))
    parser.add_argument("--timeout", type=float, default=90)
    args = parser.parse_args()
    config, management = load_config(args.config), Management(args.mgmt)
    print(
        "bound"
        if retry(lambda: bind_workspace(management, config, args.cfn_name), args.timeout)[1]
        else "unchanged"
    )


if __name__ == "__main__":
    main()
