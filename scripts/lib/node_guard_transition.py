# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Check and retire the node guard for a dedicated, single-node Minikube demo."""

import json
import re
from pathlib import Path
import shlex
import time


INSTALLER = "app.kubernetes.io/component=ioc-node-guard"
NODE_SCRIPT = Path(__file__).resolve().parents[2] / "deployments/node-guard/install.py"


def check_backends(cluster, command, image):
    """The CNI and the Pod must operate on the same IPv4 and IPv6 tables."""
    versions = '/usr/sbin/iptables --version && /usr/sbin/ip6tables --version'
    node = command('minikube', 'ssh', '-p', cluster.context, '--', versions)
    guard = command('docker', 'run', '--rm', '--pull=never', '--network=none',
                    '--read-only', '--cap-drop=ALL', '--security-opt=no-new-privileges',
                    '--entrypoint=/bin/sh', image, '-ec', versions)
    for tool in ('iptables', 'ip6tables'):
        pattern = rf'^{tool} v[\d.]+ \((legacy|nf_tables)\)\s*$'
        host_backend = re.search(pattern, node, re.MULTILINE)
        pod_backend = re.search(pattern, guard, re.MULTILINE)
        if not host_backend or not pod_backend:
            raise ValueError(f'Cannot determine {tool} backend for node {cluster.context} and guard {image}')
        if host_backend[1] != pod_backend[1]:
            raise ValueError(f'{tool} backend mismatch: node {cluster.context} uses {host_backend[1]}, '
                             f'guard {image} uses {pod_backend[1]}. Prepare a dedicated Minikube '
                             'profile with matching IPv4 and IPv6 backends before enrollment.')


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
