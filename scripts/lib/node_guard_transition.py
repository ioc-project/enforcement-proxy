# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Retire the node guard for a dedicated, single-node Minikube demo."""

import json
from pathlib import Path
import shlex
import time


INSTALLER = "app.kubernetes.io/component=ioc-node-guard"
NODE_SCRIPT = Path(__file__).resolve().parents[2] / "deployments/node-guard/install.py"


def retire(cluster, command, namespace, operator_namespace, release):
    def objects(resource, *args):
        return json.loads(cluster.kubectl("get", resource, *args, "-o", "json",
                                         "--request-timeout=5s"))["items"]

    def check_pods():
        pods = objects("pods", "-A")
        if any(p["metadata"].get("annotations", {}).get("ioc.cisco.com/node-guard")
               and p.get("status", {}).get("phase") not in ("Succeeded", "Failed")
               for p in pods):
            raise ValueError("node guard still has protected Pods")
        return [p for p in pods if p["metadata"].get("labels", {}).get(
            "app.kubernetes.io/component") == "ioc-node-guard"]

    if [n["metadata"]["name"] for n in objects("nodes")] != [cluster.context]:
        raise ValueError("node guard retirement requires the dedicated Minikube node")
    check_pods()
    raw_claim = cluster.kubectl("get", "lease", "ioc-node-guard-owner", "-n", "kube-system",
                               "--ignore-not-found", "-o", "json", "--request-timeout=5s")
    claim = json.loads(raw_claim) if raw_claim.strip() else None
    if claim and claim.get("spec", {}).get("holderIdentity") != f"{operator_namespace}/{release}":
        raise ValueError("node guard cluster claim belongs to another Helm release")
    installers = objects("daemonsets", "-A", "-l", INSTALLER)
    if len(installers) > 1:
        raise ValueError("multiple node guard installers share the Minikube node")
    if installers:
        meta = installers[0]["metadata"]
        annotations = meta.get("annotations", {})
        if (meta.get("namespace") != operator_namespace
                or annotations.get("meta.helm.sh/release-name") != release
                or annotations.get("meta.helm.sh/release-namespace") != operator_namespace):
            raise ValueError("node guard installer belongs to another Helm release")
        options = {"apiVersion": "v1", "kind": "DeleteOptions", "propagationPolicy": "Foreground",
                   "preconditions": {"uid": meta["uid"], "resourceVersion": meta["resourceVersion"]}}
        cluster.kubectl("delete", "--raw",
                        f"/apis/apps/v1/namespaces/{operator_namespace}/daemonsets/{meta['name']}",
                        "-f", "-", "--request-timeout=15s", data=json.dumps(options))

    deadline = time.monotonic() + 90
    while True:
        if not objects("daemonsets", "-A", "-l", INSTALLER) and not check_pods():
            break
        if time.monotonic() >= deadline:
            raise RuntimeError("node guard installer did not drain before OpenShell activation")
        time.sleep(1)

    remote = shlex.join(["sudo", "python3", "-c", NODE_SCRIPT.read_text(), "remove", namespace,
                         f"{operator_namespace}/{release}"])
    result = command("minikube", "ssh", "-p", cluster.context, "--", remote)
    if result.strip():
        print(result.strip(), flush=True)
    # This helper verified a dedicated single node and drained all installers/Pods.
    # A cluster-wide claim must never be released by a per-node installer.
    if claim:
        options = {"apiVersion": "v1", "kind": "DeleteOptions",
                   "preconditions": {"uid": claim["metadata"]["uid"],
                                     "resourceVersion": claim["metadata"]["resourceVersion"]}}
        cluster.kubectl("delete", "--raw",
                        "/apis/coordination.k8s.io/v1/namespaces/kube-system/leases/ioc-node-guard-owner",
                        "-f", "-", "--request-timeout=15s", data=json.dumps(options))
