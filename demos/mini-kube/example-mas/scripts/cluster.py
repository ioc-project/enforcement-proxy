# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit isolated Minikube context; no implicit kubectl current-context operations."""

from contextlib import contextmanager
import json
import re
import socket
import subprocess
import time
import names
import native_images

NAMESPACE = "ioc-example-mas-demo"
OPERATOR_NAMESPACE = "ioc-example-mas-operator"
CONTAINERD_REQUIRED = (
    "native Example MAS requires containerd for protected Pod identity; select a separate "
    "ioc-example-mas-* profile with EXAMPLE_K8S_PROFILE; existing profiles are not migrated or deleted"
)


def command(*args, data=None, check=True):
    result = subprocess.run(
        list(map(str, args)), input=data, text=True, capture_output=True, timeout=900
    )
    if check and result.returncode:
        raise RuntimeError(
            "Command failed: " + str(args[0]) + ": " + result.stderr[-1800:]
        )
    return result.stdout


class Cluster:
    def __init__(self, profile):
        if not re.fullmatch(r"ioc-example-mas(?:-[a-z0-9][a-z0-9-]{0,31})?", profile):
            raise ValueError(
                "Select the isolated ioc-example-mas profile or an ioc-example-mas-* profile"
            )
        self.context = profile

    def kubectl(self, *args, **kwargs):
        return command("kubectl", "--context", self.context, *args, **kwargs)

    def apply(self, objects):
        return self.kubectl(
            "apply",
            "--server-side",
            "--field-manager=ioc-example-mas",
            "-f",
            "-",
            data=json.dumps({"apiVersion": "v1", "kind": "List", "items": objects}),
        )

    def wait(self, name, namespace=NAMESPACE):
        self.kubectl(
            "-n",
            namespace,
            "rollout",
            "status",
            "deployment/" + names.deployment(name),
            "--timeout=600s",
        )
        print("Ready:", namespace + "/" + names.deployment(name), flush=True)

    @contextmanager
    def forward(self, service, port, namespace=NAMESPACE):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            local = sock.getsockname()[1]
        process = subprocess.Popen(
            [
                "kubectl",
                "--context",
                self.context,
                "-n",
                namespace,
                "port-forward",
                "--address=127.0.0.1",
                "service/" + names.service(service),
                str(local) + ":" + str(port),
            ],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        try:
            for _ in range(100):
                if process.poll() is not None:
                    raise RuntimeError("Port-forward failed: " + service)
                try:
                    with socket.create_connection(("127.0.0.1", local), timeout=0.1):
                        break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("Port-forward readiness expired: " + service)
            yield "http://127.0.0.1:" + str(local)
        finally:
            process.terminate()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)

    def start(self, adapter="envoy"):
        raw_profiles = command(
            "minikube", "profile", "list", "--light", "-o", "json", check=False
        )
        try:
            profiles = json.loads(raw_profiles)
            if not isinstance(profiles, dict) or not {"valid", "invalid"}.intersection(profiles):
                raise ValueError()
            if any(profiles.get(key) is not None and not isinstance(profiles[key], list)
                   for key in ("valid", "invalid")):
                raise ValueError()
        except (ValueError, TypeError):
            raise ValueError("Cannot inspect saved Minikube profiles; restore profile access before startup") from None
        for profile in (profiles.get("valid") or []) + (profiles.get("invalid") or []):
            if profile.get("Name") == self.context:
                runtime = (profile.get("Config") or {}).get("KubernetesConfig", {}).get("ContainerRuntime")
                if runtime != "containerd":
                    raise ValueError(CONTAINERD_REQUIRED)
        raw = command(
            "minikube", "status", "-p", self.context, "-o", "json", check=False
        )
        try:
            state = json.loads(raw)
        except (ValueError, TypeError):
            state = {}
        if not isinstance(state, dict) or not all(
            state.get(key) == value
            for key, value in {
                "Host": "Running",
                "Kubelet": "Running",
                "APIServer": "Running",
                "Kubeconfig": "Configured",
            }.items()
        ):
            command(
                "minikube",
                "start",
                "-p",
                self.context,
                "--keep-context",
                "--driver=docker",
                "--cpus=8",
                "--memory=10240",
                "--cni=calico",
                "--container-runtime=containerd",
                "--kubernetes-version=v1.35.1",
            )
        if native_images.node_runtime(self) != "containerd":
            raise ValueError(CONTAINERD_REQUIRED)
        # A fresh API server can become ready before Calico's first Pod is running.
        self.kubectl(
            "-n",
            "kube-system",
            "rollout",
            "status",
            "daemonset/calico-node",
            "--timeout=180s",
        )
        # Both native adapters rely on an actual NetworkPolicy implementation.
        pods = json.loads(
            self.kubectl("-n", "kube-system", "get", "pods", "-o", "json")
        )["items"]
        if not any(
            p["metadata"]["name"].startswith("calico-node")
            and p.get("status", {}).get("phase") == "Running"
            for p in pods
        ):
            raise ValueError(
                "The demo requires the qualified Calico NetworkPolicy profile"
            )
