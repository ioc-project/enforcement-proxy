# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Example MAS application facts and explicit native OpenShell substrate qualification."""

from copy import deepcopy
import json
from pathlib import Path
import time
import uuid

ROOT = Path(__file__).resolve().parents[4]
DEMO = Path(__file__).resolve().parents[1]
WORKLOADS = ("coordinator", "worker", "mcp")
AGENT_SANDBOX_VERSION = "v0.1.1"
AGENT_SANDBOX_URL = "https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v0.1.1/manifest.yaml"


def require_strict_runtime(cluster):
    nodes = json.loads(cluster.kubectl("get", "nodes", "-o", "json"))["items"]
    if not nodes or any(
        not n["status"]["nodeInfo"]["containerRuntimeVersion"].startswith(
            "containerd://"
        )
        or n["status"].get("features", {}).get("supplementalGroupsPolicy") is not True
        for n in nodes
    ):
        raise ValueError(
            "OpenShell requires containerd and node supplementalGroupsPolicy Strict support; select a compatible profile"
        )


def install_agent_sandbox(cluster):
    """Install the official pinned controller only in the explicitly selected profile."""
    raw = cluster.kubectl(
        "-n",
        "agent-sandbox-system",
        "get",
        "statefulset/agent-sandbox-controller",
        "-o",
        "json",
        "--ignore-not-found",
    )
    if raw.strip():
        live = json.loads(raw)
        images = [c["image"] for c in live["spec"]["template"]["spec"]["containers"]]
        if images != ["registry.k8s.io/agent-sandbox/agent-sandbox-controller:v0.1.1"]:
            raise ValueError(
                "existing Agent Sandbox controller differs from pinned v0.1.1; refusing replacement"
            )
    else:
        cluster.kubectl("apply", "--server-side", "-f", AGENT_SANDBOX_URL)
    cluster.kubectl(
        "-n",
        "agent-sandbox-system",
        "rollout",
        "status",
        "statefulset/agent-sandbox-controller",
        "--timeout=180s",
    )
    cluster.kubectl(
        "wait",
        "--for=condition=Established",
        "crd/sandboxes.agents.x-k8s.io",
        "--timeout=120s",
    )


def qualify_cni(cluster, image):
    """Observe baseline, deny and exact allow for both policy directions."""
    namespace = "ioc-example-mas-cni-" + uuid.uuid4().hex[:12]
    cluster.apply(
        [
            {
                "apiVersion": "v1",
                "kind": "Namespace",
                "metadata": {
                    "name": namespace,
                    "labels": {"ioc.cisco.com/demo": "example-mas-minikube"},
                },
            }
        ]
    )
    try:
        pods = []
        for role in ("server", "client"):
            argv = (
                ["python3", "-m", "http.server", "8000"]
                if role == "server"
                else ["python3", "-c", "import time;time.sleep(600)"]
            )
            pods.append(
                {
                    "apiVersion": "v1",
                    "kind": "Pod",
                    "metadata": {
                        "name": role,
                        "namespace": namespace,
                        "labels": {"role": role},
                    },
                    "spec": {
                        "automountServiceAccountToken": False,
                        "restartPolicy": "Never",
                        "containers": [
                            {"name": "probe", "image": image, "command": argv}
                        ],
                    },
                }
            )
        cluster.apply(pods)
        cluster.kubectl(
            "-n",
            namespace,
            "wait",
            "--for=condition=Ready",
            "pod/server",
            "pod/client",
            "--timeout=120s",
        )
        address = json.loads(
            cluster.kubectl("-n", namespace, "get", "pod/server", "-o", "json")
        )["status"]["podIP"]

        def expect(allowed):
            deadline = time.monotonic() + 25
            code = (
                "import socket;s=socket.socket();s.settimeout(2);print(s.connect_ex((%r,8000))==0);s.close()"
                % address
            )
            while True:
                raw = cluster.kubectl(
                    "-n", namespace, "exec", "client", "--", "python3", "-c", code
                ).strip()
                if raw not in ("True", "False"):
                    raise RuntimeError(
                        "CNI probe returned an invalid connection observation"
                    )
                if (raw == "True") == allowed:
                    return
                if time.monotonic() >= deadline:
                    raise RuntimeError("CNI empirical deny/allow qualification failed")
                time.sleep(1)

        expect(True)
        for direction in ("Ingress", "Egress"):
            for allow in (False, True):
                peer = "client" if direction == "Ingress" else "server"
                rule = {
                    "ports": [{"protocol": "TCP", "port": 8000}],
                    "from" if direction == "Ingress" else "to": [
                        {"podSelector": {"matchLabels": {"role": peer}}}
                    ],
                }
                cluster.apply(
                    [
                        {
                            "apiVersion": "networking.k8s.io/v1",
                            "kind": "NetworkPolicy",
                            "metadata": {
                                "name": direction.lower(),
                                "namespace": namespace,
                            },
                            "spec": {
                                "podSelector": {
                                    "matchLabels": {
                                        "role": (
                                            "server"
                                            if direction == "Ingress"
                                            else "client"
                                        )
                                    }
                                },
                                "policyTypes": [direction],
                                direction.lower(): [rule] if allow else [],
                            },
                        }
                    ]
                )
                expect(allow)
        print(
            "Calico empirical ingress/egress deny and exact allow qualified", flush=True
        )
    finally:
        cluster.kubectl(
            "delete", "namespace", namespace, "--wait=true", "--timeout=120s"
        )


