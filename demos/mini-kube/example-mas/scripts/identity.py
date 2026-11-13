# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Owner-declared canonical Kubernetes identities; never resolve CFN names or URLs."""

import json
from copy import deepcopy
from pathlib import Path
import unicodedata
import yaml

NAMESPACE = "ioc-example-mas-demo"
PREFIX = "ioc-scale-demo-example-mas"
ROLES = {"coordinator": "agent", "worker": "agent", "mcp": "mcp_server"}


class _IdentityLoader(yaml.SafeLoader):
    pass


def _mapping(loader, node, deep=False):
    result = {}
    for key_node, value_node in node.value:
        key = loader.construct_object(key_node, deep=deep)
        if key in result:
            raise ValueError("duplicate identity key")
        result[key] = loader.construct_object(value_node, deep=deep)
    return result


_IdentityLoader.add_constructor(
    yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, _mapping
)


def _identifier(value):
    return (
        isinstance(value, str)
        and bool(value)
        and value == value.strip()
        and "${" not in value
        and not any(unicodedata.category(c) == "Cc" for c in value)
    )


def validate(result):
    """Require exactly two distinct agent IDs and one typed MCP ID on fixed owners."""
    if (
        not isinstance(result, dict)
        or set(result) != {"workspace", "mas_id", "workloads"}
        or result["workspace"] != "default"
        or not _identifier(result["mas_id"])
        or not isinstance(result["workloads"], list)
        or len(result["workloads"]) != 3
    ):
        raise ValueError("complete default-workspace canonical identity is required")
    expected = {
        f"kubernetes:{NAMESPACE}/Deployment:{PREFIX}-{role}": kind
        for role, kind in ROLES.items()
    }
    refs, typed_ids = set(), set()
    for member in result["workloads"]:
        if not isinstance(member, dict):
            raise ValueError("invalid canonical workload")
        kind = member.get("kind")
        key = "agent_id" if kind == "agent" else "mcp_server_id"
        ref = member.get("workload_ref")
        if (
            set(member) != {"workload_ref", "kind", key}
            or not isinstance(ref, str)
            or expected.get(ref) != kind
            or ref in refs
            or not _identifier(member.get(key))
            or (kind, member[key]) in typed_ids
        ):
            raise ValueError(
                "canonical workloads must declare each exact owner and resource kind once"
            )
        refs.add(ref)
        typed_ids.add((kind, member[key]))
    return result


def load(path):
    """Read supplied YAML/JSON unchanged, rejecting aliases, duplicate keys and extras."""
    try:
        path = Path(path)
        if not path.is_absolute():
            raise ValueError()
        with path.open("rb") as source:
            raw = source.read(1024 * 1024 + 1)
        if len(raw) > 1024 * 1024:
            raise ValueError()
        return validate(yaml.load(raw, Loader=_IdentityLoader))
    except (OSError, ValueError, TypeError, yaml.YAMLError):
        raise ValueError(
            "owner identity file must contain the complete exact Kubernetes canonical identity"
        ) from None


def entry(ids, adapter):
    if adapter not in ("envoy", "shadi", "openshell"):
        raise ValueError("Kubernetes example adapter must be envoy, shadi or openshell")
    return {
        "namespace": NAMESPACE,
        "adapter": adapter,
        "identity": json.dumps(validate(ids), sort_keys=True),
    }


def policy(raw, ids):
    """Render CE role selectors using exact typed owner IDs, independent of adapter."""
    validate(ids)
    roles = {
        role: next(
            member["agent_id" if kind == "agent" else "mcp_server_id"]
            for member in ids["workloads"]
            if member["workload_ref"]
            == f"kubernetes:{NAMESPACE}/Deployment:{PREFIX}-{role}"
        )
        for role, kind in ROLES.items()
    }
    result = json.loads(raw)
    if not isinstance(result, dict):
        raise ValueError("CE policy must be an object")
    for table in ("rules", "content_rules"):
        if not isinstance(result.get(table, []), list):
            raise ValueError("CE rule table must be an array")
        for rule in result.get(table, []):
            if not isinstance(rule, dict):
                raise ValueError("CE rule must be an object")
            for field in ("sources", "destinations"):
                if field not in rule:
                    continue
                if (
                    not isinstance(rule[field], list)
                    or not rule[field]
                    or any(
                        not isinstance(role, str) or role not in roles
                        for role in rule[field]
                    )
                ):
                    raise ValueError("CE selectors must name explicit example roles")
                rule[field] = [roles[role] for role in rule[field]]
    return json.dumps(result, sort_keys=True)


def projection(supplied, adapter, env=None):
    """All three adapters select the same complete owner declarations."""
    entry(supplied, adapter)
    return deepcopy(supplied)
