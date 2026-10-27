#!/usr/bin/env python3
"""Bridge resolved image references to Helm values and read images from our rendered containers.

Helm merges user YAML. Only its canonical container name/image lines are read here, so deployment
helpers need Python's standard library rather than a second YAML parser with different merge rules.
"""
import json
import os
import re
import sys

IMAGE_KEYS = {"mediationCore": "MEDIATION_CORE_IMAGE", "frontend": "FRONTEND_IMAGE",
              "sidecar": "SIDECAR_IMAGE", "wasm": "TRACEPARENT_WASM_IMAGE", "shadi": "SHADI_VERIFIER_IMAGE",
              "operator": "OPERATOR_IMAGE", "mcpGuard": "MCP_GUARD_IMAGE"}
CONTAINERS = {"mediation-core": "mediationCore", "frontend": "frontend", "install-sidecar": "sidecar",
              "install-wasm": "wasm", "shadi-verifier": "shadi", "operator": "operator", "mcp-ingress-guard": "mcpGuard"}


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
                # Its chart name belongs to the Helm release, independently of the
                # runtime fullnameOverride (and may be truncated by its helper).
                component = None
                continue
            suffix = {"mediationCore": "-mediation-core", "frontend": "-frontend", "shadi": "-shadi",
                      "sidecar": "-proxy", "wasm": "-proxy", "mcpGuard": "-proxy"}[component]
            if not deployment_name.endswith(suffix):
                raise ValueError("unexpected enforcement Deployment name: " + deployment_name)
            candidate = deployment_name[:-len(suffix)]
            if fullname and fullname != candidate:
                raise ValueError("conflicting enforcement release names")
            fullname = candidate
            component = None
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