def grants_ready(source, objects, supplied, now, env=None):
    """Observe native middleware lease and the exact three native sandbox slots."""
    import identity

    try:
        projected = identity.projection(supplied, "openshell", env)
        if (
            source["metadata"].get("deletionTimestamp")
            or not source["metadata"]["uid"]
            or source["metadata"].get("name") != "example-mas-identities"
            or source["metadata"].get("namespace") != "ioc-example-mas-operator"
            or source["data"]["namespace"] != "ioc-example-mas-demo"
            or source["data"]["adapter"] != "openshell"
            or json.loads(source["data"]["identity.yaml"]) != projected
        ):
            return False
        bindings = [
            o
            for o in objects
            if o["kind"] == "MediationBinding"
            and o["spec"].get("masUID") == source["metadata"]["uid"]
            and o["metadata"]
            .get("annotations", {})
            .get("ioc.cisco.com/openshell-source")
            == "true"
        ]
        if len(bindings) != 1:
            return False
        b = bindings[0]
        meta, spec, status = b["metadata"], b["spec"], b["status"]
        gate = status["runtimeGate"]
        from datetime import datetime
        from activation import identity_revision

        if (
            meta.get("deletionTimestamp")
            or spec.get("masID") != supplied["mas_id"]
            or spec.get("identityRevision") != identity_revision(projected)
            or status.get("desiredGeneration") != spec["configurationHash"]
            or spec.get("deploymentUID") != source["metadata"]["uid"]
            or status.get("observedGeneration") != meta["generation"]
            or gate.get("generation") != spec["configurationHash"]
            or gate.get("epoch") != "example-mas-minikube:" + meta["uid"]
            or type(gate.get("revision")) is not int
            or gate["revision"] <= 0
            or gate.get("revoked") is not False
            or datetime.fromisoformat(gate["expires_at"].replace("Z", "+00:00")) <= now
        ):
            return False
        for kind in ("DeploymentPatched", "ProxyReady", "Qualified"):
            if not any(
                c["type"] == kind
                and c["status"] == "True"
                and c.get("observedGeneration") == meta["generation"]
                for c in status.get("conditions", [])
            ):
                return False
        pods = [
            o
            for o in objects
            if o["kind"] == "Pod" and not o["metadata"].get("deletionTimestamp")
        ]
        middleware = [
            p
            for p in pods
            if p["metadata"].get("labels", {}).get("ioc.cisco.com/binding")
            == meta["name"]
            and p["metadata"].get("labels", {}).get("ioc.cisco.com/openshell-role")
            == "middleware"
        ]
        if len(middleware) != 1:
            return False
        grants = gate.get("pods", {})
        expected_names = {
            w["workload_ref"].split("/Deployment:")[1] for w in projected["workloads"]
        }
        expected_keys = {name + "-0" for name in expected_names}
        if (
            set(grants) != {middleware[0]["metadata"]["uid"]}
            or set(grants[middleware[0]["metadata"]["uid"]]) != expected_keys
        ):
            return False
        deployments = {
            o["metadata"]["name"]: o for o in objects if o["kind"] == "Deployment"
        }
        for name in expected_names:
            original = deployments[name]
            if (
                original["spec"].get("replicas", 1) != 0
                or original["metadata"]
                .get("annotations", {})
                .get("ioc.cisco.com/openshell-binding")
                != meta["name"]
            ):
                return False
        for p in middleware:
            if (
                p["metadata"]
                .get("annotations", {})
                .get("ioc.cisco.com/configuration-hash")
                != spec["configurationHash"]
            ):
                return False
            if not any(
                c["type"] == "Ready" and c["status"] == "True"
                for c in p["status"].get("conditions", [])
            ):
                return False
        if not registry_matches(middleware[0], objects, projected, b):
            return False
        # The controller alone qualifies sandbox identity/policy/process readiness.
        # Its fresh exact-key grant is the native physical evidence, not Pod IPs.
        return status.get("phase") == "Active"
    except (KeyError, ValueError, TypeError, AttributeError):
        return False


