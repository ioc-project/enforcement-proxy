#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Bridge resolved image references to Helm values and read rendered installation images.

Helm merges user YAML. Read its canonical quoted container and protected runtime
image fields so generated SHADi resources are prepared before adoption too.
"""
import json
import os
import re
import sys

IMAGE_KEYS = {"sidecar": "SIDECAR_IMAGE", "wasm": "TRACEPARENT_WASM_IMAGE", "shadi": "SHADI_VERIFIER_IMAGE",
              "operator": "OPERATOR_IMAGE", "mcpGuard": "MCP_GUARD_IMAGE",
              "nodeGuard": "NODE_GUARD_IMAGE", "protectedProxy": "PROTECTED_PROXY_IMAGE"}
CONTAINERS = {"install-sidecar": "sidecar",
              "install-wasm": "wasm", "shadi-verifier": "shadi", "operator": "operator", "mcp-ingress-guard": "mcpGuard"}
RUNTIME_IMAGES = {"SHADI_HOST_IMAGE": "shadiHost", "SHADI_MCP_HOST_IMAGE": "slimMcpHost",
                  "SHADI_VERIFIER_IMAGE": "shadi", "MCP_GUARD_IMAGE": "mcpGuard",
                  "IOC_NODE_GUARD_IMAGE": "nodeGuard", "OPENSHELL_MIDDLEWARE_IMAGE": "openshellMiddleware",
                  "OPENSHELL_CLIENT_IMAGE": "openshellClient", "OPENSHELL_GATEWAY_IMAGE": "openshellGateway",
                  "OPENSHELL_SANDBOX_IMAGE": "openshellSandbox", "OPENSHELL_SUPERVISOR_IMAGE": "openshellSupervisor"}


def values():
    images = {}
    for key, variable in IMAGE_KEYS.items():
        reference = os.environ[variable]
        base, at, digest = reference.partition("@")
        repository, colon, tag = base.rpartition(":")
        if not colon or "/" in tag:
            repository, tag = base, "latest"
        if at:
            tag += "@" + digest
        images[key] = {"repository": repository, "tag": tag, "pullPolicy": "Never"}
    return {"images": {key: image for key, image in images.items() if key != "operator"},
            "operator": {"image": images["operator"]}}


def references(rendered):
    images = {}
    deployments = set()
    deployment_name = None
    fullname = None
    component = None
    deployment = False
    runtime_names = set()
    for line in rendered.splitlines():
        if line == "---":
            deployment = False
            component = None
            deployment_name = None
        if line.startswith("kind: "):
            deployment = line == "kind: Deployment"
        if not deployment:
            continue
        resource_name = re.fullmatch(r"  name: (\S+)\s*", line)
        if resource_name:
            deployment_name = resource_name[1]
        name = re.fullmatch(r"        - name: (\S+)\s*", line)
        if name:
            component = CONTAINERS.get(name[1])
        image = re.fullmatch(r"          image: (.+)\s*", line)
        if image and component:
            if not deployment_name:
                raise ValueError("missing enforcement Deployment name")
            reference = json.loads(image[1])  # ep.image is quoted by every container template.
            if component in images and images[component] != reference:
                raise ValueError("conflicting rendered image for " + component)
            images[component] = reference
            deployments.add("deployment/" + deployment_name)
            if component == "operator":
                runtime_names.add(deployment_name + "-runtime")
                # Its name uses the runtime prefix and may be shortened by the
                # controller helper to leave room for RBAC suffixes.
                component = None
                continue
            suffix = {"shadi": "-shadi",
                      "sidecar": "-proxy", "wasm": "-proxy", "mcpGuard": "-proxy"}[component]
            if deployment_name != suffix.removeprefix("-"):
                if not deployment_name.endswith(suffix):
                    raise ValueError("unexpected enforcement Deployment name: " + deployment_name)
                candidate = deployment_name[:-len(suffix)]
                if fullname and fullname != candidate:
                    raise ValueError("conflicting enforcement release names")
                fullname = candidate
            component = None
    # These exact runtime ConfigMaps belong to the rendered operator Deployments.
    # Other ConfigMaps (including literal identity YAML) cannot select images.
    for document in re.split(r"^---\s*$", rendered, flags=re.MULTILINE):
        if not re.search(r"^kind: ConfigMap\s*$", document, re.MULTILINE):
            continue
        name = re.search(r"^  name: (\S+)\s*$", document, re.MULTILINE)
        if not name or name[1] not in runtime_names:
            continue
        for key, value in re.findall(r"^  (\w+): (\".*\")\s*$", document, re.MULTILINE):
            if key.startswith("OPENSHELL_") and not re.search(r'^  OPENSHELL_CNI_QUALIFIED: "true"\s*$', document, re.MULTILINE):
                continue
            component = RUNTIME_IMAGES.get(key)
            if not component:
                continue
            reference = json.loads(value)
            if not reference:
                continue
            if component in images and images[component] != reference:
                raise ValueError("conflicting rendered image for " + component)
            images[component] = reference
    for document in re.split(r"^---\s*$", rendered, flags=re.MULTILINE):
        if not re.search(r"^kind: DaemonSet\s*$", document, re.MULTILINE):
            continue
        if "app.kubernetes.io/component: ioc-node-guard" not in document:
            continue
        name = re.search(r"^  name: (\S+-node-guard)\s*$", document, re.MULTILINE)
        image = re.search(r'        - name: install\n          image: (".*")', document)
        if not name or not image:
            raise ValueError("missing node guard DaemonSet name or image")
        reference = json.loads(image[1])
        if "nodeGuard" in images and images["nodeGuard"] != reference:
            raise ValueError("conflicting rendered image for nodeGuard")
        images["nodeGuard"] = reference
        deployments.add("daemonset/" + name[1])
    if not images:
        raise ValueError("no enforcement images in the rendered chart")
    images["_deployments"] = sorted(deployments)
    images["_fullname"] = fullname
    return images


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["values"]:
            result = values()
        elif sys.argv[1:] == ["references"]:
            result = references(sys.stdin.read())
        else:
            sys.exit("usage: image_values.py values|references")
        print(json.dumps(result))
    except (KeyError, ValueError) as error:
        sys.exit(str(error))
