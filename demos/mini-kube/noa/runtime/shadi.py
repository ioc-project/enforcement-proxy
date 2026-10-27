"""NOA Kubernetes wiring for the existing Compose SHADi runtime and trusted hosts.

Only development credentials differ by platform: the Compose generator receives
Kubernetes Service DNS names. The transport, verifier, runtime and routes remain
those of the Compose demo. No credentials enter Helm release values.
"""
import base64
from copy import deepcopy
import json
import os
from pathlib import Path
import tempfile
import time

ROOT = Path(__file__).resolve().parents[4]
NAMESPACE = "ioc-noa-demo"
HOSTS = ("noa-caller", "noa-planner", "noa-moderator", "noa-schedule-agent",
         "noa-itinerary-agent", "noa-concierge-agent")
ROUTES = (("noa-caller", "noa-planner"), *(('noa-moderator', name) for name in HOSTS[3:]))
IMAGES = {"shadi-mas": "ioc-noa-mas-shadi:dev", "shadi-host": "ioc-enforcement-shadi-host:dev",
          "shadi-verifier": "ioc-enforcement-shadi-verifier:dev", "slim-mcp-host": "ioc-enforcement-slim-mcp-host:dev"}
IDENTITIES = (*HOSTS, "noa-mcp")
MCP_TOOLS = {"noa-schedule-agent": ["list_schedule_documents", "read_schedule_document"],
             "noa-itinerary-agent": ["query_graph_database", "calculate"],
             "noa-concierge-agent": ["list_concierge_documents", "read_concierge_document", "calculate"]}
SECURITY = {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
            "capabilities": {"drop": ["ALL"]}}
MCP_BOUNDARY = "loopback-ebpf-v1"


def build_inputs(mas_image):
    """Docker build arguments; caller owns build/load and image overrides."""
    return {
        "shadi-mas": {"context": ROOT / "demos/docker-compose/noa/runtime",
                      "dockerfile": ROOT / "demos/docker-compose/noa/runtime/Dockerfile",
                      "args": ["--target", "shadi", "--pull", "--build-arg", "MAS_IMAGE=" + mas_image]},
        "shadi-host": {"context": ROOT, "dockerfile": ROOT / "deployments/docker/Dockerfile.ioc-shadi-host", "args": []},
        "shadi-verifier": {"context": ROOT, "dockerfile": ROOT / "deployments/docker/Dockerfile.ioc-shadi-verifier", "args": []},
        "slim-mcp-host": {"context": ROOT, "dockerfile": ROOT / "deployments/docker/Dockerfile.ioc-slim-mcp-host", "args": []},
    }


def env(values):
    return [{"name": name, "value": str(value)} for name, value in values.items()]


def credential_volume(name):
    return {"name": name, "secret": {"secretName": "shadi-" + name, "defaultMode": 0o440}}


def host(name, images, executor=None):
    ready = "/tmp/ready" if executor else "/run/host/send.sock"
    values = {"HOST_ROLE": "http-executor" if executor else "ingress"}
    if executor:
        values["HOST_EXECUTOR_URL"] = executor
    return {"name": "shadi-host", "image": images["shadi-host"], "imagePullPolicy": "IfNotPresent",
            "securityContext": deepcopy(SECURITY), "env": env(values),
            "ports": [{"name": "shadi", "containerPort": 46357}],
            "resources": {"requests": {"cpu": "50m", "memory": "64Mi"}, "limits": {"cpu": "1", "memory": "256Mi"}},
            "readinessProbe": {"exec": {"command": ["python", "-c", f"import os; assert os.path.exists('{ready}')"]}, "periodSeconds": 3},
            "volumeMounts": [{"name": name, "mountPath": "/credentials", "readOnly": True},
                             {"name": "tmp", "mountPath": "/tmp"},
                             *([] if executor else [{"name": "host-socket", "mountPath": "/run/host"}])]}


def pod(containers, volumes):
    return {"enableServiceLinks": False, "automountServiceAccountToken": False,
            "securityContext": {"runAsNonRoot": True, "runAsUser": 65532, "runAsGroup": 65532, "fsGroup": 65532},
            "containers": containers, "volumes": volumes}


def mcp_host(identity, images, server=False):
    ready = "/tmp/ready" if server else "/run/host/mcp.sock"
    return {"name": "native-mcp-host", "image": images["slim-mcp-host"], "imagePullPolicy": "IfNotPresent",
            "securityContext": deepcopy(SECURITY), "env": env({"MCP_ROLE": "server" if server else "client"}),
            "ports": [{"name": "mcp", "containerPort": 46357}] if server else [],
            "resources": {"requests": {"cpu": "50m", "memory": "64Mi"}, "limits": {"cpu": "1", "memory": "256Mi"}},
            "readinessProbe": {"exec": {"command": ["python", "-c", f"import os; assert os.path.exists('{ready}')"]}, "periodSeconds": 3},
            "volumeMounts": [{"name": identity, "mountPath": "/credentials", "readOnly": True},
                             {"name": "tmp", "mountPath": "/tmp"},
                             *([] if server else [{"name": "mcp-socket", "mountPath": "/run/host"}])]}


