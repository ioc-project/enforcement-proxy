# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Compatibility entry point for ``make demo``; all lifecycle runs through the CLI API."""
from pathlib import Path
import json
import os
import sys
import tempfile

from .config import Config
from .errors import SetupError
from .profiles import ProfileSetup, initialize_profile, native_demo
from .operations import literal_env
from .interactive import progress
from .state import write_private
import yaml


def run(root, demo='noa', action='up', adapter='', infra='docker'):
    if demo != 'noa' or infra not in ('docker', 'mini-kube'):
        raise SetupError('select name=noa and infra=docker|mini-kube', 'arguments')
    infrastructure = 'docker-compose' if infra == 'docker' else 'kubernetes'
    native = native_demo(Path(root), infrastructure)
    path = Path(os.environ.get('IOC_SCALING_SETUP_CONFIG') or native / '.local/setup.yaml')
    readonly = action in ('config', 'template', 'doctor', 'images', 'status', 'logs')
    owner_override = os.environ.get('DEMO_ENV_FILE' if infrastructure == 'docker-compose' else 'NOA_K8S_LLM_ENV')
    owner = Path(owner_override) if owner_override else native / ('.env' if infrastructure == 'docker-compose' else 'config/.env')
    settings = literal_env(owner)
    chosen_adapter = adapter or settings.get('RUNTIME_ADAPTER') or settings.get('DEMO_ADAPTER') or 'envoy'
    mapped = {'template': 'config', 'smoke': 'verify', 'cf-start': 'platform-up', 'cf-stop': 'platform-stop', 'register-ce': 'ce-up', 'attach': 'up'}.get(action, action)
    if mapped not in ('up', 'down', 'build', 'verify', 'config', 'doctor', 'images', 'status', 'logs', 'port-forward', 'platform-up', 'platform-stop', 'ce-up'):
        raise SetupError('this application action remains application-owned: ' + action, 'arguments')
    with tempfile.TemporaryDirectory(prefix='ioc-demo-config-') as temporary:
        selected = path if path.exists() or not readonly else Path(temporary) / 'setup.yaml'
        if readonly and owner_override and not owner.is_file():
            owner = Path(temporary) / 'empty.env'
            owner.write_text('')
        if not selected.exists():
            cf = os.environ.get('DEMO_CFN_DEPLOYMENT_ROOT')
            platform_env = Path(cf) / '.env' if cf and infrastructure == 'docker-compose' else None
            initialize_profile(selected, profile='noa', source=root, adapter=chosen_adapter, infra=infrastructure,
                               env_file=owner if owner.is_file() else None, platform_env=platform_env,
                               identity_file=os.environ.get('DEMO_IDENTITY_FILE') or None,
                               images=os.environ.get('DEMO_IMAGES') or settings.get('RUNTIME_IMAGES') or settings.get('DEMO_IMAGES') or 'local',
                               build=os.environ.get('DEMO_BUILD', 'true') == 'true',
                               context=os.environ.get('NOA_K8S_PROFILE') or settings.get('NOA_K8S_PROFILE') or 'ioc-istio-qualification')
        config = Config.load(selected)
        # Explicit Make selectors have the same authority as editing setup.yaml.
        if adapter:
            if not readonly and mapped not in ('up', 'build') and adapter != config.data['adapter']:
                raise SetupError('selected adapter differs from this installation; change it with up')
            config.data['adapter'] = adapter
        if os.environ.get('DEMO_IMAGES'):
            config.data['application']['images'] = os.environ['DEMO_IMAGES']
        if os.environ.get('DEMO_BUILD'):
            config.data['application']['build'] = os.environ['DEMO_BUILD'] == 'true'
        if os.environ.get('DEMO_IDENTITY_FILE'):
            config.data['mas'].update(mode='existing', identity_file=str(Path(os.environ['DEMO_IDENTITY_FILE']).resolve()))
        if os.environ.get('DEMO_BOOTSTRAP') == 'no' and not os.environ.get('DEMO_IDENTITY_FILE'):
            config.data['application']['platform_only'] = True
        else:
            config.data['application'].pop('platform_only', None)
        result = ProfileSetup(config, progress=progress).run(mapped, recover_mas_id=os.environ.get('DEMO_RECOVER_MAS_ID'))
        if not readonly and mapped in ('up', 'build'):
            write_private(selected, yaml.safe_dump(config.data, sort_keys=False))
        return result


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if not argv:
        raise SetupError('application repository path required', 'arguments')
    if any(arg in ('help', '--help', '-h') for arg in argv[1:]):
        print('make demo name=noa adapter=envoy|shadi|openshell infra=docker|mini-kube action=up|down|build|verify|doctor|config|images|status|logs|port-forward')
        print('Uses ioc-scaling; native application recipes and verification stay in the demo repository.')
        return 0
    try:
        result = run(*argv)
        print(result.get('output') or json.dumps(result, indent=2))
        return 0
    except (SetupError, OSError, ValueError) as error:
        print('ioc-scaling: ' + (str(error) if isinstance(error, SetupError) else 'operation failed; check configuration and component health'), file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        return 130


if __name__ == '__main__':
    sys.exit(main())
