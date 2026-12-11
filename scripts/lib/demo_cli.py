# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Invoke the installed public setup package without repository import fallbacks."""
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
    if probe.returncode or not probe.stdout.strip().isdigit() or int(probe.stdout.strip()) < 2:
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
    argv = [sys.executable, '-I', '-m', 'ioc_proxy_cli', '--json', '--non-interactive',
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
    """Atomically write generated JSON inputs with owner-only permissions."""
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
