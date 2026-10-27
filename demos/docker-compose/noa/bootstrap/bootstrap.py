#!/usr/bin/env python3
"""Prepare the management plane for the NOA demo. Standard library only; it runs on the host against the
management plane the CF stack publishes (http://localhost:9000), so no image is built for it.

  bootstrap.py bind   --config FILE   bind the workspace to the online CFN; prints "bound" or "unchanged"
  bootstrap.py ensure --config FILE   bind, then create or reuse the MAS with its agents and associate the CE;
                                      prints the MAS id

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

REQUIRED = ("workspace_name", "mas_name", "mas_description", "ce_type", "ce_address")
OPTIONAL = ("agents",)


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
    seen = set()
    for agent in config.get("agents", []):
        if not str(agent.get("agent_id", "")).strip() or not str(agent.get("name", "")).strip():
            sys.exit("every agent requires agent_id and name")
        if agent["agent_id"] in seen:
            sys.exit(f"duplicate agent_id {agent['agent_id']!r}")
        seen.add(agent["agent_id"])
    return config


class Management:
    def __init__(self, base):
        self.base = base.rstrip("/")

    def call(self, path, method="GET", body=None, accept=()):
        request = urllib.request.Request(
            self.base + path, method=method, data=None if body is None else json.dumps(body).encode(),
            headers={"Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(request, timeout=5) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            if error.code in accept:
                return None
            raise Pending(f"{method} {path}: {error.code}: {error.read(1024).decode(errors='replace')}")
        except OSError as error:
            raise Pending(f"{method} {path}: {error}")


def bind_workspace(management, config, cfn_name):
    """Bind the workspace to the one online CFN (the management plane refuses CE associations otherwise)."""
    workspace = next((w for w in management.call("/api/workspaces")["workspaces"] if w["name"] == config["workspace_name"]), None)
    if workspace is None:
        raise Pending(f"workspace {config['workspace_name']!r} not found")
    online = [n for n in management.call("/api/cognition-fabric-nodes")["nodes"]
              if n["status"] == "online" and (not cfn_name or n["name"] == cfn_name)]
    if len(online) != 1:
        raise Pending(f"{len(online)} online CFNs match {cfn_name!r}" + (" (set CFN_NAME)" if online else ""))
    if workspace.get("cfn_id") == online[0]["id"]:
        return workspace["id"], False
    management.call("/api/workspaces/" + workspace["id"], "PUT", {"cfn_id": online[0]["id"]})
    return workspace["id"], True


def ensure_mas(management, workspace_id, config):
    """Reuse the MAS by name, adding the configured agents it lacks without dropping any it has; else create it."""
    path = f"/api/workspaces/{workspace_id}/multi-agentic-systems"
    wanted = config.get("agents", [])
    system = next((s for s in management.call(path)["systems"] if s["name"] == config["mas_name"]), None)
    if system is None:
        created = management.call(path, "POST", {"name": config["mas_name"], "description": config["mas_description"],
                                                 **({"agents": wanted} if wanted else {})})
        return created["id"]
    listed = system.get("agents") or []
    known = {a.get("agent_id") for a in listed}
    missing = [a for a in wanted if a["agent_id"] not in known]
    if missing:
        management.call(f"{path}/{system['id']}", "PUT", {"agents": listed + missing})
    return system["id"]


def associate_ce(management, workspace_id, mas_id, config):
    engines = management.call("/api/cognition-engines")["cognition_engines"]
    workspace = next((w for w in management.call("/api/workspaces")["workspaces"] if w["id"] == workspace_id), {})
    matching = [e for e in engines if e.get("ce_type") == config["ce_type"] and e.get("enforcing_url") == config["ce_address"]
                and (not e.get("cfn_id") or e["cfn_id"] == workspace.get("cfn_id"))]
    # A retained management database may list the old CFN's CE at the same
    # address. Select the workspace's registration and prefer its online entry.
    engine = next(iter(sorted(matching, key=lambda e: e.get("status") != "online")), None)
    if engine is None:
        raise Pending(f"CE {config['ce_type']!r} at {config['ce_address']!r} is not registered")
    management.call(f"/api/workspaces/{workspace_id}/multi-agentic-systems/{mas_id}/cognition-engines",
                    "POST", {"ce_id": engine["id"]}, accept=(409,))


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
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=("bind", "ensure"))
    parser.add_argument("--config", required=True)
    parser.add_argument("--mgmt", default=os.getenv("DEMO_MGMT_URL", "http://localhost:9000"))
    parser.add_argument("--cfn-name", default=os.getenv("CFN_NAME", ""))
    parser.add_argument("--timeout", type=float, default=90)
    args = parser.parse_args()
    config, management = load_config(args.config), Management(args.mgmt)
    if args.command == "bind":
        print("bound" if retry(lambda: bind_workspace(management, config, args.cfn_name), args.timeout)[1] else "unchanged")
        return

    def ensure():
        workspace_id, _ = bind_workspace(management, config, args.cfn_name)
        mas_id = ensure_mas(management, workspace_id, config)
        associate_ce(management, workspace_id, mas_id, config)
        return mas_id

    print(retry(ensure, args.timeout))


if __name__ == "__main__":
    main()
