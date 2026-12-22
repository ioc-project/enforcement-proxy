# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run a single owner-controlled qualification stage using the installed proxy package."""
import argparse
import json
from pathlib import Path
import sys

from ioc_proxy_cli.errors import SetupError

# -I omits the script directory. Only load the private fixtures next to this file.
sys.path.insert(0, str(Path(__file__).resolve().parent))
from infra.api import Setup
from infra.resources import verify


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--config', required=True)
    parser.add_argument('action')
    parser.add_argument('path', nargs='?')
    parser.add_argument('--recover-mas-id')
    parser.add_argument('--expected-source-file')
    parser.add_argument('--dry-run', action='store_true')
    parser.add_argument('--action', dest='plan_action', default='up')
    args = vars(parser.parse_args())
    try:
        setup = Setup(args.pop('config'))
        if not getattr(setup.config, 'stages', None):
            raise SetupError('qualification requires a staged document')
        verify()
        result = setup.run(args.pop('action'), **args)
    except SetupError as error:
        print(json.dumps({'ok': False, 'error': {'code': error.code, 'message': str(error)}}))
        return 2
    print(json.dumps({'ok': True, 'data': result}, sort_keys=True))
    return 0


if __name__ == '__main__':
    sys.exit(main())