def down(cluster, supplied, env):
    """Retire native sandbox UUIDs through the protected source, retaining state."""
    import adapter_transition
    import identity

    source = adapter_transition._source(cluster)
    if source is None:
        return
    expected = identity.projection(supplied, "openshell", env)
    observed = json.loads(source["data"]["identity.yaml"])
    retired = deepcopy(expected)
    retired["workloads"] = []
    if source["data"].get("adapter") != "openshell" or observed not in (
        expected,
        retired,
    ):
        raise ValueError("native down requires the exact current canonical owner")
    meta = source["metadata"]
    if observed != retired:
        patch = [
            {"op": "test", "path": "/metadata/uid", "value": meta["uid"]},
            {
                "op": "test",
                "path": "/metadata/resourceVersion",
                "value": meta["resourceVersion"],
            },
            {
                "op": "replace",
                "path": "/data/identity.yaml",
                "value": json.dumps(retired, sort_keys=True),
            },
        ]
        cluster.kubectl(
            "-n",
            "ioc-example-mas-operator",
            "patch",
            "configmap/example-mas-identities",
            "--type=json",
            "--patch",
            json.dumps(patch),
        )
    deadline = time.monotonic() + 240
    while True:
        current = adapter_transition._source(cluster)
        if (
            current["metadata"]["uid"] != meta["uid"]
            or json.loads(current["data"]["identity.yaml"]) != retired
        ):
            raise ValueError(
                "native retirement source changed; cleanup remains pending"
            )
        rows = adapter_transition._bindings(cluster, meta["uid"])
        native = [
            b
            for b in rows.values()
            if b["metadata"]
            .get("annotations", {})
            .get("ioc.cisco.com/openshell-source")
            == "true"
        ]
        if not native:
            return
        if all(
            b.get("status", {}).get("runtimeGate", {}).get("revoked") is True
            and b.get("status", {}).get("runtimeGate", {}).get("pods") == {}
            and b.get("status", {}).get("phase") == "Retired"
            and any(
                c.get("type") == "Qualified"
                and c.get("status") == "False"
                and c.get("reason") == "OpenShellNativeResourcesRetired"
                for c in b.get("status", {}).get("conditions", [])
            )
            for b in native
        ):
            if supplied["workloads"]:
                from openshell_services import restore_after_retirement

                restore_after_retirement(
                    cluster,
                    current,
                    {b["metadata"]["name"]: b for b in native},
                    supplied,
                    env,
                    DEMO
                    / ".local"
                    / "service-retirement"
                    / (cluster.context + ".json"),
                )
            return
        if time.monotonic() >= deadline:
            raise RuntimeError(
                "OpenShell retirement timed out; retained native resources require recovery"
            )
        time.sleep(2)


