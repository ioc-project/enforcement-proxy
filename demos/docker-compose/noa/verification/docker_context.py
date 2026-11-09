# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Select a single native demo container within its explicit Compose project."""
import os
import re
import subprocess


def container_for_service(service):
    project = os.getenv("COMPOSE_PROJECT_NAME", "")
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]*", project) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", service):
        raise ValueError("verification requires an exact COMPOSE_PROJECT_NAME and native service")
    observed = subprocess.check_output([
        "docker", "ps", "--filter", "label=com.docker.compose.project=" + project,
        "--filter", "label=com.docker.compose.service=" + service,
        "--filter", "label=com.docker.compose.oneoff=False", "--format", "{{.ID}}"], text=True).splitlines()
    if len(observed) != 1 or not observed[0].strip():
        raise ValueError(f"verification requires exactly one running {service} in its Compose project")
    return observed[0]