def workload(image_key, spec):
    return {"imageKey": image_key, "adoptable": False, "strategy": {"type": "Recreate"}, "podSpec": spec}


def values_overlay(base_values, images=None, namespace=NAMESPACE):
    """Return a complete values copy consumed by the existing demo Helm chart."""
    result = deepcopy(base_values)
    resolved = {**IMAGES, **(images or {})}
    result.setdefault("images", {}).update({key: resolved[key] for key in IMAGES})
    workloads = result["workloads"]
    template = deepcopy(workloads["noa"])
    workloads["noa-moderator"] = deepcopy(template)
    for name, role in (("noa", "ingress"), ("noa-moderator", "moderator"),
                       *((name, name.removeprefix("noa-").replace("-", "_")) for name in HOSTS[3:])):
        item = workloads[name]
        app = item["podSpec"]["containers"][0]
        app["command"] = ["/app/bin/python", "-m", "noa_demo.shadi"]
        app.pop("args", None)
        obsolete = {"AGENT_ROLE", "A2A_TRANSPORT", "A2A_HTTP_URLS", "NOA_ROLE", "OXP_API_URL", "NOA_DECISION_TIMEOUT"}
        app["env"] = [e for e in app.get("env", []) if e["name"] not in obsolete]
        app["env"] += env({"NOA_ROLE": role, "OXP_API_URL": "http://oxp-api:8000", "NOA_DECISION_TIMEOUT": "2s"})
        app["securityContext"] = deepcopy(SECURITY)
        app["volumeMounts"] = [{"name": "demo-state", "mountPath": "/demo-state", "readOnly": True}, {"name": "tmp", "mountPath": "/tmp"}]
        volumes = [{"name": "demo-state", "configMap": {"name": "demo-state"}}, {"name": "tmp", "emptyDir": {}}]
        containers = [app]
        if role in ("ingress", "moderator"):
            identity = "noa-caller" if role == "ingress" else "noa-moderator"
            volumes += [credential_volume(identity), {"name": "host-socket", "emptyDir": {}}]
            app["volumeMounts"].append({"name": "host-socket", "mountPath": "/run/host"})
            containers.append(host(identity, resolved))
        elif name in MCP_TOOLS:
            volumes += [credential_volume(name), {"name": "mcp-socket", "emptyDir": {}}]
            app["volumeMounts"].append({"name": "mcp-socket", "mountPath": "/run/mcp"})
            containers.append(mcp_host(name, resolved))
        workloads[name] = workload("shadi-mas", pod(containers, volumes))
    workloads["noa-mcp-host"] = workload("slim-mcp-host", pod([mcp_host("noa-mcp", resolved, server=True)],
                                              [credential_volume("noa-mcp"), {"name": "tmp", "emptyDir": {}}]))
    for identity, executor in (("noa-planner", "http://noa-moderator:8000/shadi/ask"),
                               *((name, f"http://{name}:8000/shadi/execute") for name in HOSTS[3:])):
        workloads[identity + "-host"] = workload("shadi-host", pod([host(identity, resolved, executor)],
                                                  [credential_volume(identity), {"name": "tmp", "emptyDir": {}}]))
    verifier_env = {
        "SHADI_VERIFIER_CONFIG": "/credentials/config.json", "SHADI_VERIFIER_TLS_CA_FILE": "/credentials/ca.crt",
        "SHADI_VERIFIER_TLS_CERT_FILE": "/credentials/client.crt", "SHADI_VERIFIER_TLS_KEY_FILE": "/credentials/client.key",
        "CF_ENFORCEMENT_ADDRESS": "ioc-scale-cfn-svc:9003", "CF_ENFORCEMENT_TIMEOUT": "2s",
        "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "ENFORCEMENT_FAILURE_POSTURE": "fail_closed",
        "AUDIT_JOURNAL_ADDRESS": "enforcement-mediation-core:8081", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true",
        "AUDIT_JOURNAL_QUEUE_CAPACITY": "256", "AUDIT_JOURNAL_RPC_TIMEOUT": "2s",
        "MAX_MEDIATED_BODY_BYTES": "65536", "AUDIT_CAPTURE_MAX_BYTES": "4096", "AUDIT_REDACT_PATTERNS": "[]"}
    verifier = {"name": "app", "env": env(verifier_env), "securityContext": deepcopy(SECURITY),
                "imagePullPolicy": "IfNotPresent", "ports": [{"name": "https", "containerPort": 8443}],
                "readinessProbe": {"tcpSocket": {"port": 8443}, "periodSeconds": 3},
                "resources": {"requests": {"cpu": "50m", "memory": "64Mi"}, "limits": {"cpu": "1", "memory": "128Mi"}},
                "volumeMounts": [{"name": "verifier", "mountPath": "/credentials", "readOnly": True}]}
    workloads["enforcement-shadi-verifier"] = workload("shadi-verifier", pod([verifier], [credential_volume("verifier")]))
    return result


