# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Native application facts; the public operator owns identities and transport.

configure returns a new complete values mapping. The caller supplies canonical
images (including the qualified mcp-guard digest), platform values, and activation
state. No application objects enter the platform's generic workloads collection.
"""

from copy import deepcopy
import re

ROLES = ("coordinator", "worker", "mcp")
IMAGE = "ioc-example-mas-minikube:dev"


def listener_probe(address):
    return f"""import os
from pathlib import Path
proc = Path('/proc')
assert (proc / '1').stat().st_uid == os.geteuid()
listeners = set()
for row in (proc / 'net/tcp').read_text().splitlines()[1:]:
    fields = row.split()
    if len(fields) >= 10 and fields[1] == {address!r} and fields[3] == '0A' and int(fields[7]) == os.geteuid():
        listeners.add('socket:[' + fields[9] + ']')
owned = set()
for fd in (proc / '1/fd').iterdir():
    try:
        owned.add(os.readlink(fd))
    except OSError:
        pass
assert listeners & owned, 'Expected listening socket owned by the application process'
"""


def configure(values, env, images=None, activate=False):
    result = deepcopy(values)
    adapter = env.get("DEMO_ADAPTER", result.get("adapter", "envoy"))
    if adapter not in ("envoy", "shadi", "openshell"):
        raise ValueError("the native application supports envoy, shadi or openshell")
    result["adapter"] = adapter
    resolved = result.setdefault("images", {})
    resolved.update(images or {})
    resolved.setdefault("example-mas", env.get("EXAMPLE_IMAGE", IMAGE))
    guard = resolved.get("mcp-guard", "")
    if (
        adapter == "envoy"
        and activate
        and not re.fullmatch(r".+@sha256:[0-9a-f]{64}", guard)
    ):
        raise ValueError(
            "active Envoy MCP requires the release-qualified immutable mcp-guard image"
        )
    result["application"] = {}
    for role in ROLES:
        uid = 10001
        security = {
            "runAsUser": uid,
            "runAsGroup": uid,
            "runAsNonRoot": True,
            "allowPrivilegeEscalation": False,
            "readOnlyRootFilesystem": True,
            "capabilities": {"drop": ["ALL"]},
        }
        facts = {
            "EXAMPLE_ROLE": role,
            "EXAMPLE_TRANSPORT": "slim" if adapter == "shadi" else "http",
            "OTLP_HTTP_ENDPOINT": "http://otel-collector:4318",
        }
        port = 8001 if role == "mcp" else 8000
        ingress = 8002 if role == "mcp" and adapter == "envoy" else port
        if role == "coordinator" and adapter == "shadi":
            ingress = 18080
        if role == "coordinator":
            facts["A2A_HTTP_URLS"] = (
                '{"worker":"http://worker:8000'
                + ("/message:send" if adapter == "shadi" else "")
                + '"}'
            )
        elif role == "worker":
            facts["MCP_SERVER_URL"] = "http://mcp:8001/mcp"
        else:
            facts.update(MCP_SERVER_HOST="127.0.0.1", MCP_SERVER_PORT="8001")
            if adapter == "envoy":
                facts["MCP_INGRESS_PORT"] = "8002"
        if adapter == "shadi":
            if role != "mcp":
                facts["SHADI_HOST_SERVICE"] = role + "-host"
            if role == "coordinator":
                facts["SHADI_PUBLIC_INGRESS_PORT"] = "8000"
            elif role == "worker":
                facts.update(
                    SHADI_MCP_HOST_SERVICE="worker-mcp",
                    SHADI_MCP_TOOLS='["normalize_text"]',
                )
            else:
                facts["SHADI_MCP_HOST_SERVICE"] = "mcp-host"
        check = (
            "import urllib.request; urllib.request.urlopen('http://127.0.0.1:"
            + str(port)
            + "/ready',timeout=2)"
        )
        if adapter in ("envoy", "shadi"):
            # Uvicorn opens the listener after completing the application lifespan.
            # Check its socket without opening a connection from the protected UID.
            address = "0100007F" if role == "mcp" else "00000000"
            check = listener_probe(f"{address}:{port:04X}")
        probe = {
            "exec": {"command": ["python", "-c", check]},
            "periodSeconds": 3,
            "timeoutSeconds": 3,
        }
        liveness = dict(deepcopy(probe), initialDelaySeconds=30)
        if adapter == "shadi":
            # Receiver and telemetry sidecars initialize alongside Python. Allow
            # the listener check to complete under contention on small nodes.
            probe.update(periodSeconds=5, timeoutSeconds=8)
            liveness.update(periodSeconds=10, timeoutSeconds=8, failureThreshold=6)
        container = {
            "name": "app",
            "image": resolved["example-mas"],
            "imagePullPolicy": "IfNotPresent",
            "env": [{"name": key, "value": value} for key, value in facts.items()],
            "ports": [{"name": "http", "containerPort": port if adapter == "shadi" else ingress}],
            "securityContext": security,
            "volumeMounts": [{"name": "tmp", "mountPath": "/tmp"}],
            "startupProbe": dict(deepcopy(probe), failureThreshold=60),
            "readinessProbe": deepcopy(probe),
            "livenessProbe": liveness,
            "resources": {
                "requests": {"cpu": "50m", "memory": "128Mi"},
                "limits": {"cpu": "1", "memory": "512Mi"},
            },
        }
        pod = {
            "serviceAccountName": role,
            "automountServiceAccountToken": False,
            "securityContext": {
                "runAsNonRoot": True,
                "runAsUser": uid,
                "runAsGroup": uid,
                "fsGroup": 65532 if adapter == "shadi" else uid,
            },
            "containers": [container],
            "volumes": [{"name": "tmp", "emptyDir": {}}],
        }
        if adapter == "envoy" and role == "mcp":
            pod["initContainers"] = [
                {
                    "name": "mcp-ingress-guard",
                    "image": guard or "ioc-mcp-ingress-guard:dev",
                    "imagePullPolicy": "IfNotPresent",
                    "securityContext": {
                        "runAsUser": 0,
                        "runAsNonRoot": False,
                        "allowPrivilegeEscalation": False,
                        "capabilities": {"drop": ["ALL"], "add": ["NET_ADMIN", "BPF"]},
                        "seccompProfile": {"type": "Unconfined"},
                        "appArmorProfile": {"type": "Unconfined"},
                    },
                    "resources": {
                        "requests": {"cpu": "10m", "memory": "16Mi"},
                        "limits": {"cpu": "1", "memory": "64Mi"},
                    },
                }
            ]
        annotations = {}
        if adapter == "shadi":
            annotations["sidecar.istio.io/inject"] = "false"
        elif adapter == "envoy" and role == "coordinator":
            annotations["ioc.cisco.com/public-ingress"] = '[{"method":"POST","path":"/ask","port":8000}]'
        result["application"][role] = {
            "replicas": 1 if activate else 0,
            "podSpec": pod,
            "podAnnotations": annotations,
            "servicePorts": [{"name": "http", "port": port, "targetPort": ingress}],
        }
    if adapter == "openshell":
        for role, workload in result["application"].items():
            workload["replicas"] = 0
            workload["deploymentAnnotations"] = {
                "ioc.cisco.com/openshell-replicas": "1"
            }
            workload["podAnnotations"] = {"sidecar.istio.io/inject": "false"}
            pod = workload["podSpec"]
            for key in (
                "volumes",
                "securityContext",
                "initContainers",
                "serviceAccountName",
                "enableServiceLinks",
            ):
                pod.pop(key, None)
            pod["automountServiceAccountToken"] = False
            pod["serviceAccountName"] = pod["serviceAccount"] = "default"
            app = pod["containers"][0]
            app["command"] = ["/usr/local/bin/python", "-m", "example_mas"]
            for key in (
                "resources",
                "securityContext",
                "volumeMounts",
                "livenessProbe",
                "startupProbe",
            ):
                app.pop(key, None)
            app["readinessProbe"] = {"exec": app["readinessProbe"]["exec"]}
            facts = {entry["name"]: entry for entry in app["env"]}
            # Native user processes start in /sandbox, independently of image WORKDIR.
            for key, value in {
                "PYTHONPATH": "/app",
                "PATH": "/usr/local/bin:/usr/bin:/bin",
            }.items():
                facts[key] = {"name": key, "value": value}
            facts["HTTP_CA_FILE"] = {
                "name": "HTTP_CA_FILE",
                "value": "/run/openshell-supervisor-ca/material/ca-bundle.crt",
            }
            facts["OTLP_HTTP_ENDPOINT"][
                "value"
            ] = "http://otel-collector.ioc-example-mas-demo.svc.cluster.local:4318"
            if role == "mcp":
                facts["MCP_SERVER_HOST"]["value"] = "0.0.0.0"
            app["env"] = list(facts.values())
    return result
