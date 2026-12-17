# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Pinned Istio charts shared by the two Minikube demos."""
import os
from pathlib import Path

import yaml


VERSION = "1.30.2"
DIRECTORIES = {"base": "base", "istiod": "istio-control/istio-discovery", "cni": "istio-cni"}


def sources():
    root = os.environ.get("DEMO_ISTIO_CHARTS")
    if not root:
        return {name: f"oci://gcr.io/istio-release/charts/{name}:{VERSION}" for name in DIRECTORIES}
    charts = {}
    for name, directory in DIRECTORIES.items():
        chart = Path(root).resolve() / directory
        try:
            metadata = yaml.safe_load((chart / "Chart.yaml").read_text())
        except (OSError, yaml.YAMLError) as exc:
            raise ValueError(f"Cannot read Istio {name} chart under DEMO_ISTIO_CHARTS") from exc
        expected = {"name": name, "version": VERSION, "appVersion": VERSION}
        if not isinstance(metadata, dict) or any(metadata.get(k) != v for k, v in expected.items()):
            raise ValueError(f"Expected Istio {name} chart and application version {VERSION}")
        charts[name] = chart
    return charts


def pilot(source, command, temporary):
    if isinstance(source, Path):
        return source
    # Keep Helm OCI metadata out of the rendered manifest stream.
    command("helm", "pull", source, "--destination", temporary)
    return Path(temporary) / f"istiod-{VERSION}.tgz"
