#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Project canonical NOA wrappers into the independently packageable Helm chart."""
import argparse
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true', help='Report stale assets without writing')
    args = parser.parse_args()
    stale = []
    for name in ('ingress.py', 'execution.py'):
        source = ROOT / 'demos/applications/noa/noa_demo' / name
        target = ROOT / 'demos/mini-kube/noa/helm/files' / name
        if not target.is_file() or source.read_bytes() != target.read_bytes():
            stale.append(str(target.relative_to(ROOT)))
            if not args.check:
                target.write_bytes(source.read_bytes())
    if args.check and stale:
        print('Regenerate demo application assets: ' + ', '.join(stale))
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
