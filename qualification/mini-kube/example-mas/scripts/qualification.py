# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Independent exact-digest ABI test phase; no test executables enter application images."""

import hashlib
import json
import re
import sys
from pathlib import Path
import helm_deploy
import native_images
import settings

ROOT = Path(__file__).resolve().parents[4]
OPERATOR_NAMESPACE = "ioc-example-mas-operator"
ENV = {}
IMAGE_SOURCES = {}
command = None


def obj(kind, name, namespace=OPERATOR_NAMESPACE, **values):
    return {
        "apiVersion": "v1",
        "kind": kind,
        "metadata": {
            "name": name,
            "namespace": namespace,
            "labels": {"ioc.cisco.com/demo": "example-mas-minikube"},
        },
        **values,
    }


def ensure(cluster, images, environment, runner, *, source_images):
    global ENV, IMAGE_SOURCES, command
    ENV, IMAGE_SOURCES, command = environment, source_images, runner
    raw = cluster.kubectl(
        "-n",
        OPERATOR_NAMESPACE,
        "get",
        "configmap/demo-release",
        "-o",
        "json",
        "--ignore-not-found",
    )
    if (
        raw.strip()
        and json.loads(raw)["metadata"].get("labels", {}).get("ioc.cisco.com/demo")
        != "example-mas-minikube"
    ):
        raise ValueError("Qualification record belongs to another installation")
    return ensure_release_bundle(cluster, images)


def build_qualification_fixture(directory):
    """Pinned container toolchain; never add test executables to app build outputs."""
    cache = ENV.get("EXAMPLE_K8S_GO_MODULE_CACHE") or ENV.get("GOMODCACHE")
    module_cache = (
        Path(cache)
        if cache
        else Path(ENV.get("GOPATH") or Path.home() / "go") / "pkg/mod"
    )
    if not module_cache.is_dir():
        raise ValueError(
            "isolated Envoy ABI qualification requires cached private Go modules; set EXAMPLE_K8S_GO_MODULE_CACHE"
        )
    directory.mkdir(parents=True, exist_ok=True)
    command(
        "docker",
        "run",
        "--rm",
        "--network",
        "none",
        "--mount",
        f'type=bind,src={ROOT / "backend"},dst=/src,readonly',
        "--mount",
        f"type=bind,src={module_cache},dst=/go/pkg/mod,readonly",
        "--mount",
        f"type=bind,src={directory.resolve()},dst=/out",
        "--workdir",
        "/src",
        "--env",
        "GOTOOLCHAIN=local",
        "--env",
        "GOCACHE=/out/go-cache",
        "--env",
        "GOPROXY=off",
        "--env",
        "GOSUMDB=off",
        "golang:1.26.11-bookworm",
        "sh",
        "-ec",
        "CGO_ENABLED=0 go build -trimpath -o /out/authorizationfixture ./tests/fixtures/authorizationfixture",
    )


def prepare_qualification(directory):
    directory.mkdir(parents=True, exist_ok=True)
    container = command("docker", "create", IMAGE_SOURCES["plugin"]).strip()
    if not container:
        raise RuntimeError("cannot extract selected Envoy plugin for ABI qualification")
    try:
        command(
            "docker",
            "cp",
            container + ":/ioc_sidecar_core.so",
            directory / "ioc_sidecar_core.so",
        )
    finally:
        command("docker", "rm", container)
    # Qualification needs only the cached-module fixture, never a rebuild of a pulled filter.
    build_qualification_fixture(directory)


def artifact_checksum(output, filename):
    # minikube ssh may merge Docker platform diagnostics into stdout. Accept
    # exactly one sha256sum result for the requested artifact, never a warning.
    hashes = re.findall(
        r"(?m)^([a-f0-9]{64})  " + re.escape(filename) + r"\r?$", output
    )
    if len(hashes) != 1:
        raise RuntimeError("artifact checksum output is missing or ambiguous")
    return hashes[0]


