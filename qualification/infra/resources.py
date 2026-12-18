# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import hashlib
import json
import shutil
from pathlib import Path

from ioc_proxy_cli.errors import SetupError

ASSETS = Path(__file__).resolve().parent / 'assets'
PLATFORM_CHART = ASSETS / 'platform/helm'


def verify():
    provenance = json.loads((ASSETS / 'provenance.json').read_text())
    for name, digest in provenance['files'].items():
        if hashlib.sha256((ASSETS / name).read_bytes()).hexdigest() != digest:
            raise SetupError('qualification resource checksum mismatch', 'resources')
    return provenance['sources']


def materialize_platform(config):
    destination = config.state / 'platform'
    destination.mkdir(parents=True, exist_ok=True, mode=0o700)
    shutil.copytree(ASSETS / 'platform', destination, dirs_exist_ok=True)
    secret_dir = destination / '.secrets'
    secret_dir.mkdir(exist_ok=True, mode=0o700)
    from ioc_proxy_cli.state import write_private
    source = config.resolve(config.data['platform']['env_file'])
    write_private(destination / '.env', source.read_text())
    return destination
