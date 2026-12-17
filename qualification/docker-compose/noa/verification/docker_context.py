# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Select a single native demo container within its explicit Compose project."""
import json
import os
import re
import subprocess

from deployment_identity import SERVICES, load_deployment_identity


def container_for_service(service):
    project = os.getenv("COMPOSE_PROJECT_NAME", "")
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]*", project) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", service):
        raise ValueError("verification requires an exact COMPOSE_PROJECT_NAME and native service")
    observed = subprocess.check_output([
        "docker", "ps", "--filter", "label=com.docker.compose.project=" + project,
        "--filter", "label=com.docker.compose.service=" + service,
        "--filter", "label=com.docker.compose.oneoff=False", "--format", "{{.ID}}"], text=True).splitlines()
    if not observed and os.getenv("NOA_ADAPTER", "envoy") == "envoy" and service in SERVICES.values():
        identity = load_deployment_identity("envoy", project=project)
        alias = next(alias for alias, native in SERVICES.items() if native == service)
        expected, _ = identity.route(alias, alias)
        key = "MCP_SERVER_ID" if alias == "noa-mcp" else "AGENT_ID"
        candidates = subprocess.check_output([
            "docker", "ps", "--filter", "label=com.docker.compose.project=" + project,
            "--filter", "label=com.docker.compose.oneoff=False", "--format", "{{.ID}}"], text=True).splitlines()
        for candidate in candidates:
            values = json.loads(subprocess.check_output([
                "docker", "inspect", "--format", "{{json .Config.Env}}", candidate], text=True))
            if ("MAS_ID=" + identity.mas_id in values and "WORKSPACE=default" in values
                    and key + "=" + expected in values):
                observed.append(candidate)
    if len(observed) != 1 or not observed[0].strip():
        raise ValueError(f"verification requires exactly one running {service} in its Compose project")
    return observed[0]
