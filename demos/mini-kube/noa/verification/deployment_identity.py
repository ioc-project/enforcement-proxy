# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Expected native Kubernetes audit identities from the owner's local deployment artifact."""
import json
import importlib.util
import os
import re
import unicodedata
import yaml
from pathlib import Path


DEMO_ROOT = Path(__file__).resolve().parents[1]
_naming_spec = importlib.util.spec_from_file_location("noa_physical_names", DEMO_ROOT / "runtime/names.py")
naming = importlib.util.module_from_spec(_naming_spec)
_naming_spec.loader.exec_module(naming)
SERVICES = {
    "noa-caller": "noa",
    "noa-moderator": "noa-moderator",
    "noa-schedule-agent": "noa-schedule-agent",
    "noa-itinerary-agent": "noa-itinerary-agent",
    "noa-concierge-agent": "noa-concierge-agent",
    "noa-mcp": "noa-mcp",
}


class DeploymentIdentity:
    def __init__(self, mas_id, aliases):
        self.mas_id = mas_id
        self._aliases = dict(aliases)

    def route(self, source, destination):
        return self._aliases[source], self._aliases[destination]

    def matches(self, record, source, destination):
        return (record.get("masId") == self.mas_id
                and (record.get("sourceAgentId"), record.get("destinationAgentId")) == self.route(source, destination))


def _identifier(value):
    if not isinstance(value, str) or not value or value != value.strip() or any(unicodedata.category(c) == "Cc" for c in value):
        raise ValueError("authoritative identity contains an invalid canonical ID")
    return value


def load_deployment_identity(adapter, path=None, *, namespace='ioc-noa-demo'):
    """Require exact native workload references; never infer CFN associations."""
    if adapter not in ('envoy', 'openshell'):
        raise ValueError('adapter must be envoy or openshell')
    path = path or os.getenv('DEMO_IDENTITY_FILE') or os.getenv('ADAPTER_IDENTITY_CONFIG')
    if not path or not Path(path).is_absolute():
        raise ValueError('an absolute canonical owner identity artifact is required')
    if not isinstance(namespace, str) or len(namespace) > 63 or not re.fullmatch(r'[a-z0-9](?:[-a-z0-9]*[a-z0-9])?', namespace):
        raise ValueError('an exact Kubernetes namespace is required')
    prefix = f'kubernetes:{namespace}/Deployment:'
    with Path(path).open("rb") as source:
        raw = source.read(1024 * 1024 + 1)
    if len(raw) > 1024 * 1024:
        raise ValueError("authoritative identity exceeds 1 MiB")
    class StrictIdentityLoader(yaml.SafeLoader):
        def construct_mapping(self, node, deep=False):
            if not isinstance(node, yaml.MappingNode):
                raise ValueError("identity requires objects")
            result = {}
            for key_node, value_node in node.value:
                key = self.construct_object(key_node, deep=deep)
                if not isinstance(key, str) or key in result:
                    raise ValueError("identity has invalid or duplicate fields")
                result[key] = self.construct_object(value_node, deep=deep)
            return result
    try:
        config = yaml.load(raw, Loader=StrictIdentityLoader)
    except (yaml.YAMLError, ValueError, UnicodeError, TypeError):
        raise ValueError("authoritative identity must contain one strict YAML or JSON object") from None
    if not isinstance(config, dict) or set(config) - {"workspace", "mas_id", "workloads", "external_destinations"} or config.get("workspace", "default") != "default":
        raise ValueError("authoritative identity must select default workspace")
    mas_id = _identifier(config.get("mas_id"))
    workloads = config.get("workloads")
    external = config.get("external_destinations")
    if not isinstance(workloads, list) or not isinstance(external, list):
        raise ValueError("authoritative identity requires workloads and external destinations")
    aliases = {}
    services = dict(SERVICES)
    if len(workloads) != len(services) or len(external) != 1:
        raise ValueError("authoritative demo identity must contain exactly the adopted workloads and provider")
    for alias, service in services.items():
        reference = prefix + naming.deployment(service)
        matches = [item for item in workloads if isinstance(item, dict) and item.get("workload_ref") == reference]
        if len(matches) != 1:
            raise ValueError(f"authoritative identity requires exactly one {reference}")
        item = matches[0]
        kind, field, opposite = ("mcp_server", "mcp_server_id", "agent_id") if alias == "noa-mcp" else ("agent", "agent_id", "mcp_server_id")
        if item.get("kind") != kind or set(item) != {"workload_ref", "kind", field}:
            raise ValueError(f"authoritative identity has wrong kind for {reference}")
        aliases[alias] = _identifier(item.get(field))
    providers = [item for item in external if isinstance(item, dict) and item.get("setting") == "AI_GATEWAY_BASE_URL"]
    if len(providers) != 1 or set(providers[0]) != {"setting", "agent_id"}:
        raise ValueError("authoritative identity requires exactly one AI_GATEWAY_BASE_URL destination")
    if providers:
        aliases["noa-llm"] = _identifier(providers[0].get("agent_id"))
    if len(set(value for alias, value in aliases.items() if alias != "noa-mcp")) != len(aliases) - 1:
        raise ValueError("authoritative identity reuses a canonical ID across distinct demo roles")
    aliases["noa-planner"] = aliases["noa-moderator"]
    return DeploymentIdentity(mas_id, aliases)


def load_envoy_identity(path=None, *, namespace='ioc-noa-demo'):
    return load_deployment_identity('envoy', path, namespace=namespace)
