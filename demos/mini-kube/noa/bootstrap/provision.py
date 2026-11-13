#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit fresh adapter demo provisioning, separate from the CFN-free runtime controller.

Creates the canonical caller, moderator, specialist and provider records plus one
actual MCP server. Both adapters share identities.json, ce-config.json,
provisioning-receipt.json and mas-id; transport selection never changes identity.
An ambiguous creation response requires exact-ID recovery from the saved receipt;
the tool never retries creation or selects an existing MAS by name.
"""
import argparse
import fcntl
import hashlib
import importlib.util
import json
import math
import os
import re
import sys
import tempfile
import time
import uuid
import unicodedata
from pathlib import Path
from urllib.parse import quote, urlsplit


_SPEC = importlib.util.spec_from_file_location("noa_bootstrap", Path(__file__).with_name("bootstrap.py"))
bootstrap = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(bootstrap)

LOCAL_AGENTS = (
    ("noa-caller", "noa", "NOA ingress caller"),
    ("noa-moderator", "noa-moderator", "NOA moderator"),
    ("noa-schedule-agent", "noa-schedule-agent", "NOA schedule agent"),
    ("noa-itinerary-agent", "noa-itinerary-agent", "NOA itinerary agent"),
    ("noa-concierge-agent", "noa-concierge-agent", "NOA concierge agent"),
)
AGENTS = (*LOCAL_AGENTS, ("noa-llm", None, "NOA model gateway"))
DEMO = Path(__file__).resolve().parents[1]
_NAMES_SPEC = importlib.util.spec_from_file_location("noa_physical_names", DEMO / "runtime/names.py")
names = importlib.util.module_from_spec(_NAMES_SPEC)
_NAMES_SPEC.loader.exec_module(names)
RECEIPT_NAME = "provisioning-receipt.json"
ARTIFACT_NAMES = ("identities.json", "ce-config.json", "mas-id")


class ProvisioningError(Exception):
    """Provisioning cannot safely continue without changing or recovering inputs."""


def render_ce(value, identity_map):
    """Rewrite exact identity values, never text, patterns, rule IDs or substrings."""
    if isinstance(value, list):
        return [render_ce(item, identity_map) for item in value]
    if isinstance(value, dict):
        return {key: [identity_map.get(item, item) for item in item_value]
                if key in ("sources", "destinations") and isinstance(item_value, list)
                else render_ce(item_value, identity_map) for key, item_value in value.items()}
    return value



def render_demo_ce(template, identity_map, adapter):
    """Bind the shared logical policy without claiming additional adapter coverage."""
    if adapter not in ("envoy", "shadi", "openshell") or not isinstance(template, dict):
        raise ProvisioningError("a supported adapter and CE policy object are required")
    selected = dict(template)
    roles = {"noa-caller", "noa-planner", "noa-moderator", "noa-schedule-agent",
             "noa-itinerary-agent", "noa-concierge-agent", "noa-mcp", "noa-llm"}
    def verify(value):
        if isinstance(value, dict):
            for key, field in value.items():
                if key in ("sources", "destinations"):
                    if not isinstance(field, list) or any(not isinstance(item, str) for item in field):
                        raise ProvisioningError("CE identity fields must be string arrays")
                    if any(item in roles and item not in identity_map for item in field):
                        raise ProvisioningError("CE policy references an unadopted demo role")
                else:
                    verify(field)
        elif isinstance(value, list):
            for item in value:
                verify(item)
    verify(selected)
    return render_ce(selected, identity_map)

def _json_bytes(value):
    return (json.dumps(value, indent=2, sort_keys=True, ensure_ascii=False) + "\n").encode("utf-8")


def _digest(raw):
    return hashlib.sha256(raw).hexdigest()


def _atomic_write(path, raw):
    """Fsync a replacement before publishing it, then persist the directory entry."""
    descriptor, temporary = tempfile.mkstemp(prefix="." + path.name + ".", dir=path.parent)
    try:
        with os.fdopen(descriptor, "wb") as target:
            os.fchmod(target.fileno(), 0o644)  # Nonsecret inputs may be mounted by a different demo UID.
            target.write(raw)
            target.flush()
            os.fsync(target.fileno())
        os.replace(temporary, path)
        directory = os.open(path.parent, os.O_RDONLY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def _retry_safe(step, deadline, label):
    while True:
        try:
            return step()
        except bootstrap.Pending:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise ProvisioningError(label + " unavailable; retry with the same output directory") from None
            time.sleep(min(2, remaining))


def _valid_id(value):
    return isinstance(value, str) and value and value == value.strip() and not any(unicodedata.category(c) == "Cc" for c in value)


def _verify_owned_records(detail, receipt):
    """Verify the exact resource created by this operation; never select by name."""
    request = receipt["request"]
    if not isinstance(detail, dict) or detail.get("id") != receipt["mas_id"] or detail.get("name") != request["name"]:
        raise ProvisioningError("created MAS detail does not match the recorded exact ID and name")
    agents = detail.get("agents")
    if not isinstance(agents, list) or len(agents) != len(request["agents"]):
        raise ProvisioningError("created MAS does not retain exactly the requested agents")
    observed = {}
    for agent in agents:
        if not isinstance(agent, dict) or not _valid_id(agent.get("agent_id")) or agent["agent_id"] in observed:
            raise ProvisioningError("created MAS has malformed or duplicate agent IDs")
        observed[agent["agent_id"]] = agent.get("name")
    if observed != {agent["agent_id"]: agent["name"] for agent in request["agents"]}:
        raise ProvisioningError("management rewrote or changed the requested canonical agent IDs")
    servers = detail.get("mcp_servers")
    if not isinstance(servers, list) or len(servers) != 1 or not isinstance(servers[0], dict):
        raise ProvisioningError("created MAS must contain exactly the requested MCP server")
    server, requested = servers[0], request["mcp_servers"][0]
    if not _valid_id(server.get("id")) or any(server.get(key) != value for key, value in requested.items()):
        raise ProvisioningError("created MCP server differs from the owned creation request")
    retained = receipt["identity_map"].get("noa-mcp")
    if retained is not None and retained != server["id"]:
        raise ProvisioningError("registered MCP server ID changed from the receipt")
    return server["id"]


def _local_agents(adapter):
    return LOCAL_AGENTS


def _agents(adapter):
    return (*_local_agents(adapter), ("noa-llm", None, "NOA model gateway"))


def _workload_ref(receipt, service):
    name = names.deployment(service, {"DEMO_CONTAINER_PREFIX": receipt["deployment_prefix"]})
    return f"kubernetes:{receipt['scope']}/Deployment:{name}"


def _artifacts(receipt, ce_template):
    mapping = receipt["identity_map"]
    identity = {"workspace": "default", "mas_id": receipt["mas_id"], "workloads": [
        {"workload_ref": _workload_ref(receipt, service), "kind": "agent", "agent_id": mapping[alias]}
        for alias, service, _ in _local_agents(receipt.get("adapter", "envoy"))
    ], "external_destinations": [{"setting": "AI_GATEWAY_BASE_URL", "agent_id": mapping["noa-llm"]}]}
    identity["workloads"].append({"workload_ref": _workload_ref(receipt, "noa-mcp"),
                                  "kind": "mcp_server", "mcp_server_id": mapping["noa-mcp"]})
    return {"identities.json": _json_bytes(identity), "ce-config.json": _json_bytes(render_demo_ce(ce_template, mapping | {"noa-planner": mapping["noa-moderator"]}, "envoy")),
            "mas-id": (receipt["mas_id"] + "\n").encode("utf-8")}


def _load_receipt(path, platform, scope, management_origin, input_hash):
    try:
        receipt = json.loads(path.read_text(encoding="utf-8"))
        if not isinstance(receipt, dict) or receipt.get("version") != 2 or "adapter" in receipt or receipt.get("platform") != platform or receipt.get("scope") != scope or \
                receipt.get("management_origin") != management_origin or receipt.get("input_hash") != input_hash:
            raise ValueError()
        if receipt.get("state") not in ("creation_pending", "created", "complete") or not _valid_id(receipt.get("workspace_id")):
            raise ValueError()
        names.prefix({"DEMO_CONTAINER_PREFIX": receipt["deployment_prefix"]})
        uuid.UUID(receipt["operation_id"])
        mapping = receipt["identity_map"]
        agents = _agents(receipt.get("adapter", "envoy"))
        agent_ids = [mapping[alias] for alias, _, _ in agents]
        if len(set(agent_ids)) != len(agents) or any(uuid.UUID(agent_id).version != 4 for agent_id in agent_ids):
            raise ValueError()
        request = receipt["request"]
        if request["agents"] != [{"agent_id": mapping[alias], "name": name} for alias, _, name in agents] or \
                len(request["mcp_servers"]) != 1 or not _valid_id(request["mcp_servers"][0]["name"]):
            raise ValueError()
        if receipt["state"] != "creation_pending" and not _valid_id(receipt.get("mas_id")):
            raise ValueError()
        return receipt
    except (OSError, ValueError, KeyError, TypeError, AttributeError):
        raise ProvisioningError("existing provisioning receipt is invalid or belongs to different inputs") from None


def _input_hash(config, ce_template, cfn_name, adapter):
    inputs = {"config": config, "ce_template": ce_template, "cfn_name": cfn_name}
    return _digest(_json_bytes(inputs))


def validate_local_artifacts(config, namespace, output, *, cfn_name, adapter,
                             ce_template_path, management_origin):
    """Read-only proof of this scoped operation's exact published local artifacts."""
    try:
        template = json.loads(Path(ce_template_path).read_text(encoding="utf-8"))
        directory = Path(output)
        receipt = _load_receipt(directory / RECEIPT_NAME, 'kubernetes', namespace,
                                management_origin, _input_hash(config, template, cfn_name, adapter))
        if receipt['state'] not in ('created', 'complete') or receipt.get('workspace') != 'default':
            raise ValueError()
        artifacts = _artifacts(receipt, template)
        if (receipt.get('artifact_hashes') != {name: _digest(raw) for name, raw in artifacts.items()}
                or any((directory / name).read_bytes() != raw for name, raw in artifacts.items())):
            raise ValueError()
        return json.loads(artifacts['identities.json'])
    except (OSError, ValueError, KeyError, TypeError, AttributeError):
        raise ProvisioningError('local canonical artifacts do not match the owned provisioning receipt') from None


