#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Complete native example MAS on an isolated Minikube profile."""

import argparse
from copy import deepcopy
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import yaml

sys.path.insert(0, str(Path(__file__).resolve().parent))
from cluster import Cluster, command, NAMESPACE, OPERATOR_NAMESPACE
import activation
import adapter_transition
import chart_values
import cf_platform
import helm_deploy
import identity
import images as image_manager
import names
import onboarding
import qualification
import native_images
import openshell_runtime
import settings

ROOT = Path(__file__).resolve().parents[4]
DEMO = Path(__file__).resolve().parents[1]
SOURCE = "example-mas-identities"
sys.path.append(str(ROOT / "scripts/lib"))
import node_guard_transition


def obj(kind, name, namespace=NAMESPACE, **values):
    return {
        "apiVersion": "v1",
        "kind": kind,
        "metadata": {"name": name, "namespace": namespace},
        **values,
    }


def selection(cluster):
    return DEMO / ".local/selections" / (cluster.context + ".json")


def resolve(cluster, env):
    configured = env.get("ADAPTER_IDENTITY_CONFIG")
    path = selection(cluster)
    if path.exists():
        value = json.loads(path.read_text())
        if (
            set(value) != {"version", "context", "namespace", "adapter", "identityFile"}
            or value["version"] != 1
            or value["context"] != cluster.context
            or value["namespace"] != NAMESPACE
            or value["adapter"] not in ("envoy", "shadi", "openshell")
            or not isinstance(value["identityFile"], str)
            or not Path(value["identityFile"]).is_absolute()
        ):
            raise ValueError(
                "Saved identity selection is invalid; supply complete owner input explicitly"
            )
        env.setdefault("DEMO_ADAPTER", value["adapter"])
        return Path(configured or value["identityFile"])
    if configured:
        return Path(configured)
    path = DEMO / ".local/provisioning" / cluster.context / "identities.json"
    return path if path.is_file() else None


def remember(cluster, env, path):
    identity.load(path)
    target = selection(cluster)
    target.parent.mkdir(parents=True, exist_ok=True)
    value = {
        "version": 1,
        "context": cluster.context,
        "namespace": NAMESPACE,
        "adapter": env["DEMO_ADAPTER"],
        "identityFile": str(path.resolve()),
    }
    onboarding.provisioner.atomic_write(
        target, (json.dumps(value, sort_keys=True) + "\n").encode()
    )


def namespaces(cluster):
    for namespace in (NAMESPACE, OPERATOR_NAMESPACE):
        raw = cluster.kubectl(
            "get", "namespace", namespace, "-o", "json", "--ignore-not-found"
        )
        if (
            raw.strip()
            and json.loads(raw)["metadata"].get("labels", {}).get("ioc.cisco.com/demo")
            != "example-mas-minikube"
        ):
            raise ValueError(
                "Namespace already exists outside this example: " + namespace
            )
        value = obj("Namespace", namespace, namespace=namespace)
        value["metadata"]["labels"] = {"ioc.cisco.com/demo": "example-mas-minikube"}
        cluster.apply([value])


