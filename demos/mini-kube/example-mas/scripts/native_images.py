# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Node-runtime aware immutable local artifact staging."""

import json
from pathlib import Path
import re
import tempfile


def node_runtime(cluster):
    nodes = json.loads(cluster.kubectl("get", "nodes", "-o", "json"))["items"]
    runtimes = {
        node["status"]["nodeInfo"]["containerRuntimeVersion"].split("://")[0]
        for node in nodes
    }
    if (
        len(nodes) != 1
        or len(runtimes) != 1
        or not runtimes <= {"containerd", "docker"}
    ):
        raise ValueError("native demo requires one supported containerd or Docker node")
    return next(iter(runtimes))


def pull(cluster, command, image, platform=None):
    args = (
        ["sudo", "ctr", "-n", "k8s.io", "images", "pull"]
        if node_runtime(cluster) == "containerd"
        else ["docker", "pull"]
    )
    if "ctr" in args and image.startswith("localhost:5000/"):
        args.append("--plain-http")
    if platform:
        args.extend(["--platform", platform])
    command("minikube", "ssh", "-p", cluster.context, "--", *args, image)


def tag(cluster, command, image, target):
    raw = command("kubectl", "--context", cluster.context, "get", "nodes", "-o", "json")
    try:
        nodes = json.loads(raw or '{"items": []}')["items"]
    except ValueError:
        nodes = json.loads(cluster.kubectl("get", "nodes", "-o", "json"))["items"]
    containerd = bool(nodes) and all(
        n["status"]["nodeInfo"]["containerRuntimeVersion"].startswith("containerd://")
        for n in nodes
    )
    args = (
        ["sudo", "ctr", "-n", "k8s.io", "images", "tag", "--force"]
        if containerd
        else ["docker", "tag"]
    )
    command("minikube", "ssh", "-p", cluster.context, "--", *args, image, target)


def push_local(cluster, command, key, source, registry):
    """Import cached foreign-architecture artifacts explicitly; minikube skips them."""
    meta = json.loads(command("docker", "image", "inspect", source))[0]
    platform = meta.get("Os", "linux") + "/" + meta["Architecture"]
    target = registry.removeprefix("http://") + "/" + key + ":demo"
    # Reuse an owned registry artifact only when its content-addressed config
    # matches the selected host image. Mutable source tags alone are not evidence.
    manifest = command("crane", "manifest", "--insecure", target, check=False)
    try:
        cached_config = json.loads(manifest).get("config", {}).get("digest")
    except (ValueError, AttributeError):
        cached_config = None
    config = meta.get("Id", "")
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", config) or cached_config != config:
        with tempfile.TemporaryDirectory(prefix="ioc-example-mas-image-") as directory:
            archive = Path(directory) / "image.tar"
            command("docker", "save", "-o", archive, source)
            command("crane", "push", "--insecure", archive, target)
    digest = command("crane", "digest", "--insecure", target).strip()
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", digest):
        raise ValueError("local registry returned an invalid immutable image digest")
    reference = "localhost:5000/" + key + "@" + digest
    pull(cluster, command, reference, platform)
    print("loaded immutable artifact:", key, digest, flush=True)
    return reference


def qualification_source(cluster, command, source, loaded, namespace):
    """Bind the ABI process to the immutable artifact selected for the cluster."""
    if not isinstance(loaded, str) or not re.fullmatch(r"[^\s@]+@sha256:[a-f0-9]{64}", loaded):
        raise ValueError("proxy qualification requires an immutable loaded image")
    try:
        metadata = json.loads(command("docker", "image", "inspect", source))
        if not isinstance(metadata, list) or len(metadata) != 1:
            raise ValueError()
        image_id = metadata[0]["Id"]
        if not isinstance(image_id, str) or not re.fullmatch(r"sha256:[a-f0-9]{64}", image_id):
            raise ValueError()
    except (ValueError, KeyError, TypeError):
        raise ValueError("proxy qualification requires one immutable source image ID") from None
    if loaded.startswith("localhost:5000/"):
        with cluster.forward("demo-registry", 5000, namespace) as registry:
            reference = registry.removeprefix("http://") + "/" + loaded.removeprefix("localhost:5000/")
            raw = command("crane", "manifest", "--insecure", reference)
    else:
        raw = command("crane", "manifest", loaded)
    try:
        loaded_id = json.loads(raw)["config"]["digest"]
    except (ValueError, KeyError, TypeError):
        raise ValueError("loaded proxy requires an immutable single-platform manifest") from None
    if loaded_id != image_id:
        raise ValueError("loaded proxy differs from the selected source image")
    # Use the content-addressed ID so a concurrent source retag cannot change
    # the tested artifact after the comparison.
    return image_id


def checksum(cluster, command, image, filename):
    """Measure the selected cached artifact in an isolated node process."""
    import uuid

    if node_runtime(cluster) == "containerd":
        # ctr creates a fresh network namespace; no CNI or host network is used.
        args = [
            "sudo",
            "ctr",
            "-n",
            "k8s.io",
            "run",
            "--rm",
            image,
            "ioc-example-mas-checksum-" + uuid.uuid4().hex,
            "/usr/bin/sha256sum",
            filename,
        ]
    else:
        args = [
            "docker",
            "run",
            "--rm",
            "--network",
            "none",
            "--entrypoint",
            "sha256sum",
            image,
            filename,
        ]
    return command("minikube", "ssh", "-p", cluster.context, "--", *args)