def credentials_current(cluster, mas_id, namespace):
    names = ["shadi-" + name for name in (*IDENTITIES, "verifier")]
    raw = cluster.kubectl("-n", namespace, "get", "secret", *names, "--ignore-not-found", "-o", "json")
    if not raw.strip():
        return False
    existing = json.loads(raw).get("items", [])
    if {item["metadata"]["name"] for item in existing} != set(names):
        return False
    generations = set()
    for item in existing:
        annotations = item["metadata"].get("annotations", {})
        if annotations.get("ioc.cisco.com/mas-id") != mas_id:
            return False
        if annotations.get("ioc.cisco.com/mcp-boundary") != MCP_BOUNDARY:
            return False
        try:
            generated = float(annotations["ioc.cisco.com/shadi-generated-at"])
        except (KeyError, ValueError):
            return False
        if not 0 <= time.time() - generated < 29 * 86400:
            return False
        generations.add(generated)
    return len(generations) == 1


def prepare(cluster, command, images, mas_id, namespace=NAMESPACE):
    """Generate disposable identities locally with Compose's image, apply Secrets.

    The CA stays in a private temporary directory, never a Helm value, pod log or
    agent volume. Service DNS SANs match the configured peer endpoints. Call only
    once MAS onboarding has supplied a real ID and the host image is available.
    Returns True after rotation, False for an existing complete generation (<29
    days old). The caller must restart existing SHADi pods after rotation.
    """
    if not mas_id or not namespace:
        raise ValueError("SHADi requires an onboarded MAS and explicit namespace")
    if credentials_current(cluster, mas_id, namespace):
        return False
    generated_at = str(time.time())
    with tempfile.TemporaryDirectory(prefix="ioc-noa-shadi-") as temporary:
        root = Path(temporary)
        output, state = root / "credentials", root / "state"
        output.mkdir()
        state.mkdir()
        (state / "mas-id").write_text(mas_id)
        command("docker", "run", "--rm", "--network", "none", "--user", "0:0", "--entrypoint", "python",
                "-v", f"{output}:/output", "-v", f"{state}:/demo-state:ro",
                "-e", "DEMO_HOST_DNS_SUFFIX=-host." + namespace + ".svc.cluster.local",
                "-e", "DEMO_HOSTS=" + json.dumps(IDENTITIES), "-e", "DEMO_ROUTES=" + json.dumps(ROUTES),
                "-e", "DEMO_MCP_TOOLS=" + json.dumps(MCP_TOOLS),
                images["shadi-host"], "-c",
                "import json,os,runpy; runpy.run_path('/opt/setup.py', run_name='__main__'); "
                "p='/output/noa-mcp/mcp.json'; cfg=json.load(open(p)); cfg['endpoint']='http://127.0.0.1:8001/mcp'; "
                "open(p,'w').write(json.dumps(cfg)); "
                "paths=['/output']+[os.path.join(r,n) for r,ds,fs in os.walk('/output') for n in ds+fs]; "
                f"[os.chown(p,{os.getuid()},{os.getgid()}) for p in paths]")
        secrets = []
        for identity in (*IDENTITIES, "verifier"):
            # Certificate requests/CA serials are generation artifacts, not runtime inputs.
            names = ("ca.crt", "client.crt", "client.key", "config.json") if identity == "verifier" else (
                "ca.crt", "client.crt", "client.key", "seed", "did", "members", "host.json")
            if identity in MCP_TOOLS or identity == "noa-mcp":
                names += ("mcp.json", "mcp-secret")
            secrets.append({"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
                            "metadata": {"name": "shadi-" + identity, "namespace": namespace,
                                         "labels": {"ioc.cisco.com/demo": "noa-minikube"},
                                         "annotations": {"ioc.cisco.com/mas-id": mas_id, "ioc.cisco.com/shadi-generated-at": generated_at,
                                                         "ioc.cisco.com/mcp-boundary": MCP_BOUNDARY}},
                            "data": {name: base64.b64encode((output / identity / name).read_bytes()).decode() for name in names}})
        cluster.apply(secrets)
    return True