def credentials(cluster, env):
    import base64

    owner = "example-mas-minikube"

    def existing(name, required=()):
        raw = cluster.kubectl(
            "-n", NAMESPACE, "get", "secret/" + name, "-o", "json", "--ignore-not-found"
        )
        if not raw.strip():
            return None
        value = json.loads(raw)
        meta = value["metadata"]
        if (
            meta.get("name") != name
            or meta.get("namespace") != NAMESPACE
            or meta.get("labels", {}).get("ioc.cisco.com/demo") != owner
            or meta.get("annotations", {}).get("ioc.cisco.com/installation") != owner
            or not set(required) <= set(value.get("data", {}))
        ):
            raise ValueError(
                "Existing Secret is outside the complete owned contract: " + name
            )
        return {
            key: base64.b64decode(raw).decode()
            for key, raw in value.get("data", {}).items()
        }

    def write(name, data):
        value = obj("Secret", name, type="Opaque", stringData=data)
        value["metadata"].update(
            labels={"ioc.cisco.com/demo": owner},
            annotations={"ioc.cisco.com/installation": owner},
        )
        cluster.apply([value])

    required = (
        "db-user",
        "db-password",
        "admin-password",
        "jwt-key",
        "ch-user",
        "ch-password",
        "neo4j-password",
        "neo4j-auth",
        "rabbitmq-user",
        "rabbitmq-password",
        "nextauth-secret",
    )
    if existing("demo-credentials", required) is None:
        neo = secrets.token_urlsafe(24)
        write(
            "demo-credentials",
            {
                "db-user": "postgres",
                "db-password": secrets.token_urlsafe(24),
                "admin-password": secrets.token_urlsafe(24),
                "jwt-key": secrets.token_urlsafe(32),
                "ch-user": "demo",
                "ch-password": secrets.token_urlsafe(24),
                "neo4j-password": neo,
                "neo4j-auth": "neo4j/" + neo,
                "rabbitmq-user": "example",
                "rabbitmq-password": secrets.token_urlsafe(24),
                "nextauth-secret": secrets.token_urlsafe(32),
            },
        )
    worker = existing("demo-worker-env")
    supplied = {
        key: env[key]
        for key in (
            "AI_GATEWAY_BASE_URL",
            "AI_GATEWAY_API_KEY",
            "OPENAI_API_KEY",
            "LLM_BASE_MODEL_URL_MCE",
            "LLM_MODEL_NAME",
            "MLFLOW_HOST",
            "MLFLOW_PORT",
        )
        if env.get(key)
    }
    if worker is None or supplied:
        write("demo-worker-env", (worker or {}) | supplied)


def install(cluster, images, env, ids=None, activate=False, ce_active=False):
    values = chart_values.values(
        images,
        ids["mas_id"] if ids else "",
        env=env,
        activate=activate,
        ce_active=ce_active,
    )
    return helm_deploy.install_resolved(cluster, command, values)


def operator(cluster, images, env, ids):
    adapter = env["DEMO_ADAPTER"]
    runtime = settings.runtime(env, adapter)
    if adapter == "envoy":
        runtime["MCP_GUARD_IMAGE"] = images["mcp-guard"]
        runtime["OTEL_SERVICE_NAME"] = ids["mas_id"]
    elif adapter == "shadi":
        runtime.update(
            SHADI_HOST_IMAGE=images["shadi-host"],
            SHADI_MCP_HOST_IMAGE=images["slim-mcp-host"],
            SHADI_VERIFIER_IMAGE=images["shadi-verifier"],
        )
    tag = images["operator"].split("@sha256:")[1][:16]
    native_images.tag(
        cluster, command, images["operator"], "localhost:5000/operator:" + tag
    )
    values = {
        "fullnameOverride": names.PREFIX + "-enforcement",
        "operator": {
            "enabled": True,
            "installationID": "example-mas-minikube",
            "crd": {"create": helm_deploy.operator_crd_create(cluster)},
            "image": {
                "repository": "localhost:5000/operator",
                "tag": tag,
                "pullPolicy": "IfNotPresent",
            },
            "workloadNamespaces": [NAMESPACE],
            "release": {"bundleConfigMap": "demo-release"},
            "istio": {"telemetryProvider": "example-otel"},
            "development": {"allowInsecure": True},
            "runtime": runtime,
            "identities": {SOURCE: identity.entry(ids, adapter)},
        },
    }
    if adapter in ("envoy", "shadi"):
        values["nodeGuard"] = settings.node_guard_values(images, env, adapter)
        runtime.update(IOC_NODE_GUARD_IMAGE=values["nodeGuard"]["image"],
                       IOC_NODE_GUARD_PUBLIC_KEY=env["EXAMPLE_K8S_NODE_GUARD_PUBLIC_KEY"])
    if adapter == "openshell":
        openshell_runtime.require_strict_runtime(cluster)
        node_guard_transition.retire(cluster, command, NAMESPACE, OPERATOR_NAMESPACE, "example-mas")
        openshell_runtime.install_agent_sandbox(cluster)
        openshell_runtime.qualify_cni(cluster, images["operator"])
        runtime.update(
            OPENSHELL_CLIENT_IMAGE=images["operator"],
            OPENSHELL_MIDDLEWARE_IMAGE=images["openshell-middleware"],
        )
        values["operator"]["release"]["bundleConfigMap"] = ""
        values["operator"]["istio"]["telemetryProvider"] = ""
        values["openshell"] = {
            "enabled": True,
            "cniQualified": True,
            "agentSandboxInstalled": True,
        }
    chart = ROOT / "deployments/helm/ioc-enforcement-proxy"
    with tempfile.TemporaryDirectory(prefix="example-mas-operator-") as temporary:
        path = Path(temporary) / "values.json"
        path.write_text(json.dumps(values))
        command("helm", "lint", chart, "-f", path)
        rendered = command(
            "helm",
            "template",
            "example-mas",
            chart,
            "--namespace",
            OPERATOR_NAMESPACE,
            "-f",
            path,
            "--include-crds",
        )
        cluster.kubectl("apply", "--dry-run=server", "-f", "-", data=rendered)
        command(
            "helm",
            "upgrade",
            "--install",
            "example-mas",
            chart,
            "--kube-context",
            cluster.context,
            "--namespace",
            OPERATOR_NAMESPACE,
            "-f",
            path,
            *helm_deploy.upgrade_flags(command)
        )
    cluster.wait("operator", OPERATOR_NAMESPACE)


