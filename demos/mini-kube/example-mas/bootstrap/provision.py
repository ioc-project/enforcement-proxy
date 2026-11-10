#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Explicit, create-once CF onboarding; runtime adapters only consume its IDs."""
import fcntl
import hashlib
import importlib.util
import json
import math
import os
from pathlib import Path
import tempfile
import time
import unicodedata
from urllib.parse import quote, urlsplit
import uuid

_SPEC = importlib.util.spec_from_file_location(
    "example_bootstrap", Path(__file__).with_name("bootstrap.py")
)
bootstrap = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(bootstrap)
PROJECT = "ioc-example-mas-demo"
PREFIX = "ioc-scale-demo-example-mas"
DEFAULT_ORIGIN = (
    "kubernetes:ioc-example-mas/namespace:ioc-example-mas-demo/service:ioc-scale-cf-mgmt-svc:9000"
)
AGENTS = (("coordinator", "Example coordinator"), ("worker", "Example worker"))
ARTIFACTS = ("identities.json", "mas-id")


class ProvisioningError(ValueError):
    """Inputs or a recorded ownership operation cannot safely be adopted."""


def json_bytes(value):
    return (json.dumps(value, indent=2, sort_keys=True, ensure_ascii=False) + "\n").encode()


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def atomic_write(path, raw):
    path = Path(path)
    fd, temporary = tempfile.mkstemp(prefix="." + path.name + ".", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as target:
            os.fchmod(target.fileno(), 0o644)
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
        Path(temporary).unlink(missing_ok=True)


def valid_id(value):
    return (
        isinstance(value, str)
        and bool(value)
        and value == value.strip()
        and "${" not in value
        and not any(unicodedata.category(c) == "Cc" for c in value)
    )


def retry(step, timeout):
    deadline = time.monotonic() + timeout
    while True:
        try:
            return step()
        except bootstrap.Pending as error:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise ProvisioningError(str(error)) from None
            time.sleep(min(2, remaining))


def request_for(config, operation, mapping):
    return {
        "name": config["mas_name"] + "-" + operation,
        "description": config["mas_description"],
        "agents": [{"agent_id": mapping[role], "name": name} for role, name in AGENTS],
        "mcp_servers": [
            {
                "name": "Example MCP " + operation,
                "transport": "streamable-http",
                "config": {"url": "http://ioc-scale-demo-example-mas-mcp:8000/mcp"},
            }
        ],
    }


def verify_records(detail, receipt):
    requested = receipt["request"]
    if (
        not isinstance(detail, dict)
        or detail.get("id") != receipt["mas_id"]
        or detail.get("name") != requested["name"]
    ):
        raise ProvisioningError("Created MAS does not match its exact recorded ID and name")
    agents = detail.get("agents")
    if (
        not isinstance(agents, list)
        or len(agents) != len(AGENTS)
        or any(
            not isinstance(a, dict)
            or not valid_id(a.get("agent_id"))
            or not valid_id(a.get("name"))
            for a in agents
        )
    ):
        raise ProvisioningError("Created MAS must retain exactly two requested agents")
    if sorted((a.get("agent_id", ""), a.get("name", "")) for a in agents) != sorted(
        (a["agent_id"], a["name"]) for a in requested["agents"]
    ):
        raise ProvisioningError("CF rewrote or changed the requested canonical agent IDs")
    servers = detail.get("mcp_servers")
    if not isinstance(servers, list) or len(servers) != 1 or not isinstance(servers[0], dict):
        raise ProvisioningError("Created MAS must retain exactly one requested MCP server")
    server = servers[0]
    if not valid_id(server.get("id")) or any(
        server.get(k) != v for k, v in requested["mcp_servers"][0].items()
    ):
        raise ProvisioningError("Created MCP server differs from the recorded request")
    if receipt["identity_map"].get("mcp", server["id"]) != server["id"]:
        raise ProvisioningError("Recorded canonical MCP server ID changed")
    return server["id"]


def load_receipt(path, config, origin, input_hash):
    try:
        result = json.loads(path.read_text())
        if (
            not isinstance(result, dict)
            or result.get("version") != 2
            or result.get("platform") != "kubernetes"
            or result.get("scope") != PROJECT
            or result.get("workspace") != "default"
            or result.get("management_origin") != origin
            or result.get("input_hash") != input_hash
        ):
            raise ValueError()
        if result.get("state") not in ("creation_pending", "created", "complete") or not valid_id(
            result.get("workspace_id")
        ):
            raise ValueError()
        if uuid.UUID(result["operation_id"]).version != 4:
            raise ValueError()
        mapping = result["identity_map"]
        ids = [mapping[role] for role, _ in AGENTS]
        if len(set(ids)) != 2 or any(uuid.UUID(value).version != 4 for value in ids):
            raise ValueError()
        if result["request"] != request_for(config, result["operation_id"], mapping):
            raise ValueError()
        if result["state"] != "creation_pending" and not valid_id(result.get("mas_id")):
            raise ValueError()
        return result
    except (OSError, ValueError, KeyError, TypeError, AttributeError):
        raise ProvisioningError(
            "Existing provisioning receipt is invalid or belongs to different inputs"
        ) from None


def identity_document(receipt):
    mapping = receipt["identity_map"]
    return {
        "workspace": "default",
        "mas_id": receipt["mas_id"],
        "workloads": [
            {
                "workload_ref": f"kubernetes:{PROJECT}/Deployment:{PREFIX}-{role}",
                "kind": "agent",
                "agent_id": mapping[role],
            }
            for role, _ in AGENTS
        ]
        + [
            {
                "workload_ref": f"kubernetes:{PROJECT}/Deployment:{PREFIX}-mcp",
                "kind": "mcp_server",
                "mcp_server_id": mapping["mcp"],
            }
        ],
    }


def provision(
    management,
    config,
    output,
    *,
    timeout=90,
    cfn_name="",
    recover_mas_id=None,
    management_origin=DEFAULT_ORIGIN,
):
    """Never retry a creation whose response may have been lost."""
    if not isinstance(timeout, (int, float)) or not math.isfinite(timeout) or timeout < 0:
        raise ProvisioningError("Timeout must be finite and nonnegative")
    if (
        not isinstance(config, dict)
        or set(config) != set(bootstrap.REQUIRED)
        or config.get("workspace") != "default"
        or any(not valid_id(config.get(k)) for k in bootstrap.REQUIRED)
    ):
        raise ProvisioningError("Bootstrap requires the complete default workspace configuration")
    parsed = urlsplit(management.base)
    if (
        parsed.scheme not in ("http", "https")
        or not parsed.hostname
        or parsed.username
        or parsed.password
        or parsed.query
        or parsed.fragment
    ):
        raise ProvisioningError(
            "Management URL must be HTTP(S) without credentials, query or fragment"
        )
    if recover_mas_id is not None and not valid_id(recover_mas_id):
        raise ProvisioningError("Recovery requires an exact canonical MAS ID")
    if (
        not valid_id(management_origin)
        or not management_origin.startswith("kubernetes:")
        or any(c.isspace() for c in management_origin)
    ):
        raise ProvisioningError("Management origin must be a stable Kubernetes platform reference")
    input_hash = digest(json_bytes({"config": config, "cfn_name": cfn_name}))
    output = Path(output)
    output.mkdir(parents=True, exist_ok=True)
    if output.is_symlink():
        raise ProvisioningError("Provisioning output cannot be a symlink")
    receipt_path = output / "provisioning-receipt.json"
    if any(
        (output / name).is_symlink()
        for name in (*ARTIFACTS, "provisioning-receipt.json", ".provision.lock")
    ):
        raise ProvisioningError("Provisioning artifacts cannot be symlinks")
    with (output / ".provision.lock").open("a+b") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ProvisioningError("Another provisioner owns this output directory") from None
        receipt = (
            load_receipt(receipt_path, config, management_origin, input_hash)
            if receipt_path.exists()
            else None
        )
        if receipt:
            if recover_mas_id is not None:
                if receipt["state"] != "creation_pending" or receipt.get("mas_id"):
                    raise ProvisioningError(
                        "Exact-ID recovery requires a pending receipt without a canonical MAS ID"
                    )
                receipt.update(mas_id=recover_mas_id, state="created")
            if receipt["state"] == "creation_pending" and not receipt.get("mas_id"):
                raise ProvisioningError(
                    "MAS creation outcome unknown; supply recover_mas_id with the exact owned MAS ID"
                )
        elif recover_mas_id is not None or any((output / name).exists() for name in ARTIFACTS):
            raise ProvisioningError(
                "Canonical artifacts or recovery require an existing ownership receipt"
            )
        workspace_id, _ = retry(
            lambda: bootstrap.bind_workspace(management, config, cfn_name), timeout
        )
        if receipt and receipt["workspace_id"] != workspace_id:
            raise ProvisioningError("Workspace changed from the recorded provisioning operation")
        collection = "/api/workspaces/" + quote(workspace_id, safe="") + "/multi-agentic-systems"
        if receipt is None:
            operation = str(uuid.uuid4())
            mapping = {role: str(uuid.uuid4()) for role, _ in AGENTS}
            receipt = {
                "version": 2,
                "platform": "kubernetes",
                "scope": PROJECT,
                "workspace": "default",
                "workspace_id": workspace_id,
                "management_origin": management_origin,
                "input_hash": input_hash,
                "operation_id": operation,
                "identity_map": mapping,
                "request": request_for(config, operation, mapping),
                "state": "creation_pending",
            }
            atomic_write(receipt_path, json_bytes(receipt))
            try:
                created = management.call(collection, "POST", receipt["request"])
            except bootstrap.Pending:
                raise ProvisioningError(
                    "MAS creation outcome unknown; recover the exact MAS ID from the saved operation"
                ) from None
            if not isinstance(created, dict) or not valid_id(created.get("id")):
                raise ProvisioningError(
                    "MAS creation outcome unknown: response omitted the canonical ID"
                )
            receipt.update(mas_id=created["id"], state="created")
            atomic_write(receipt_path, json_bytes(receipt))
            if created.get("name") != receipt["request"]["name"]:
                raise ProvisioningError(
                    "Created MAS response name differs from the recorded request"
                )
        detail = retry(
            lambda: management.call(collection + "/" + quote(receipt["mas_id"], safe="")), timeout
        )
        receipt["identity_map"]["mcp"] = verify_records(detail, receipt)
        artifacts = {
            "identities.json": json_bytes(identity_document(receipt)),
            "mas-id": (receipt["mas_id"] + "\n").encode(),
        }
        hashes = {name: digest(raw) for name, raw in artifacts.items()}
        if receipt.get("artifact_hashes") is not None and receipt["artifact_hashes"] != hashes:
            raise ProvisioningError("Canonical artifact hashes changed from the ownership receipt")
        for name, raw in artifacts.items():
            target = output / name
            if (
                target.exists()
                and target.read_bytes() != raw
                or receipt["state"] == "complete"
                and not target.is_file()
            ):
                raise ProvisioningError(
                    "Canonical artifacts changed; refusing to replace authoritative identity"
                )
        receipt.update(artifact_hashes=hashes, state="created")
        atomic_write(receipt_path, json_bytes(receipt))
        for name, raw in artifacts.items():
            if not (output / name).exists():
                atomic_write(output / name, raw)
        receipt["state"] = "complete"
        atomic_write(receipt_path, json_bytes(receipt))
        return output / "identities.json"