def registry_matches(pod, objects, supplied, binding):
    """Bind owner commits to the immutable registry mounted by the leased process."""
    import hashlib

    try:
        meta = binding["metadata"]
        volumes = [v for v in pod["spec"]["volumes"] if v["name"] == "config"]
        if len(volumes) != 1:
            return False
        name = volumes[0]["configMap"]["name"]
        cms = [
            o
            for o in objects
            if o["kind"] == "ConfigMap" and o["metadata"]["name"] == name
        ]
        if len(cms) != 1:
            return False
        cm = cms[0]
        cmmeta = cm["metadata"]
        raw = cm["data"]["middleware.json"]
        if (
            cm.get("immutable") is not True
            or cmmeta.get("deletionTimestamp")
            or cmmeta.get("labels", {}).get("ioc.cisco.com/binding") != meta["name"]
            or cmmeta.get("annotations", {}).get("ioc.cisco.com/binding-uid")
            != meta["uid"]
            or pod["metadata"]["annotations"].get("ioc.cisco.com/registry-sha256")
            != hashlib.sha256(raw.encode()).hexdigest()
        ):
            return False
        config = json.loads(raw)
        if config["gateway_id"] != meta["name"]:
            return False
        expected = {
            w["workload_ref"]: w.get("agent_id") or w["mcp_server_id"]
            for w in supplied["workloads"]
        }
        sandboxes = config["sandboxes"]
        if (
            len(sandboxes) != len(expected)
            or {s["workload_ref"] for s in sandboxes} != set(expected)
            or len({s["sandbox_id"] for s in sandboxes}) != len(expected)
        ):
            return False
        allowed = {
            "a2a": {
                w["agent_id"] for w in supplied["workloads"] if w["kind"] == "agent"
            },
            "mcp": {
                w["mcp_server_id"]
                for w in supplied["workloads"]
                if w["kind"] == "mcp_server"
            },
            "llm": {d["agent_id"] for d in supplied.get("external_destinations", [])},
        }
        providers = set()
        for sandbox in sandboxes:
            if (
                sandbox["mas_id"] != supplied["mas_id"]
                or sandbox["agent_id"] != expected[sandbox["workload_ref"]]
            ):
                return False
            routes = sandbox.get("routes")
            if routes is None:
                routes = []
            if not isinstance(routes, list):
                return False
            for route in routes:
                protocol, destination = route["protocol"], route["destination_agent_id"]
                if protocol not in allowed or destination not in allowed[protocol]:
                    return False
                if protocol == "llm" and not route.get("control"):
                    providers.add(destination)
        return providers == allowed["llm"]
    except (KeyError, ValueError, TypeError, AttributeError):
        return False


def physical_pods(cluster):
    """List only current gateway-owned native workload Pods for user inspection."""
    import adapter_transition

    source = adapter_transition._source(cluster)
    if source is None:
        return None, []
    bindings = adapter_transition._bindings(cluster, source["metadata"]["uid"])
    native = [
        b
        for b in bindings.values()
        if b["metadata"].get("annotations", {}).get("ioc.cisco.com/openshell-source")
        == "true"
    ]
    if not native:
        return None, []
    if len(native) != 1:
        raise ValueError("ambiguous native OpenShell binding ownership")
    binding = native[0]["metadata"]["name"]
    sandboxes = json.loads(
        cluster.kubectl("-n", "ioc-example-mas-demo", "get", "sandboxes", "-o", "json")
    )["items"]
    owners = {
        s["metadata"]["uid"]: s["metadata"]["labels"]["openshell.ai/sandbox-id"]
        for s in sandboxes
        if not s["metadata"].get("deletionTimestamp")
        and s["metadata"].get("labels", {}).get("openshell.ai/gateway-id") == binding
    }
    pods = json.loads(
        cluster.kubectl("-n", "ioc-example-mas-demo", "get", "pods", "-o", "json")
    )["items"]
    selected = []
    for pod in pods:
        meta = pod["metadata"]
        labels = meta.get("labels", {})
        if (
            meta.get("deletionTimestamp")
            or labels.get("openshell.ai/boundary-role") != "workload"
        ):
            continue
        if any(
            o.get("kind") == "Sandbox"
            and o.get("uid") in owners
            and owners[o["uid"]] == labels.get("openshell.ai/boundary-pair")
            for o in meta.get("ownerReferences", [])
        ):
            selected.append(pod)
    return binding, selected
