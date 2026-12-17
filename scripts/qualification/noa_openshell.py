#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Only NVIDIA-specific NOA setup; the common launcher owns the backend."""
import argparse
import os
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'qualification/docker-compose/noa'
sys.path.insert(0, str(ROOT / 'scripts/qualification'))
sys.path.insert(0, str(DEMO / 'openshell'))
sys.path.insert(0, str(DEMO / 'verification'))
from configure_noa import configure, execution_environment
from openshell_identity import OpenShellIdentity
from setup import Installation
from docker_cli import runtime


def bootstrap_needed(owner, project):
    observed = runtime(owner, 'status')
    selected = [row for row in observed.get('deployments', []) if row.get('project') == project]
    if len(selected) > 1:
        raise ValueError('Ambiguous native installation ownership')
    return not (observed.get('controller_running') is True and len(selected) == 1
                and selected[0].get('active') is True
                and selected[0].get('installation_env_valid') is True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('prepare', 'validate', 'gateway-up', 'gateway-down', 'bootstrap-needed'))
    args = parser.parse_args()
    owner = Path(os.getenv('DEMO_ENV_FILE', DEMO / '.env')).resolve()
    cf = Path(os.getenv('DEMO_CFN_DEPLOYMENT_ROOT', ROOT.parent / 'cognition-fabric')).resolve()
    context = configure(owner, ROOT, cf, 'openshell', preview=True)
    if args.action == 'bootstrap-needed':
        print(str(bootstrap_needed(owner, context['COMPOSE_PROJECT_NAME'])).lower())
        return
    env = execution_environment(owner, cf, context)
    state = Path(context['NOA_OPENSHELL_STATE_DIRECTORY'])
    images = {'OPERATOR_DOCKER_IMAGE': env.get('OPERATOR_DOCKER_IMAGE', 'ioc-operator-docker:dev')}
    installation = Installation(state, env, images)
    if args.action == 'prepare':
        installation.prepare()
    elif args.action == 'validate':
        OpenShellIdentity(context['DEMO_CANONICAL_IDENTITY_FILE'], context['COMPOSE_PROJECT_NAME'],
                          receipt=context['RUNTIME_IDENTITY_RECEIPT'] or None)
    elif args.action == 'gateway-up':
        installation.start_gateway()
    else:
        installation.down()


if __name__ == '__main__':
    main()
