# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Dispatch private qualification stages against the installed enforcement package."""
from importlib import metadata
from contextlib import contextmanager
import fcntl
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


class DemoCLIError(RuntimeError):
    def __init__(self, code, message):
        self.code = code
        super().__init__(f'ioc-proxy-cli [{code}]: {message}')


def require_installed():
    try:
        version = metadata.version('ioc-proxy-cli')
    except metadata.PackageNotFoundError:
        raise DemoCLIError('cli_not_installed',
            'Install the ioc-proxy-cli package in this Python environment before running the demo '
            '(development: python -m pip install -e ./cli).') from None
    # Check the same isolated interpreter used for invocation. A source tree on
    # PYTHONPATH must not qualify an older package actually installed in the venv.
    try:
        probe = subprocess.run([sys.executable, '-I', '-c',
            'import ioc_proxy_cli; print(getattr(ioc_proxy_cli, "LIFECYCLE_CONTRACT_VERSION", 0))'],
            text=True, capture_output=True, timeout=15)
    except (OSError, subprocess.SubprocessError):
        raise DemoCLIError('cli_incompatible', 'Could not verify the installed CLI in this Python environment.') from None
    if probe.returncode or not probe.stdout.strip().isdigit() or int(probe.stdout.strip()) < 5:
        raise DemoCLIError('cli_incompatible',
            'The installed CLI is older than this demo lifecycle. Reinstall the current package '
            'in this Python environment before running the demo (python -m pip install -e ./cli).')
    return version


@contextmanager
def operation_lock(directory):
    """Serialize owner input generation and the complete native application handoff."""
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    path = directory / '.demo-operation.lock'
    if path.is_symlink():
        raise DemoCLIError('ownership_conflict', 'Demo operation lock must not be a symlink')
    with path.open('a+b') as stream:
        os.fchmod(stream.fileno(), 0o600)
        try:
            fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise DemoCLIError('operation_locked', 'another demo operation owns this profile; retry after it finishes') from None
        yield


def invoke(config_path, action, *, options=(), environment=None):
    require_installed()
    env = dict(os.environ if environment is None else environment)
    # An installed editable package is supported; PYTHONPATH source fallbacks are not.
    env.pop('PYTHONPATH', None)
    argv = [sys.executable, '-I', str(Path(__file__).resolve().parents[2] / 'qualification/runner.py'),
            '--config', str(Path(config_path).resolve()), action, *map(str, options)]
    result = subprocess.run(argv, text=True, capture_output=True, env=env)
    try:
        envelope = json.loads(result.stdout)
        if not isinstance(envelope, dict) or type(envelope.get('ok')) is not bool:
            raise ValueError()
    except (ValueError, TypeError):
        raise DemoCLIError('cli_protocol', 'Installed CLI did not return its JSON result; '
                           'check the package installation in this Python environment.') from None
    if not envelope['ok']:
        error = envelope.get('error', {})
        raise DemoCLIError(error.get('code', 'cli_failed'), error.get('message', 'CLI operation failed'))
    if result.returncode:
        raise DemoCLIError('cli_failed', 'Installed CLI exited unsuccessfully')
    return envelope['data']


def write_private(path, value):
    """Atomically write generated inputs with owner-only permissions."""
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if path.is_symlink():
        raise ValueError('Generated CLI input must not be a symlink: ' + str(path))
    encoded = value if isinstance(value, str) else json.dumps(value, sort_keys=True, indent=2) + '\n'
    fd, temporary = tempfile.mkstemp(prefix='.' + path.name, dir=path.parent)
    try:
        with os.fdopen(fd, 'w') as stream:
            stream.write(encoded)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def onboarding(path, name, runtime, *, adapter=None, fabric=None, identity=None, registration=None,
               proxy=None, platform=None, ce=None):
    """Merge one discovery step into the installation's private v2 document."""
    import yaml

    class UniqueLoader(yaml.SafeLoader):
        def construct_mapping(self, node, deep=False):
            mapping = super().construct_mapping(node, deep=deep)
            if len(mapping) != len(node.value) or not all(isinstance(key, str) for key in mapping):
                raise yaml.YAMLError('invalid or duplicate field')
            return mapping

    path = Path(path)
    if path.is_symlink():
        raise ValueError('Onboarding input must not be a symlink')
    scope = dict(runtime, lifecycle='staged')
    data = dict(version=2, name=name, runtime=scope, proxy={'adapter': 'envoy'}, fabric={}, mas={'mode': 'existing'})
    if path.is_file():
        try:
            previous = yaml.load(path.read_text(), Loader=UniqueLoader)
        except yaml.YAMLError:
            raise ValueError('Invalid generated onboarding document') from None
        if (not isinstance(previous, dict) or previous.get('version') != 2 or previous.get('name') != name
                or any(not isinstance(previous.get(key), dict) for key in ('runtime', 'proxy', 'fabric', 'mas'))
                or not isinstance(previous.get('ce', {}), dict)
                or any(previous['runtime'].get(k) != v for k, v in scope.items() if k != 'files')):
            raise ValueError('Onboarding document belongs to a different installation')
        data = previous
        data['runtime'].update(scope)
    if adapter:
        data['proxy']['adapter'] = adapter
    if proxy is not None:
        data['proxy'] = dict(proxy, adapter=adapter)
    if platform is not None:
        data['platform'] = platform
    if ce is not None:
        data.setdefault('ce', {}).update(ce)
    if fabric:
        data['fabric'].update(fabric)
    if identity is not None:
        selected = str(identity)
        if registration is not None or selected != data['mas'].get('identity_file'):
            data['mas'] = dict(mode='existing', identity_file=selected)
            for group in ('agents', 'providers', 'mcp_servers'):
                data.pop(group, None)
    if registration is not None:
        data['mas'].update(mode='register', name=registration['name'])
        if 'description' in registration:
            data['mas']['description'] = registration['description']
        kube = scope['type'] == 'kubernetes'
        selector = 'deployment' if kube else 'service'
        prefix = ('kubernetes:' + scope['namespace'] + '/Deployment:' if kube
                  else 'compose:' + scope['project'] + '/service:')
        for group in ('agents', 'mcp_servers', 'providers'):
            if group not in registration:
                continue
            data[group] = []
            for member in registration[group]:
                item = dict(member)
                if group != 'providers':
                    ref = item.pop('workload_ref')
                    if not ref.startswith(prefix) or not ref[len(prefix):] or '/' in ref[len(prefix):]:
                        raise ValueError('Member belongs to another deployment scope')
                    item[selector] = ref[len(prefix):]
                data[group].append(item)
    encoded = yaml.safe_dump(data, sort_keys=False)
    if not path.is_file() or path.stat().st_mode & 0o077 or path.read_text() != encoded:
        write_private(path, encoded)
    return path