def prepared(cluster, ids, adapter):
    deadline = time.monotonic() + 240
    expected = {
        x["workload_ref"].split("/Deployment:", 1)[1]: x for x in ids["workloads"]
    }
    while time.monotonic() < deadline:
        source = json.loads(
            cluster.kubectl(
                "-n", OPERATOR_NAMESPACE, "get", "configmap/" + SOURCE, "-o", "json"
            )
        )
        rows = json.loads(
            cluster.kubectl("-n", NAMESPACE, "get", "mediationbindings", "-o", "json")
        )["items"]
        scoped = [
            b for b in rows if b["spec"].get("masUID") == source["metadata"]["uid"]
        ]
        patched = {
            b["spec"]["workloadName"]
            for b in scoped
            if any(
                c.get("type") == "DeploymentPatched"
                and c.get("status") == "True"
                and c.get("observedGeneration") == b["metadata"]["generation"]
                for c in b.get("status", {}).get("conditions", [])
            )
        }
        ready = bool(patched) if adapter == "shadi" else expected.keys() <= patched
        for name, member in expected.items():
            value = json.loads(
                cluster.kubectl(
                    "-n", NAMESPACE, "get", "deployment/" + name, "-o", "json"
                )
            )
            apps = [
                c
                for c in value["spec"]["template"]["spec"]["containers"]
                if c["name"] == "app"
            ]
            fields = {
                "MAS_ID": ids["mas_id"],
                "WORKSPACE": "default",
                (
                    "AGENT_ID" if member["kind"] == "agent" else "MCP_SERVER_ID"
                ): member.get("agent_id", member.get("mcp_server_id")),
            }
            if len(apps) != 1 or any(
                [e.get("value") for e in apps[0].get("env", []) if e["name"] == key]
                != [wanted]
                for key, wanted in fields.items()
            ):
                ready = False
        if ready:
            return
        time.sleep(2)
    raise RuntimeError(
        "Canonical workload templates did not stage; no unqualified application was started"
    )


def grants(cluster, ids, adapter):
    deadline = time.monotonic() + 300
    while time.monotonic() < deadline:
        source = json.loads(
            cluster.kubectl(
                "-n", OPERATOR_NAMESPACE, "get", "configmap/" + SOURCE, "-o", "json"
            )
        )
        rows = json.loads(
            cluster.kubectl(
                "-n",
                NAMESPACE,
                "get",
                "mediationbindings,pods,replicasets,deployments,configmaps",
                "-o",
                "json",
            )
        )["items"]
        if activation.grants_ready(source, rows, ids, adapter):
            if adapter != "envoy" or activation.local_projections_ready(
                rows,
                ids,
                lambda pod: cluster.kubectl(
                    "-n",
                    NAMESPACE,
                    "exec",
                    pod,
                    "-c",
                    "istio-proxy",
                    "--",
                    "cat",
                    "/etc/sidecar/profile/local-workload.json",
                ),
            ):
                return
        time.sleep(2)
    raise RuntimeError(
        "Current admitted identity-bound runtime grants did not activate"
    )


