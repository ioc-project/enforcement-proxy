#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Install the guard into one administrator-selected CNI conflist atomically.

The init barrier handles the interval before this installer converges: applications
cannot start without a signed receipt. Never guess a CNI file or edit other lists.
"""
import base64
import fcntl
import json
import os
from pathlib import Path
import stat
import sys
import tempfile
import time


def atomic(path, data, mode=0o600):
    path = Path(path)
    fd, temp = tempfile.mkstemp(prefix='.ioc-', dir=path.parent)
    try:
        os.fchmod(fd, mode)
        with os.fdopen(fd, 'wb') as output:
            output.write(data)
            output.flush()
            os.fsync(output.fileno())
        os.replace(temp, path)
    finally:
        Path(temp).unlink(missing_ok=True)


def remove(namespace, host=Path('/etc/cni/net.d'), owner=None):
    """Drop only one demo-owned guard entry after its installer and pods are gone."""
    with (host / 'cni.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        matches = []
        for path in sorted(host.glob('*.conflist')):
            current = path.read_bytes()
            config = json.loads(current)
            plugins = config['plugins']
            matches.extend((path, current, config, plugin) for plugin in plugins
                           if plugin.get('type') == 'ioc-node-guard')
        if not matches:
            return False
        if len(matches) != 1:
            raise ValueError('ambiguous node guard CNI entries')
        path, current, config, guard = matches[0]
        if (path.is_symlink() or guard.get('namespaces') != [namespace]
                or ('owner' in guard and guard['owner'] != owner)
                or guard.get('kubeconfig') != '/etc/cni/net.d/ioc-node-guard/kubeconfig'
                or guard.get('privateKey') != '/etc/cni/net.d/ioc-node-guard/seed'
                or len(config['plugins']) < 2):
            raise ValueError('node guard CNI entry is not owned exclusively by this demo')
        config['plugins'].remove(guard)
        if path.read_bytes() != current:
            raise RuntimeError('CNI conflist changed while removing the retired node guard')
        atomic(path, (json.dumps(config, indent=2) + '\n').encode(),
               stat.S_IMODE(path.stat().st_mode))
        return True


def reconcile(host=Path('/host/etc/cni/net.d'), binary_dir=Path('/host/opt/cni/bin'),
              settings=Path('/config/plugin.json'), credentials=Path('/var/run/secrets/kubernetes.io/serviceaccount'),
              seed_file=Path('/credentials/seed'), binary=Path('/usr/local/bin/ioc-node-guard'),
              readiness=Path('/tmp/ready')):
    # All conflists share the same binary and credentials. Serialize with removal too.
    with (host / 'cni.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        reconcile_locked(host, binary_dir, settings, credentials, seed_file, binary, readiness)


def reconcile_locked(host, binary_dir, settings, credentials, seed_file, binary, readiness):
    source = json.loads(settings.read_text())
    name = os.environ['CNI_CONFLIST']
    if Path(name).name != name or not name.endswith('.conflist'):
        raise ValueError('CNI_CONFLIST must name exactly one conflist')
    conflist = host / name
    current = conflist.read_bytes()
    config = json.loads(current)
    if not isinstance(config.get('plugins'), list) or not config['plugins']:
        raise ValueError('a primary chained CNI is required')
    if config.get('cniVersion') not in ('0.4.0', '1.0.0', '1.1.0'):
        raise ValueError('unsupported CNI version; selected conflist left unchanged')
    owner = source.get('owner')
    if not isinstance(owner, str) or not owner.strip():
        raise ValueError('node guard owner required')
    entries = [(path, plugin) for path in sorted(host.glob('*.conflist'))
               for plugin in json.loads(path.read_bytes()).get('plugins', [])
               if plugin.get('type') == 'ioc-node-guard']
    if len(entries) > 1:
        raise ValueError('ambiguous existing node guard entries')
    if entries and (entries[0][0] != conflist or entries[0][1].get('owner') != owner):
        raise ValueError('node guard belongs to another or unknown owner/conflist; '
                         'retire the existing installation before replacing it')
    if conflist.is_symlink():
        raise ValueError('selected CNI conflist must not be a symlink')
    owned = host / 'ioc-node-guard'
    owned.mkdir(mode=0o700, exist_ok=True)
    os.chmod(owned, 0o700)
    seed = seed_file.read_bytes().strip()
    if len(base64.b64decode(seed, validate=True)) != 32:
        raise ValueError('node key must be a base64 Ed25519 seed')
    atomic(owned / 'seed', seed)
    atomic(owned / 'token', (credentials / 'token').read_bytes())
    atomic(owned / 'ca.crt', (credentials / 'ca.crt').read_bytes(), 0o644)
    api_host = os.environ['KUBERNETES_SERVICE_HOST']
    if ':' in api_host:
        api_host = '[' + api_host + ']'
    kubeconfig = {
        'apiVersion': 'v1', 'kind': 'Config', 'current-context': 'node-guard',
        'clusters': [{'name': 'cluster', 'cluster': {
            'server': 'https://' + api_host + ':' + os.environ.get('KUBERNETES_SERVICE_PORT_HTTPS', '443'),
            'certificate-authority': '/etc/cni/net.d/ioc-node-guard/ca.crt'}}],
        'users': [{'name': 'guard', 'user': {'tokenFile': '/etc/cni/net.d/ioc-node-guard/token'}}],
        'contexts': [{'name': 'node-guard', 'context': {'cluster': 'cluster', 'user': 'guard'}}],
    }
    atomic(owned / 'kubeconfig', json.dumps(kubeconfig).encode())
    binary_data = binary.read_bytes()
    target = binary_dir / 'ioc-node-guard'
    if not target.exists() or target.read_bytes() != binary_data:
        atomic(target, binary_data, 0o755)
    source['installerImages'] = list(dict.fromkeys([*source.get('installerImages', []), os.environ['GUARD_IMAGE']]))
    source.update(guardImage=os.environ['GUARD_IMAGE'], type='ioc-node-guard', kubeconfig='/etc/cni/net.d/ioc-node-guard/kubeconfig',
                  privateKey='/etc/cni/net.d/ioc-node-guard/seed')
    # Remain last when another trusted node agent adds its own CNI entry.
    config['plugins'] = [p for p in config['plugins'] if p.get('type') != 'ioc-node-guard'] + [source]
    if config != json.loads(current):
        backup = owned / (name + '.before-guard')
        if not backup.exists():
            atomic(backup, current)
        atomic(conflist, (json.dumps(config, indent=2) + '\n').encode(), 0o644)
    readiness.touch()


if __name__ == '__main__' and len(sys.argv) in (3, 4) and sys.argv[1] == 'remove':
    if remove(sys.argv[2], owner=sys.argv[3] if len(sys.argv) == 4 else None):
        print('Removed retired node guard from the Minikube CNI chain', flush=True)
elif __name__ == '__main__':
    while True:
        try:
            reconcile()
        except Exception as error:
            Path('/tmp/ready').unlink(missing_ok=True)
            print('node guard installer unavailable: ' + str(error), flush=True)
        time.sleep(10)
