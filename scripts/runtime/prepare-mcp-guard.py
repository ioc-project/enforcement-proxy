#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Retarget the standalone local fixture bootstrap to its guarded loopback."""
from pathlib import Path
import sys


def prepare(source, destination):
    original = Path(source).read_text()
    endpoint = 'socket_address: { address: upstream, port_value: 8080 }'
    if original.count(endpoint) != 1:
        raise ValueError('expected exactly one standalone upstream endpoint')
    destination = Path(destination)
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_text(original.replace(endpoint, 'socket_address: { address: 127.0.0.1, port_value: 8001 }'))


if __name__ == '__main__':
    prepare(*sys.argv[1:])
