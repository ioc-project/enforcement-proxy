# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Installed, provenance-pinned upstream resources."""
import hashlib
import json
from pathlib import Path
import shutil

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


def materialize_platform(config):
    destination = config.state / 'platform'
    destination.mkdir(parents=True, exist_ok=True, mode=0o700)
    shutil.copytree(ASSETS / 'platform', destination, dirs_exist_ok=True)
    secret_dir = destination / '.secrets'
    secret_dir.mkdir(exist_ok=True, mode=0o700)
    from .state import write_private
    source = config.resolve(config.data['platform']['env_file'])
    write_private(destination / '.env', source.read_text())
    return destination


def materialize_noa_platform(destination):
    """Share CF/OXP inputs; NOA only overrides the native Compose recipe."""
    shutil.copytree(ASSETS / 'platform', destination, dirs_exist_ok=True)
    shutil.copytree(ASSETS / 'noa-platform', destination, dirs_exist_ok=True)
