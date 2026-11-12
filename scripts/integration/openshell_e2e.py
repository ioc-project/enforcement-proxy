#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Required native OpenShell integration. Missing prerequisites fail, never skip."""
import argparse
from pathlib import Path
from openshell.campaign import qualify


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, default=Path('integration-results/openshell'))
    args = parser.parse_args()
    qualify(args.output.resolve())
    print('PASS: native OpenShell controller/gateway/supervisor integration; evidence:', args.output / 'evidence.json')


if __name__ == '__main__':
    main()