def activate(cluster, images, env, ids, path):
    journal = DEMO / ".local/transitions" / (cluster.context + ".json")
    adapter_transition.prepare(cluster, ids, env["DEMO_ADAPTER"], journal)
    install(cluster, images, env, ids, activate=False, ce_active=bool(ids["workloads"]))
    if not ids["workloads"]:
        operator(cluster, images, env, ids)
        retired(cluster)
        remember(cluster, env, path)
        print("Canonical bindings retired; platform and data retained")
        return
    cluster.wait("ioc-scale-cf-demo-ce")
    onboarding.associate(cluster, ids, env)
    operator(cluster, images, env, ids)
    if env["DEMO_ADAPTER"] == "openshell":
        grants(cluster, ids, "openshell")
    else:
        prepared(cluster, ids, env["DEMO_ADAPTER"])
    install(cluster, images, env, ids, activate=True)
    if env["DEMO_ADAPTER"] != "openshell":
        for role in names.ROLES:
            cluster.wait(role)
    grants(cluster, ids, env["DEMO_ADAPTER"])
    adapter_transition.complete(cluster, ids, env["DEMO_ADAPTER"], journal)
    remember(cluster, env, path)
    print("Example MAS active:", ids["mas_id"], env["DEMO_ADAPTER"], flush=True)


def up(cluster, env, ids, path, ce_only=False):
    public = chart_values.values(env=env, activate=False)["images"]
    image_manager.prepare(public, env)
    if env["DEMO_ADAPTER"] == "openshell":
        cluster.start("openshell")
        openshell_runtime.require_strict_runtime(cluster)
        openshell_runtime.install_agent_sandbox(cluster)
    else:
        cluster.start()
    namespaces(cluster)
    credentials(cluster, env)
    images = image_manager.load(cluster, public, env)
    if env["DEMO_ADAPTER"] == "envoy":
        helm_deploy.install_istio(cluster, command, env)
    if ids is not None:
        adapter_transition.prepare(
            cluster,
            ids,
            env["DEMO_ADAPTER"],
            DEMO / ".local/transitions" / (cluster.context + ".json"),
        )
    else:
        previous = cluster.kubectl(
            "-n",
            OPERATOR_NAMESPACE,
            "get",
            "configmap/" + SOURCE,
            "-o",
            "name",
            "--ignore-not-found",
        )
        if previous.strip():
            raise ValueError(
                "Existing installation requires its exact owner identity artifact before any full release update"
            )
    objects = install(cluster, images, env, ids, activate=False)
    for role in ("ioc-scale-db", "clickhouse-server", "neo4j", "redis"):
        cluster.wait(role)
    cf_platform.initialize(cluster, objects)
    for role in (
        "ioc-scale-cf-mgmt-svc",
        "ioc-scale-cfn-svc",
        "ioc-analytics-api",
        "event-exporter",
        "otel-collector",
    ):
        cluster.wait(role)
    onboarding.bind(cluster, env)
    if env["DEMO_ADAPTER"] == "envoy":
        qualification.ensure(cluster, images, env, command, source_images=public)
    automatic = DEMO / ".local/provisioning" / cluster.context
    if env.get("DEMO_BOOTSTRAP", "yes") == "yes" and (
        path is None or path == automatic / "identities.json"
    ):
        path = onboarding.provision(cluster, env, automatic)
        ids = identity.load(path)
    if ids is None:
        print(
            "CFN/SCOPE platform ready. Supply complete identities with bootstrap=no action=attach identity=/absolute/identities.yaml"
        )
        return
    env["ADAPTER_IDENTITY_CONFIG"] = str(path)
    if ce_only:
        install(cluster, images, env, ids, activate=False, ce_active=True)
        cluster.wait("ioc-scale-cf-demo-ce")
        onboarding.associate(cluster, ids, env)
        print("Actual CE prepared and associated; use attach to enroll the MAS")
        return
    activate(cluster, images, env, ids, path)


def retired(cluster):
    deadline = time.monotonic() + 180
    while time.monotonic() < deadline:
        rows = json.loads(
            cluster.kubectl("-n", NAMESPACE, "get", "mediationbindings", "-o", "json")
        )["items"]
        scoped = [
            b
            for b in rows
            if b["metadata"].get("annotations", {}).get("ioc.cisco.com/identity-source")
            == SOURCE
        ]
        if all(
            b.get("status", {}).get("runtimeGate", {}).get("revoked") is True
            for b in scoped
        ):
            return
        time.sleep(2)
    raise RuntimeError("Native runtime grants did not confirm retirement")


