# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Resolve native chart inputs; identity bytes are projected only by the operator."""

from copy import deepcopy
import json
from pathlib import Path
import yaml
import cf_platform
import identity
import settings
import workloads

DEMO = Path(__file__).resolve().parents[1]


def merge(target, patch):
    for key, value in patch.items():
        if isinstance(value, dict) and isinstance(target.get(key), dict):
            merge(target[key], value)
        else:
            target[key] = deepcopy(value)
    return target


def values(
    images=None,
    mas_id="",
    registry=True,
    stack=True,
    env=None,
    activate=True,
    ce_active=False,
):
    env = settings.environment() if env is None else env
    adapter = env.get("DEMO_ADAPTER", "envoy")
    if adapter not in ("envoy", "openshell"):
        raise ValueError("Kubernetes adapter must be envoy or openshell")
    result = settings.expand(
        yaml.safe_load((DEMO / "helm/values.yaml").read_text()), env
    )
    result.update(
        adapter=adapter,
        deploymentPrefix="ioc-scale-demo-example-mas",
        protectedLocal=adapter == "envoy",
    )
    result["registry"]["enabled"] = registry
    result["stack"]["enabled"] = stack
    resolved = settings.images(result["images"], env) | (images or {})
    merge(result, cf_platform.values(images=resolved, env=env))
    result["images"] = resolved
    result["mas"]["id"] = mas_id
    selected = env.get("ADAPTER_IDENTITY_CONFIG")
    ids = identity.load(Path(selected)) if selected and mas_id else None
    if ids and ids["mas_id"] != mas_id:
        raise ValueError("Chart MAS differs from the exact canonical identity input")
    if ids:
        result["configs"]["config.json"] = identity.policy(
            (DEMO / "helm/files/provision-policy.json").read_text(), ids
        )
        result["configs"]["event-rules.yaml"] = json.dumps(
            {
                "rules": [
                    {
                        "rule": "source.service_name == " + json.dumps(mas_id),
                        "callback_url": "http://ioc-scale-cf-demo-ce:18000/events",
                    }
                ]
            }
        )
    else:
        result["configs"]["config.json"] = json.dumps(
            {"rules": [], "content_rules": []}
        )
    result["environment"] = {"CFN_NAME": env.get("CFN_NAME") or "example-mas-minikube"}
    if env.get("SCOPE_POSTGRES_DB"):
        result["environment"]["SCOPE_POSTGRES_DB"] = env["SCOPE_POSTGRES_DB"]
    result["ceEnvironment"] = {
        "CE_EVENT_SERVICE": mas_id or "example-mas",
        "CE_NAME": "example-mas-demo-ce",
        "CE_CONTEXT_WAIT": env.get("CE_CONTEXT_WAIT") or "1s",
    }
    if "SCOPE_API_URL" in env:
        result["ceEnvironment"]["SCOPE_API_URL"] = env["SCOPE_API_URL"]
    if env.get("OXP_API_URL"):
        result["ceEnvironment"]["OXP_API_URL"] = env["OXP_API_URL"]
    result["workloads"]["ioc-scale-cf-demo-ce"]["replicas"] = (
        1 if ids and (activate or ce_active) else 0
    )
    return workloads.configure(
        result,
        env,
        images=resolved,
        activate=bool(ids and ids["workloads"] and activate),
    )
