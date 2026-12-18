# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Installed, provenance-pinned upstream resources."""
import hashlib
import json
from pathlib import Path

from .errors import SetupError

ASSETS = Path(__file__).resolve().parent / 'assets'
PROXY = ASSETS / 'proxy'
CHART = PROXY / 'deployments/helm/ioc-enforcement-proxy'
LAUNCHER = PROXY / 'scripts/runtime/run-enforcement-proxy-runtime.sh'


def verify():
    provenance = json.loads((ASSETS / 'provenance.json').read_text())
    for name, expected in provenance['files'].items():
        if hashlib.sha256((ASSETS / name).read_bytes()).hexdigest() != expected:
            raise SetupError('bundled upstream resource checksum mismatch', 'resources')
    return provenance['sources']