def provision(management, config, namespace, output, timeout=90, cfn_name="", defer_ce_association=False, adapter="envoy",
              *, recover_mas_id=None, ce_template_path=None, management_origin=None):
    """Create once or verify/resume the recorded MAS; return its canonical ID.

    Output is local, authoritative deployment input. Registration itself is not
    proof of runtime caller trust, route coverage or enforcement activation.
    """
    platform, scope = 'kubernetes', namespace
    if not isinstance(scope, str) or len(scope) > 63 or not re.fullmatch(r'[a-z0-9](?:[-a-z0-9]*[a-z0-9])?', scope):
        raise ProvisioningError('namespace must be an exact Kubernetes namespace')
    if recover_mas_id is not None and not _valid_id(recover_mas_id):
        raise ProvisioningError("recovery requires an exact canonical MAS ID")
    if not isinstance(timeout, (int, float)) or not math.isfinite(timeout) or timeout < 0:
        raise ProvisioningError("timeout must be finite and nonnegative")
    if not isinstance(config, dict) or config.get("workspace") != "default" or set(config) - {"deployment_prefix"} != set(bootstrap.REQUIRED) or any(not _valid_id(config.get(key)) for key in bootstrap.REQUIRED):
        raise ProvisioningError("bootstrap configuration is incomplete")
    if adapter not in ("envoy", "shadi", "openshell"):
        raise ProvisioningError("adapter must be envoy, shadi or openshell")
    deployment_prefix = names.prefix({"DEMO_CONTAINER_PREFIX": config.get("deployment_prefix", "ioc-scale-demo-noa")})
    agents = _agents(adapter)
    management_url = management.base.rstrip("/")
    url = urlsplit(management_url)
    if url.scheme not in ("http", "https") or not url.hostname or url.username or url.password or url.query or url.fragment:
        raise ProvisioningError("management URL must be HTTP(S) without credentials, query or fragment")
    if management_origin is None:
        management_origin = management_url
    elif not _valid_id(management_origin) or any(c.isspace() for c in management_origin):
        raise ProvisioningError("management origin must be an exact stable platform reference")
    ce_template = json.loads(Path(ce_template_path or DEMO / "helm/files" / "provision-policy.json").read_text(encoding="utf-8"))
    input_hash = _input_hash(config, ce_template, cfn_name, adapter)
    output = Path(output)
    output.mkdir(parents=True, exist_ok=True)
    with (output / ".provision.lock").open("a+b") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ProvisioningError("another provisioner owns this output directory") from None
        receipt_path = output / RECEIPT_NAME
        receipt = None
        if receipt_path.exists():
            receipt = _load_receipt(receipt_path, platform, scope, management_origin, input_hash)
            if recover_mas_id is not None:
                if receipt["state"] != "creation_pending" or receipt.get("mas_id"):
                    raise ProvisioningError("exact-ID recovery requires a pending creation receipt without an ID")
                receipt["mas_id"] = recover_mas_id
            if receipt["state"] == "creation_pending" and not receipt.get("mas_id"):
                raise ProvisioningError("MAS creation outcome is unknown; pass --recover-mas-id with the exact owned MAS ID")
        elif recover_mas_id is not None:
            raise ProvisioningError("exact-ID recovery requires an existing pending provisioning receipt")
        elif any((output / name).exists() for name in ARTIFACT_NAMES):
            raise ProvisioningError("existing output has no ownership receipt; refusing to create a duplicate MAS")
        deadline = time.monotonic() + timeout
        workspace_id, _ = _retry_safe(lambda: bootstrap.bind_workspace(management, config, cfn_name), deadline, "workspace binding")
        if receipt and receipt["workspace_id"] != workspace_id:
            raise ProvisioningError("workspace no longer matches the recorded provisioning operation")
        collection = f"/api/workspaces/{quote(workspace_id, safe='')}/multi-agentic-systems"
        if receipt is None:
            operation_id = str(uuid.uuid4())
            mapping = {alias: str(uuid.uuid4()) for alias, _, _ in agents}
            request = {"name": f"{config['mas_name']}-{operation_id}", "description": config["mas_description"],
                       "agents": [{"agent_id": mapping[alias], "name": name} for alias, _, name in agents],
                       "mcp_servers": [{"name": f"NOA MCP tool server {operation_id}", "transport": "streamable-http",
                                        "config": {"url": "http://noa-mcp:8001/mcp"}}]}
            receipt = {"version": 2, "state": "creation_pending", "operation_id": operation_id, "platform": platform, "scope": scope,
                       "management_origin": management_origin, "input_hash": input_hash, "workspace_id": workspace_id,
                       "workspace": "default", "request": request, "identity_map": mapping,
                       "deployment_prefix": deployment_prefix}
            _atomic_write(receipt_path, _json_bytes(receipt))
            try:
                created = management.call(collection, "POST", request)
            except bootstrap.Pending:
                raise ProvisioningError("MAS creation outcome is unknown; recover the exact MAS ID from the recorded operation") from None
            if not isinstance(created, dict) or not _valid_id(created.get("id")):
                raise ProvisioningError("MAS creation outcome is unknown because its response omitted the canonical ID")
            receipt.update(mas_id=created["id"], state="created")
            # The ID is durable before validating the rest of the server response.
            _atomic_write(receipt_path, _json_bytes(receipt))
            if created.get("name") != request["name"]:
                raise ProvisioningError("created MAS name does not match the recorded request")
        try:
            detail = management.call(collection + "/" + quote(receipt["mas_id"], safe=""))
        except bootstrap.Pending:
            raise ProvisioningError("created MAS detail unavailable; retry using the recorded exact ID") from None
        receipt["identity_map"]["noa-mcp"] = _verify_owned_records(detail, receipt)
        artifacts = _artifacts(receipt, ce_template)
        hashes = {name: _digest(raw) for name, raw in artifacts.items()}
        if receipt["state"] == "complete":
            if receipt.get("artifact_hashes") != hashes or any(not (output / name).is_file() or
                    (output / name).read_bytes() != raw for name, raw in artifacts.items()):
                raise ProvisioningError("completed provisioning artifacts changed; refusing to silently replace authoritative identity")
        else:
            if receipt.get("artifact_hashes") is not None and (receipt["artifact_hashes"] != hashes or any(
                    (output / name).exists() and (output / name).read_bytes() != raw for name, raw in artifacts.items())):
                raise ProvisioningError("provisioning artifacts changed; refusing to replace authoritative identity")
            receipt.update(state="created", artifact_hashes=hashes)
            _atomic_write(receipt_path, _json_bytes(receipt))
            for name, raw in artifacts.items():
                _atomic_write(output / name, raw)
        if defer_ce_association:
            return receipt["mas_id"]
        _retry_safe(lambda: bootstrap.associate_ce(management, workspace_id, receipt["mas_id"], config), deadline, "CE association")
        if receipt["state"] != "complete":
            receipt["state"] = "complete"
            _atomic_write(receipt_path, _json_bytes(receipt))
        return receipt["mas_id"]


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--adapter", choices=("envoy", "shadi", "openshell"), default="envoy")
    parser.add_argument("--mgmt", default=os.getenv("DEMO_MGMT_URL", "http://localhost:9000"))
    parser.add_argument("--config", required=True)
    parser.add_argument("--ce-template", type=Path)
    parser.add_argument("--cfn-name", default=os.getenv("CFN_NAME", ""))
    parser.add_argument("--management-origin")
    parser.add_argument("--namespace", required=True)
    parser.add_argument("--recover-mas-id", help="recover only the exact MAS created by an existing pending receipt")
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--timeout", type=float, default=90)
    parser.add_argument("--defer-ce-association", action="store_true",
                        help="write verified deployment inputs before CE startup; rerun without this flag to associate")
    args = parser.parse_args(argv)
    try:
        config = bootstrap.load_config(args.config)
        print(provision(bootstrap.Management(args.mgmt), config, args.namespace, args.output,
                        args.timeout, args.cfn_name, args.defer_ce_association, args.adapter,
                        recover_mas_id=args.recover_mas_id, ce_template_path=args.ce_template,
                        management_origin=args.management_origin))
    except (ProvisioningError, OSError, ValueError) as error:
        print(f"demo provisioning failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