def stop(cluster):
    raw = cluster.kubectl(
        "-n",
        OPERATOR_NAMESPACE,
        "get",
        "configmap/" + SOURCE,
        "-o",
        "json",
        "--ignore-not-found",
    )
    deployments = []
    for role in names.ROLES:
        name = names.deployment(role)
        value = cluster.kubectl(
            "-n",
            NAMESPACE,
            "get",
            "deployment/" + name,
            "-o",
            "json",
            "--ignore-not-found",
        )
        if not value.strip():
            continue
        value = json.loads(value)
        meta = value["metadata"]
        ann = meta.get("annotations", {})
        if (
            meta.get("namespace") != NAMESPACE
            or ann.get("meta.helm.sh/release-name") != helm_deploy.RELEASE
            or ann.get("meta.helm.sh/release-namespace") != NAMESPACE
            or not meta.get("uid")
            or not meta.get("resourceVersion")
        ):
            raise ValueError(
                "Application Deployment is outside this exact demo release: " + name
            )
        deployments.append(value)
    if raw.strip():
        source = json.loads(raw)
        meta = source["metadata"]
        ann = meta.get("annotations", {})
        if (
            meta.get("name") != SOURCE
            or meta.get("namespace") != OPERATOR_NAMESPACE
            or ann.get("meta.helm.sh/release-name") != "example-mas"
            or ann.get("meta.helm.sh/release-namespace") != OPERATOR_NAMESPACE
        ):
            raise ValueError("Protected identity source belongs to another release")
        value = yaml.safe_load(source["data"]["identity.yaml"])
        value["workloads"] = []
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
                "value": json.dumps(value, sort_keys=True),
            },
        ]
        cluster.kubectl(
            "-n",
            OPERATOR_NAMESPACE,
            "patch",
            "configmap/" + SOURCE,
            "--type=json",
            "--patch",
            json.dumps(patch),
        )
    for value in deployments:
        meta = value["metadata"]
        patch = [
            {"op": "test", "path": "/metadata/uid", "value": meta["uid"]},
            {
                "op": "test",
                "path": "/metadata/resourceVersion",
                "value": meta["resourceVersion"],
            },
            {"op": "replace", "path": "/spec/replicas", "value": 0},
        ]
        cluster.kubectl(
            "-n",
            NAMESPACE,
            "patch",
            "deployment/" + meta["name"],
            "--type=json",
            "--patch",
            json.dumps(patch),
        )
    if raw.strip():
        retired(cluster)
    deadline = time.monotonic() + 180
    while time.monotonic() < deadline:
        pods = json.loads(
            cluster.kubectl(
                "-n",
                NAMESPACE,
                "get",
                "pods",
                "-l",
                "app in (coordinator,worker,mcp)",
                "-o",
                "json",
            )
        )["items"]
        if not pods:
            print("Example application retired; platform and PVCs retained")
            return
        time.sleep(2)
    raise RuntimeError("Application Pods have not drained; no data was removed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "action",
        choices=(
            "doctor",
            "config",
            "template",
            "build",
            "images",
            "up",
            "attach",
            "register-ce",
            "cluster-up",
            "verify",
            "status",
            "logs",
            "down",
            "port-forward",
            "runtime-test",
            "execution-containers",
        ),
    )
    parser.add_argument("--adapter", choices=("envoy", "shadi", "openshell"))
    parser.add_argument("--infra", default="mini-kube")
    args = parser.parse_args()
    if args.infra != "mini-kube":
        raise ValueError("Use infra=mini-kube for the native Kubernetes demo")
    if args.action == "runtime-test":
        print(command("docker", "build", "--target", "test", DEMO / "application"))
        return
    env = settings.environment()
    cluster = Cluster(env["EXAMPLE_K8S_PROFILE"])
    if args.action in ("status", "logs", "down", "execution-containers"):
        saved = resolve(cluster, env)
        source = adapter_transition._source(cluster)
        selected = (
            source["data"]["adapter"] if source else env.get("DEMO_ADAPTER", "envoy")
        )
        if selected not in ("envoy", "shadi", "openshell"):
            raise ValueError("Protected lifecycle adapter is invalid")
        if args.adapter and args.adapter != selected:
            raise ValueError(
                "Lifecycle adapter differs from the protected current installation"
            )
        if args.action == "down" and selected == "openshell":
            if saved is None:
                raise ValueError(
                    "Native retirement requires the exact canonical owner identity file"
                )
            openshell_runtime.down(cluster, identity.load(saved), env)
        elif args.action == "down":
            stop(cluster)
        elif args.action == "execution-containers":
            if selected == "openshell":
                _, pods = openshell_runtime.physical_pods(cluster)
                print(
                    json.dumps(
                        [
                            {
                                "pod": p["metadata"]["name"],
                                "uid": p["metadata"]["uid"],
                                "containers": [
                                    c["name"] for c in p["spec"]["containers"]
                                ],
                            }
                            for p in pods
                        ]
                    )
                )
            else:
                print(
                    cluster.kubectl(
                        "-n",
                        NAMESPACE,
                        "get",
                        "pods",
                        "-l",
                        "app in (coordinator,worker,mcp)",
                        "-o",
                        "json",
                    )
                )
        elif args.action == "status":
            print(
                cluster.kubectl(
                    "-n", NAMESPACE, "get", "deployments,pods,mediationbindings"
                )
            )
        else:
            print(
                cluster.kubectl(
                    "-n",
                    OPERATOR_NAMESPACE,
                    "logs",
                    "deployment/" + names.deployment("operator"),
                    "--tail=100",
                )
            )
        return
    path = resolve(cluster, env)
    if args.adapter:
        env["DEMO_ADAPTER"] = args.adapter
    env.setdefault("DEMO_ADAPTER", "envoy")
    if env["DEMO_ADAPTER"] not in ("envoy", "shadi", "openshell"):
        raise ValueError("Minikube adapter must be envoy, shadi or openshell")
    if env.get("DEMO_BOOTSTRAP", "yes") not in ("yes", "no"):
        raise ValueError("bootstrap must be yes or no")
    ids = identity.load(path) if path else None
    if path:
        env["ADAPTER_IDENTITY_CONFIG"] = str(path)
    if args.action == "attach" and not env.get("DEMO_IDENTITY_FILE"):
        raise ValueError("attach requires identity=/absolute/complete-identities.yaml")
    if args.action in ("doctor", "config", "template"):
        for tool in ("docker", "kubectl", "helm", "minikube", "crane"):
            if not shutil.which(tool):
                raise ValueError("Missing prerequisite: " + tool)
        values = chart_values.values(
            mas_id=ids["mas_id"] if ids else "", env=env, activate=False
        )
        raw, _ = helm_deploy.render(command, resolved=values)
        if args.action == "doctor":
            print(
                "Validated Minikube",
                env["DEMO_ADAPTER"],
                "for 3 exact workloads; no cluster changes",
            )
        else:
            print(raw)
    elif args.action in ("build", "images"):
        image_manager.prepare(
            chart_values.values(env=env, activate=False)["images"], env
        )
    elif args.action == "cluster-up":
        cluster.start(env["DEMO_ADAPTER"])
    elif args.action in ("up", "attach", "register-ce"):
        up(cluster, env, ids, path, ce_only=args.action == "register-ce")
    elif args.action == "verify":
        if not ids:
            raise ValueError(
                "Verification requires the active canonical owner identities"
            )
        grants(cluster, ids, env["DEMO_ADAPTER"])
        import verify

        verify.run(cluster, env, ids)
    elif args.action == "port-forward":
        processes = []
        try:
            for service, remote, local in (
                ("coordinator", 8000, int(env.get("EXAMPLE_K8S_HTTP_PORT", "18110"))),
                ("ioc-scale-cf-mgmt-svc", 9000, int(env.get("MGMT_PORT", "19000"))),
                (
                    "ioc-scale-cf-mgmt-plane-ui",
                    9001,
                    int(env.get("CF_UI_PORT", "19001")),
                ),
            ):
                processes.append(
                    subprocess.Popen(
                        [
                            "kubectl",
                            "--context",
                            cluster.context,
                            "-n",
                            NAMESPACE,
                            "port-forward",
                            "--address=127.0.0.1",
                            "service/" + service,
                            str(local) + ":" + str(remote),
                        ]
                    )
                )
            while all(p.poll() is None for p in processes):
                time.sleep(0.5)
            raise RuntimeError("A demo port-forward exited")
        finally:
            for process in processes:
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, RuntimeError, OSError, KeyError, yaml.YAMLError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(2)
