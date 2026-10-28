"""Bound the HTTP MCP backend to the trusted receiver's network namespace."""
from copy import deepcopy
import yaml

IMAGE = "ioc-mcp-ingress-guard:dev"
SECURITY = {"allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]}}


def protect(values, adapter):
    workloads = values["workloads"]
    applications = {"noa", "noa-moderator", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"}
    for name, workload in workloads.items():
        if name in applications:
            for container in workload["podSpec"]["containers"]:
                container.setdefault("securityContext", {}).update(deepcopy(SECURITY))
    backend = deepcopy(workloads.pop("noa-mcp")["podSpec"]["containers"][0])
    backend.update(name="mcp-backend", image=values["images"]["noa"], securityContext=deepcopy(SECURITY))
    backend.pop("ports", None)
    for entry in backend["env"]:
        if entry["name"] == "MCP_SERVER_HOST":
            entry["value"] = "127.0.0.1"
    probe = {"exec": {"command": ["/app/bin/python", "-c", "import socket; socket.create_connection(('127.0.0.1',8001),timeout=2).close()"]}, "periodSeconds": 3, "failureThreshold": 60}
    backend["readinessProbe"] = deepcopy(probe)
    backend["livenessProbe"] = dict(deepcopy(probe), initialDelaySeconds=30)
    receiver = "envoy" if adapter == "envoy" else "noa-mcp-host"
    pod = workloads[receiver]["podSpec"]
    # The published NOA image owns its runtime UID; do not force the trusted
    # SHADi host UID onto that separate container.
    if adapter == "shadi":
        pod.pop("securityContext", None)
        for container in pod["containers"]:
            container["securityContext"].update(runAsUser=65532, runAsGroup=65532)
        pod["securityContext"] = {"fsGroup": 65532}
    pod["automountServiceAccountToken"] = False
    for container in pod["containers"]:
        container.setdefault("securityContext", {}).update(deepcopy(SECURITY))
    pod["containers"].append(backend)
    guard_image = values["images"].setdefault("mcp-guard", IMAGE)
    pod.setdefault("initContainers", []).insert(0, {
        "name": "mcp-ingress-guard", "image": guard_image, "imagePullPolicy": "IfNotPresent",
        "securityContext": {"runAsUser": 0, "runAsNonRoot": False, "allowPrivilegeEscalation": False,
                            "capabilities": {"drop": ["ALL"], "add": ["NET_ADMIN", "BPF"]},
                            "seccompProfile": {"type": "Unconfined"}, "appArmorProfile": {"type": "Unconfined"}},
        "resources": {"requests": {"cpu": "10m", "memory": "16Mi"}, "limits": {"cpu": "1", "memory": "64Mi"}}})
    if adapter == "envoy":
        config = yaml.safe_load(values["configs"]["envoy.yaml"])
        cluster = next(c for c in config['static_resources']['clusters'] if c['name'] == 'noa-mcp')
        for endpoint in cluster['load_assignment']['endpoints']:
            for backend_endpoint in endpoint['lb_endpoints']:
                backend_endpoint['endpoint']['address']['socket_address']['address'] = '127.0.0.1'
        values["configs"]["envoy.yaml"] = yaml.safe_dump(config, sort_keys=False)
    return values
