# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Acquire current application and immutable native images before enrollment."""

from pathlib import Path
import json
import re
import tempfile
import settings
from cluster import command, OPERATOR_NAMESPACE
import helm_deploy

ROOT = Path(__file__).resolve().parents[4]
DEMO = Path(__file__).resolve().parents[1]
FILES = {
    "plugin": "Dockerfile.enforcement-proxy-runtime-sidecar",
    "wasm": "Dockerfile.traceparent-wasm",
    "operator": "Dockerfile.ioc-operator",
    "node-guard": "Dockerfile.ioc-node-guard",
    "protected-proxy": "Dockerfile.ioc-protected-proxy",
    "openshell-middleware": "Dockerfile.ioc-openshell-middleware",
    "mcp-guard": "Dockerfile.mcp-ingress-guard",
    "shadi-verifier": "Dockerfile.ioc-shadi-verifier",
    "shadi-host": "Dockerfile.ioc-shadi-host",
    "slim-mcp-host": "Dockerfile.ioc-slim-mcp-host",
}


def native_keys(adapter):
    choices = {
        "envoy": ("operator", "plugin", "wasm", "mcp-guard", "node-guard", "protected-proxy"),
        "shadi": ("operator", "shadi-verifier", "shadi-host", "slim-mcp-host", "node-guard"),
        "openshell": ("operator", "openshell-middleware"),
    }
    if adapter not in choices:
        raise ValueError("unknown native adapter")
    return choices[adapter]


def prepare(images, env):
    mode, _ = settings.enforcement_selection(env)
    build = env.get("DEMO_BUILD", "true")
    if build not in ("true", "false"):
        raise ValueError("build must be true or false")
    keys = native_keys(env.get("DEMO_ADAPTER", "envoy"))
    for key in keys:
        if mode == "pull":
            command("docker", "pull", images[key])
        elif build == "true":
            if "@" in images[key]:
                raise ValueError(
                    "Cannot build a digest-pinned image; use images=pull or build=false"
                )
            args = [
                "docker",
                "build",
                "-f",
                ROOT / "deployments/docker" / FILES[key],
                "-t",
                images[key],
            ]
            if key in ("operator", "plugin", "shadi-verifier", "openshell-middleware", "node-guard"):
                if not env.get("GITHUB_TOKEN"):
                    raise ValueError(
                        "GITHUB_TOKEN is required for local private-module product builds"
                    )
                args += ["--secret", "id=github_token,env=GITHUB_TOKEN"]
            if key == "operator":
                args += ["--target", "runtime"]
            command(*args, ROOT)
        else:
            command("docker", "image", "inspect", images[key])
    if build == "true":
        command(
            "docker",
            "build",
            "--target",
            "runtime",
            "-t",
            images["example-mas"],
            DEMO / "application",
        )
    else:
        command("docker", "image", "inspect", images["example-mas"])


def load(cluster, images, env):
    # One scoped registry supports immutable init/host image references on Docker Desktop.
    command("minikube", "image", "load", "-p", cluster.context, "registry:2")
    raw = cluster.kubectl(
        "-n",
        OPERATOR_NAMESPACE,
        "get",
        "deployment/demo-registry",
        "-o",
        "json",
        "--ignore-not-found",
    )
    if raw.strip():
        meta = json.loads(raw)["metadata"]
        annotations = meta.get("annotations", {})
        if (
            annotations.get("meta.helm.sh/release-name") != helm_deploy.RELEASE
            or annotations.get("meta.helm.sh/release-namespace")
            != helm_deploy.NAMESPACE
            or meta.get("labels", {}).get("app.kubernetes.io/managed-by") != "Helm"
        ):
            raise ValueError("Native registry exists outside this exact demo release")
    else:
        catalogue = cluster.kubectl(
            "-n",
            helm_deploy.NAMESPACE,
            "get",
            "configmap/demo-images",
            "-o",
            "name",
            "--ignore-not-found",
        )
        if catalogue.strip():
            raise ValueError(
                "Existing full release lost its registry; restore it before upgrading"
            )
        registry_env = {
            key: value for key, value in env.items() if key != "ADAPTER_IDENTITY_CONFIG"
        }
        from chart_values import values

        resolved = values(images=images, env=registry_env, stack=False, activate=False)
        helm_deploy.install_resolved(cluster, command, resolved)
    cluster.wait("demo-registry", OPERATOR_NAMESPACE)
    result = dict(images)
    selected = (*native_keys(env.get("DEMO_ADAPTER", "envoy")), "example-mas")
    with cluster.forward("demo-registry", 5000, OPERATOR_NAMESPACE) as url:
        for key in selected:
            target = url.removeprefix("http://") + "/" + key + ":demo"
            with tempfile.TemporaryDirectory(prefix="example-mas-image-") as temporary:
                archive = Path(temporary) / "image.tar"
                command("docker", "save", "-o", archive, images[key])
                command("crane", "push", "--insecure", archive, target)
            digest = command("crane", "digest", "--insecure", target).strip()
            if not re.fullmatch(r"sha256:[a-f0-9]{64}", digest):
                raise ValueError("Registry returned an invalid native image digest")
            result[key] = "localhost:5000/" + key + "@" + digest
            import native_images

            native_images.pull(cluster, command, result[key])
    inactive = set(settings.ENFORCEMENT_IMAGES) - set(selected)
    import cf_platform

    if not cf_platform.analysis_workers_enabled(env):
        inactive.update("oxp-" + name for name in cf_platform.WORKERS)
    cached = set(command("minikube", "image", "ls", "-p", cluster.context).splitlines())
    for image in sorted(
        {
            value
            for key, value in result.items()
            if key not in inactive and key not in selected
        }
    ):
        import native_images

        if native_images.node_runtime(cluster) == "containerd":
            cached_image = command("docker", "image", "inspect", image, check=False)
            if not json.loads(cached_image or "[]"):
                command("docker", "pull", image)
            key = next(
                key
                for key, value in result.items()
                if value == image and key not in inactive
            )
            with cluster.forward("demo-registry", 5000, OPERATOR_NAMESPACE) as registry:
                reference = native_images.push_local(
                    cluster, command, key, image, registry
                )
            for alias in [key for key, value in result.items() if value == image]:
                result[alias] = reference
        elif image not in cached:
            command("minikube", "image", "load", "-p", cluster.context, image)
    return result
