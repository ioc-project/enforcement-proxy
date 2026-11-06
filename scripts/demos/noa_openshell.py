#!/usr/bin/env python3
"""Only NVIDIA-specific NOA setup; the common launcher owns the backend."""
import argparse
import json
import os
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'demos/docker-compose/noa'
sys.path.insert(0, str(ROOT / 'scripts/demos'))
sys.path.insert(0, str(DEMO / 'openshell'))
sys.path.insert(0, str(DEMO / 'verification'))
from configure_noa import configure, execution_environment
from openshell_identity import OpenShellIdentity
from setup import Installation, store


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('prepare', 'project', 'gateway-up', 'gateway-down'))
    args = parser.parse_args()
    owner = Path(os.getenv('DEMO_ENV_FILE', DEMO / '.env')).resolve()
    cf = Path(os.getenv('DEMO_CFN_DEPLOYMENT_ROOT', ROOT.parent / 'ioc-scale-cf-deployment')).resolve()
    context = configure(owner, ROOT, cf, 'openshell', preview=True)
    env = execution_environment(owner, cf, context)
    state = Path(context['NOA_OPENSHELL_STATE_DIRECTORY'])
    images = {'OPERATOR_DOCKER_IMAGE': env.get('OPERATOR_DOCKER_IMAGE', 'ioc-operator-docker:dev')}
    installation = Installation(state, env, images)
    if args.action == 'prepare':
        installation.prepare()
    elif args.action == 'project':
        identity = OpenShellIdentity(context['DEMO_IDENTITY_DIRECTORY'], context['COMPOSE_PROJECT_NAME'])
        store(Path(context['RUNTIME_IDENTITY_FILE']), json.dumps(identity.projection(), indent=2) + '\n')
    elif args.action == 'gateway-up':
        installation.start_gateway()
    else:
        installation.down()


if __name__ == '__main__':
    main()