def require_release_bundle(cluster, images):
    """Use existing digest qualification; startup cannot certify its own artifacts."""
    raw = cluster.kubectl(
        "-n",
        OPERATOR_NAMESPACE,
        "get",
        "configmap/demo-release",
        "-o",
        "json",
        "--ignore-not-found",
        "--request-timeout=3s",
    )
    try:
        bundle = json.loads(json.loads(raw)["data"]["bundle.json"])
        if (
            not isinstance(bundle.get("id"), str)
            or not re.fullmatch(r"example-mas-qualified-v2-[a-f0-9]{20}", bundle["id"])
            or bundle.get("istioVersion") != helm_deploy.ISTIO_VERSION
            or bundle.get("envoyVersion") != "1.38.3-dev"
            or bundle.get("abiQualified") is not True
            or bundle.get("proxyImage") != images["envoy-runtime"]
            or bundle.get("nodeGuardImage") != images["node-guard"]
            or bundle.get("nodeGuardPublicKey") != ENV.get("EXAMPLE_K8S_NODE_GUARD_PUBLIC_KEY")
            or not settings.valid_guard_authority(bundle.get("nodeGuardImage", ""), bundle.get("nodeGuardPublicKey", ""))
            or bundle.get("goImage") != images["plugin"]
            or bundle.get("wasmImage") != images["wasm"]
            or not re.fullmatch(
                r"[^\s]+@sha256:[a-f0-9]{64}", bundle.get("goImage", "")
            )
            or not re.fullmatch(
                r"[^\s]+@sha256:[a-f0-9]{64}", bundle.get("wasmImage", "")
            )
            or not re.fullmatch(r"[a-f0-9]{64}", bundle.get("wasmSHA256", ""))
        ):
            raise ValueError()
    except (ValueError, TypeError, KeyError):
        raise ValueError(
            "Envoy requires measured qualification matching the exact loaded native digests"
        ) from None
    return bundle


def ensure_release_bundle(cluster, images):
    try:
        return require_release_bundle(cluster, images)
    except ValueError:
        qualify_release(cluster, images)
        return require_release_bundle(cluster, images)


def qualify_release(cluster, images):
    """Isolated ABI test phase, separate from enrollment and application builds."""
    guard = settings.node_guard_values(images, ENV, "envoy")
    proxy_image = native_images.qualification_source(
        cluster, command, IMAGE_SOURCES["envoy-runtime"], images["envoy-runtime"], OPERATOR_NAMESPACE
    )
    directory = (
        Path(
            ENV.get("EXAMPLE_K8S_LINUX_DIR")
            or ROOT / "integration-results/example-mas-mini-kube-build"
        )
        / "qualification"
    )
    prepare_qualification(directory)
    print(
        command(
            sys.executable,
            ROOT / "scripts/integration/envoy_authorization_e2e.py",
            "--plugin",
            directory / "ioc_sidecar_core.so",
            "--fixture-binary",
            directory / "authorizationfixture",
            "--envoy-image",
            proxy_image,
        ),
        flush=True,
    )
    for name in ("plugin", "wasm"):
        if not re.fullmatch(r"[^\s]+@sha256:[a-f0-9]{64}", images.get(name, "")):
            raise ValueError(
                "explicit qualification requires the exact loaded immutable native artifacts"
            )
    actual = artifact_checksum(
        native_images.checksum(
            cluster, command, images["plugin"], "/ioc_sidecar_core.so"
        ),
        "/ioc_sidecar_core.so",
    )
    if (
        actual
        != hashlib.sha256((directory / "ioc_sidecar_core.so").read_bytes()).hexdigest()
    ):
        raise ValueError(
            "loaded filter differs from the explicitly measured ABI artifact"
        )
    wasm = artifact_checksum(
        native_images.checksum(
            cluster, command, images["wasm"], "/ioc_traceparent.wasm"
        ),
        "/ioc_traceparent.wasm",
    )
    measured = json.dumps(
        {
            "proxy": images["envoy-runtime"],
            "go": images["plugin"],
            "wasm": images["wasm"],
            "filterSHA256": actual,
            "wasmSHA256": wasm,
        },
        sort_keys=True,
    )
    bundle = {
        "id": "example-mas-qualified-v2-"
        + hashlib.sha256(measured.encode()).hexdigest()[:20],
        "istioVersion": helm_deploy.ISTIO_VERSION,
        "envoyVersion": "1.38.3-dev",
        "proxyImage": images["envoy-runtime"],
        "nodeGuardImage": guard["image"],
        "nodeGuardPublicKey": ENV["EXAMPLE_K8S_NODE_GUARD_PUBLIC_KEY"],
        "goImage": images["plugin"],
        "wasmImage": images["wasm"],
        "wasmSHA256": wasm,
        "abiQualified": True,
    }
    cluster.apply(
        [
            obj(
                "ConfigMap",
                "demo-release",
                namespace=OPERATOR_NAMESPACE,
                data={"bundle.json": json.dumps(bundle)},
            )
        ]
    )
