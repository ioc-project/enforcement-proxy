# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Adopt an explicitly selected native owner environment without moving its state.

The existing native controller verifies its volume and enrollment evidence. This
compatibility path preserves the environment filename, installation ID and daemon
volume; it never synthesizes a native locator or a registration receipt.
"""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re

from . import operations
from .config import document, text
from .errors import SetupError
from .identity import validate_identity
from .resources import LAUNCHER, PROXY, verify
from .state import locked, save


ACTIONS = {'proxy-up': 'up', 'proxy-down': 'down', 'status': 'status', 'logs': 'logs'}


def _reader(root):
    spec = importlib.util.spec_from_file_location('_ioc_native_storage', PROXY / 'scripts/runtime/native_storage.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.StateReader(root)


def _inputs(config, action):
    if config.data['infra'] != 'docker-compose' or action not in ACTIONS:
        raise SetupError('native runtime requires Docker and an explicit proxy action')
    proxy = config.data['proxy']
    owner = config.resolve(text(proxy.get('native_environment_file'), 'proxy.native_environment_file'))
    root = config.resolve(text(proxy.get('native_state_directory'), 'proxy.native_state_directory'))
    if root == Path('/'):
        raise SetupError('native runtime requires a private state directory')
    receipt_path = config.state / 'native-installation.json'
    receipt = document(receipt_path) if receipt_path.exists() else None
    if not owner.is_file():
        if action == 'proxy-up' or receipt is None:
            raise SetupError('native owner environment is missing; use its original owned scope')
        expected = dict(receipt)
        if (expected.get('environment_file') != str(owner) or expected.get('state_directory') != str(root)
                or expected.get('project') != proxy.get('project', config.data['name'])
                or expected.get('name') != config.data['name']):
            raise SetupError('native runtime scope differs from its receipt')
        files = proxy.get('compose_files', [])
        if not files or str(config.resolve(files[0]).parent) != expected.get('project_directory'):
            raise SetupError('native retirement Compose scope differs from its receipt')
        return expected, receipt
    values = operations.literal_env(owner)
    project = text(proxy.get('project', config.data['name']), 'proxy.project')
    if not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', project) or values.get('COMPOSE_PROJECT_NAME') != project:
        raise SetupError('native owner Compose project differs from the configured scope')
    if values.get('RUNTIME_ADAPTER') != config.data['adapter']:
        raise SetupError('native owner adapter differs from the configured adapter')
    native_root = Path(values.get('RUNTIME_STATE_DIRECTORY') or owner.parent / '.ioc-runtime')
    if not native_root.is_absolute() or native_root.resolve() != root:
        raise SetupError('native owner state directory differs from the configured scope')
    separator = values.get('COMPOSE_PATH_SEPARATOR', os.pathsep)
    if len(separator) != 1:
        raise SetupError('native Compose file separator is invalid')
    raw_files = values.get('COMPOSE_FILE', '').split(separator)
    if not raw_files or any(not path or not Path(path).is_absolute() for path in raw_files):
        raise SetupError('native compatibility requires explicit absolute Compose files')
    files = [str(Path(path).resolve()) for path in raw_files]
    if files != [str(config.resolve(path)) for path in proxy.get('compose_files', [])]:
        raise SetupError('native owner Compose files differ from the configured inputs')
    project_directory = str(Path(files[0]).parent)
    installation = values.get('RUNTIME_INSTALLATION_ID') or 'compose-' + hashlib.sha256(
        (project_directory + '\0' + str(owner)).encode()).hexdigest()[:20]
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', installation) or installation in ('.', '..'):
        raise SetupError('native owner installation ID is invalid')
    if action == 'proxy-up':
        identity = Path(values.get('RUNTIME_IDENTITY_FILE') or 'identities.yaml')
        identity = (owner.parent / identity).resolve() if not identity.is_absolute() else identity.resolve()
        if identity != config.identity_path:
            raise SetupError('native owner identity differs from the configured canonical identity')
        validate_identity(config, document(identity))
        if any(not Path(path).is_file() for path in files):
            raise SetupError('a native application Compose input is missing')
    expected = {'version': 1, 'name': config.data['name'], 'environment_file': str(owner),
                'state_directory': str(root), 'project': project, 'project_directory': project_directory,
                'installation': installation,
                'invocation_directory': str(config.resolve(proxy['native_invocation_directory']))
                    if proxy.get('native_invocation_directory') else (receipt or {}).get('invocation_directory')}
    if receipt is not None:
        compared = {key: value for key, value in receipt.items() if key != 'docker_engine_id'}
        if compared != expected:
            raise SetupError('native runtime scope differs from its receipt')
    return expected, receipt


def plan(config, action):
    expected, _ = _inputs(config, action)
    return {'action': action, 'name': config.data['name'], 'adapter': config.data['adapter'],
            'infra': config.data['infra'], 'steps': [{'operation': action, 'component': 'proxy',
            'environment_file': expected['environment_file'], 'state_directory': expected['state_directory'],
            'project': expected['project'], 'installation': expected['installation']}]}


def _verify_native(expected, receipt, action, engine):
    root = Path(expected['state_directory'])
    locator_path = root / 'native-controller.json'
    if not locator_path.exists():
        if action in ('proxy-down', 'logs') and receipt is None:
            raise SetupError('no owned native runtime evidence exists; refusing retirement or log access')
        return None
    try:
        reader = _reader(root)
        locator = reader.locator
        scope = hashlib.sha256((engine + '\0' + str(root)).encode()).hexdigest()
        if locator['engine_id'] != engine or locator['scope'] != scope:
            raise SetupError('native runtime belongs to a different Docker engine or state scope')
        # Reading the native manifest checks actual container/volume ownership,
        # including a stopped controller, before accepting a legacy deployment.
        manifest = reader.manifest()
        if manifest.get('version') != 1 or not isinstance(manifest.get('deployments'), list):
            raise SetupError('native enrollment inventory is invalid; recover its original state')
        candidates = [entry for entry in manifest['deployments'] if entry.get('project') == expected['project']]
        matching = [entry for entry in candidates if all(entry.get(key) == expected[key]
                    for key in ('project', 'project_directory', 'environment_file', 'installation'))]
        if len(candidates) != len(matching) or len(matching) > 1:
            raise SetupError('native project is enrolled by another owner environment or installation')
        if matching:
            invocation = matching[0].get('invocation_directory')
            if not isinstance(invocation, str) or not Path(invocation).is_absolute():
                raise SetupError('native enrollment lacks its original invocation directory; recover the original scope')
            if expected.get('invocation_directory') and expected['invocation_directory'] != invocation:
                raise SetupError('native invocation directory differs from its verified enrollment')
            expected['invocation_directory'] = invocation
        if action == 'proxy-down' and not matching and receipt is None:
            raise SetupError('no exact native enrollment evidence exists for retirement')
        return locator
    except SetupError:
        raise
    except (OSError, ValueError, KeyError, TypeError):
        raise SetupError('native controller ownership could not be verified; recover its original state') from None


def run(config, action, *, dry_run=False, tail=100):
    if dry_run:
        return plan(config, action)
    verify()
    # Separate lock directory also protects callers using this public operation
    # directly, without taking the Setup lifecycle lock twice.
    with locked(config.state / 'native-lifecycle'):
        expected, receipt = _inputs(config, action)
        engine = operations.docker_engine_id(config)
        if receipt is not None and receipt.get('docker_engine_id') != engine:
            raise SetupError('native installation receipt belongs to a different Docker engine')
        locator = _verify_native(expected, receipt, action, engine)
        if not expected.get('invocation_directory'):
            expected['invocation_directory'] = str(Path.cwd().resolve())
        environment = operations.environment()
        environment = {key: value for key, value in environment.items() if not key.startswith('COMPOSE_')}
        environment.update(RUNTIME_ENV=expected['environment_file'],
                           RUNTIME_STATE_DIRECTORY=expected['state_directory'],
                           RUNTIME_WAIT_TIMEOUT=str(config.data['proxy'].get('timeout', 180)),
                           DEV_BUILD='false', DEV_INFRA='docker')
        if not Path(expected['environment_file']).is_file():
            # Unenrollment uses only this original path's parent to select the
            # exact captured project when the protected source has disappeared.
            environment['COMPOSE_FILE'] = str(config.resolve(config.data['proxy']['compose_files'][0]))
        if action == 'logs':
            if type(tail) is not int or not 1 <= tail <= 10000 or locator is None:
                raise SetupError('native logs require an owned controller and tail between 1 and 10000')
            output = operations.execute(['docker', 'logs', '--tail', str(tail), locator['container']], environment=environment)
            return {'component': 'proxy', 'logs': output}
        if action in ('proxy-up', 'proxy-down') and receipt is None:
            save(config.state / 'native-installation.json', expected | {'docker_engine_id': engine})
        cwd = expected['invocation_directory']
        if action != 'proxy-up' and not Path(cwd).is_dir():
            cwd = str(config.state)
        output = operations.execute(['bash', str(LAUNCHER), ACTIONS[action]], environment=environment,
                                    cwd=cwd, timeout=config.data['proxy'].get('timeout', 180) + 90)
        if action == 'status':
            try:
                return json.loads(output)
            except ValueError:
                raise SetupError('native status returned invalid JSON', 'native_command') from None
        return {'name': config.data['name'], 'action': action, 'completed': True}
