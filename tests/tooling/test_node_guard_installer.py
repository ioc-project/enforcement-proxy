# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
import base64
from concurrent.futures import ThreadPoolExecutor, TimeoutError
import fcntl
import importlib.util
import json
import os
from pathlib import Path
import shlex
import tempfile
import threading
import unittest
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location('node_guard_install', Path(__file__).resolve().parents[2] / 'deployments/node-guard/install.py')
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)
transition_spec = importlib.util.spec_from_file_location(
    'node_guard_transition', Path(__file__).resolve().parents[2] / 'scripts/lib/node_guard_transition.py')
transition = importlib.util.module_from_spec(transition_spec)
transition_spec.loader.exec_module(transition)

class NodeGuardInstallerTests(unittest.TestCase):
    def setUp(self):
        # API ownership is exercised separately; these tests isolate node state.
        self.claim = patch.object(installer, 'claim_cluster').start()
        self.addCleanup(patch.stopall)

    def test_transition_drains_the_owned_installer_before_editing_the_node(self):
        meta = {'name': 'demo-guard', 'namespace': 'operator', 'uid': 'guard-uid', 'resourceVersion': '12',
                'annotations': {'meta.helm.sh/release-name': 'demo', 'meta.helm.sh/release-namespace': 'operator'}}
        states = iter([[{'metadata': meta}], []])
        cluster = Mock(context='ioc-noa-test')

        def kubectl(verb, resource, *args, **kwargs):
            if resource == 'lease':
                return ''
            if verb == 'delete':
                self.assertEqual(json.loads(kwargs['data'])['preconditions'], {'uid': 'guard-uid', 'resourceVersion': '12'})
                return ''
            items = {'nodes': lambda: [{'metadata': {'name': cluster.context}}],
                     'pods': lambda: [], 'daemonsets': lambda: next(states)}
            return json.dumps({'items': items[resource]()})

        cluster.kubectl.side_effect = kubectl

        def command(*args):
            self.assertEqual(args[:5], ('minikube', 'ssh', '-p', cluster.context, '--'))
            self.assertEqual(shlex.split(args[-1])[-3:], ['remove', 'team', 'operator/demo'])
            self.assertEqual(cluster.kubectl.call_args.args[:2], ('get', 'pods'))
            self.assertEqual(cluster.kubectl.call_args_list[4].args[:2], ('delete', '--raw'))
            return ''

        transition.retire(cluster, command, 'team', 'operator', 'demo')

    def test_transition_refuses_to_remove_guard_for_a_live_pod(self):
        cluster = Mock(context='ioc-noa-test')
        cluster.kubectl.side_effect = [
            json.dumps({'items': [{'metadata': {'name': cluster.context}}]}),
            json.dumps({'items': [{'metadata': {'annotations': {'ioc.cisco.com/node-guard': 'shadi-ipc'}},
                                   'status': {'phase': 'Running'}}]}),
        ]
        command = Mock()
        with self.assertRaisesRegex(ValueError, 'protected Pods'):
            transition.retire(cluster, command, 'team', 'operator', 'demo')
        command.assert_not_called()

    def test_transition_releases_claim_only_after_successful_owned_node_cleanup(self):
        for owner, fail in (('operator/demo', False), ('operator/demo', True), ('operator/foreign', False)):
            with self.subTest(owner=owner, failure=fail):
                cluster = Mock(context='ioc-noa-test')
                claim = {'metadata': {'uid': 'claim-uid', 'resourceVersion': '7'},
                         'spec': {'holderIdentity': owner}}
                events = []

                def kubectl(verb, resource, *args, **kwargs):
                    if resource == 'lease':
                        return json.dumps(claim)
                    if verb == 'delete':
                        events.append('release')
                        self.assertEqual(json.loads(kwargs['data'])['preconditions'],
                                         {'uid': 'claim-uid', 'resourceVersion': '7'})
                        return ''
                    return json.dumps({'items': [{'metadata': {'name': cluster.context}}]
                                       if resource == 'nodes' else []})

                def command(*args):
                    events.append('cleanup')
                    if fail:
                        raise RuntimeError('cleanup failed')
                    return ''

                cluster.kubectl.side_effect = kubectl
                if owner != 'operator/demo':
                    with self.assertRaisesRegex(ValueError, 'cluster claim belongs'):
                        transition.retire(cluster, command, 'team', 'operator', 'demo')
                    self.assertEqual(events, [])
                elif fail:
                    with self.assertRaisesRegex(RuntimeError, 'cleanup failed'):
                        transition.retire(cluster, command, 'team', 'operator', 'demo')
                    self.assertEqual(events, ['cleanup'])
                else:
                    transition.retire(cluster, command, 'team', 'operator', 'demo')
                    self.assertEqual(events, ['cleanup', 'release'])

    def test_remove_retains_current_chain_and_is_retryable(self):
        with tempfile.TemporaryDirectory() as directory:
            host = Path(directory)
            guard = {
                'type': 'ioc-node-guard',
                'namespaces': ['team'],
                'kubeconfig': '/etc/cni/net.d/ioc-node-guard/kubeconfig',
                'privateKey': '/etc/cni/net.d/ioc-node-guard/seed',
            }
            plugins = [{'type': 'calico'}, {'type': 'portmap'}, {'type': 'istio-cni'}]
            selected = host / '10-test.conflist'
            selected.write_text(json.dumps({'cniVersion': '1.0.0', 'plugins': plugins + [guard]}))
            self.assertTrue(installer.remove('team', host=host))
            self.assertEqual(json.loads(selected.read_text())['plugins'], plugins)
            saved = selected.read_bytes()
            self.assertFalse(installer.remove('team', host=host))
            self.assertEqual(selected.read_bytes(), saved)

    def test_remove_does_not_touch_a_shared_or_ambiguous_guard(self):
        for entries in (
            [{'namespaces': ['team', 'other']}],
            [{'namespaces': ['team']}, {'namespaces': ['team']}],
        ):
            with self.subTest(entries=entries), tempfile.TemporaryDirectory() as directory:
                host = Path(directory)
                selected = host / '10-test.conflist'
                guard = {'type': 'ioc-node-guard',
                         'kubeconfig': '/etc/cni/net.d/ioc-node-guard/kubeconfig',
                         'privateKey': '/etc/cni/net.d/ioc-node-guard/seed'}
                selected.write_text(json.dumps({'cniVersion': '1.0.0', 'plugins': [
                    {'type': 'calico'}, *[{**guard, **entry} for entry in entries]]}))
                saved = selected.read_bytes()
                with self.assertRaises(ValueError):
                    installer.remove('team', host=host)
                self.assertEqual(selected.read_bytes(), saved)

    def test_install_is_idempotent_preserves_primary_and_refreshes_private_token(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            host, binaries, credentials = (root / name for name in ('host', 'bin', 'credentials'))
            for path in (host, binaries, credentials): path.mkdir()
            original = {'cniVersion': '1.0.0', 'name': 'network', 'plugins': [{'type': 'calico'}, {'type': 'istio-cni'}]}
            (host / '10-network.conflist').write_text(json.dumps(original))
            settings, seed, binary, ready = (root / name for name in ('settings.json', 'seed', 'binary', 'ready'))
            settings.write_text(json.dumps({'owner': 'operator/demo', 'namespaces': ['team'], 'dns': [], 'transportImages': ['pinned']}))
            seed.write_bytes(base64.b64encode(bytes(32)))
            binary.write_bytes(b'isolated binary fixture')
            (credentials / 'token').write_text('first'); (credentials / 'ca.crt').write_text('ca')
            args = dict(host=host, binary_dir=binaries, settings=settings, credentials=credentials,
                        seed_file=seed, binary=binary, readiness=ready)
            environment = {'CNI_CONFLIST': '10-network.conflist', 'KUBERNETES_SERVICE_HOST': '10.96.0.1', 'GUARD_IMAGE': 'guard-digest'}
            with patch.dict(os.environ, environment):
                installer.reconcile(**args)
                installed = json.loads((host / '10-network.conflist').read_text())
                self.assertEqual(installed['plugins'][:-1], original['plugins'])
                self.assertEqual(installed['plugins'][-1]['type'], 'ioc-node-guard')
                self.assertEqual(installed['plugins'][-1]['owner'], 'operator/demo')
                first = (host / '10-network.conflist').read_bytes()
                (credentials / 'token').write_text('renewed')
                installer.reconcile(**args)
                self.assertEqual((host / '10-network.conflist').read_bytes(), first)
                self.assertEqual((host / 'ioc-node-guard/token').read_text(), 'renewed')
                self.assertEqual((host / 'ioc-node-guard/token').stat().st_mode & 0o777, 0o600)
                self.assertEqual(json.loads((host / 'ioc-node-guard/10-network.conflist.before-guard').read_text()), original)
                with patch.dict(os.environ, {'CNI_CONFLIST': '../other.conflist'}):
                    with self.assertRaises(ValueError): installer.reconcile(**args)
                self.assertEqual((host / '10-network.conflist').read_bytes(), first)

    def test_unsupported_chain_cannot_change_host_files(self):
        for version in ('0.3.1', '', '9.0.0'):
            with self.subTest(version=version), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                host = root / 'host'; host.mkdir()
                source = root / 'settings.json'; source.write_text('{"owner":"operator/demo"}')
                selected = host / '10-test.conflist'
                original = json.dumps({'cniVersion': version, 'plugins': [{'type': 'calico'}]}).encode()
                selected.write_bytes(original)
                with patch.dict(os.environ, {'CNI_CONFLIST': selected.name}):
                    with self.assertRaisesRegex(ValueError, 'unsupported CNI version'):
                        installer.reconcile(host=host, settings=source, binary_dir=root / 'bin')
                self.assertEqual(selected.read_bytes(), original)
                self.assertEqual(set(host.iterdir()), {selected})
                self.claim.assert_not_called()

    def test_conflicting_owner_or_conflist_cannot_change_installed_files(self):
        for conflict in ('owner', 'owner_same_scope', 'conflist', 'legacy', 'duplicate'):
            with self.subTest(conflict=conflict), tempfile.TemporaryDirectory() as directory:
                host, args, env = self.installation(Path(directory))
                with patch.dict(os.environ, env):
                    installer.reconcile(**args)
                    selected = host / env['CNI_CONFLIST']
                    if conflict == 'legacy':
                        config = json.loads(selected.read_text())
                        del config['plugins'][-1]['owner']
                        selected.write_text(json.dumps(config))
                    if conflict in ('conflist', 'duplicate'):
                        other = host / '20-other.conflist'
                        other.write_text(selected.read_text() if conflict == 'duplicate' else
                                         json.dumps({'cniVersion': '1.0.0', 'plugins': [{'type': 'bridge'}]}))
                    before = self.installed_files(host, args['binary_dir'])
                    source = json.loads(args['settings'].read_text())
                    if conflict.startswith('owner'):
                        source['owner'] = 'operator/other'
                        if conflict == 'owner':
                            source['namespaces'] = ['other']
                    args['settings'].write_text(json.dumps(source))
                    args['seed_file'].write_bytes(base64.b64encode(bytes([1]) * 32))
                    (args['credentials'] / 'token').write_text('other token')
                    args['binary'].write_bytes(b'other binary')
                    with patch.dict(os.environ, {'CNI_CONFLIST': '20-other.conflist'} if conflict == 'conflist' else {}):
                        with self.assertRaises(ValueError):
                            installer.reconcile(**args)
                    self.assertEqual(self.installed_files(host, args['binary_dir']), before)

    def test_reconcile_waits_for_the_shared_retirement_lock(self):
        with tempfile.TemporaryDirectory() as directory:
            host, args, env = self.installation(Path(directory))
            with patch.dict(os.environ, env), ThreadPoolExecutor(max_workers=1) as pool:
                with (host / 'cni.lock').open('a') as lock:
                    fcntl.flock(lock, fcntl.LOCK_EX)
                    before = self.installed_files(host, args['binary_dir'])
                    future = pool.submit(installer.reconcile, **args)
                    with self.assertRaises(TimeoutError):
                        future.result(timeout=0.1)
                    self.assertEqual(self.installed_files(host, args['binary_dir']), before)
                future.result(timeout=5)

    def test_simultaneous_first_installers_have_only_one_owner(self):
        with tempfile.TemporaryDirectory() as directory:
            host, first, env = self.installation(Path(directory))
            second = dict(first, settings=Path(directory) / 'other.json',
                          seed_file=Path(directory) / 'other-seed', binary=Path(directory) / 'other-binary')
            second['settings'].write_text(json.dumps({'owner': 'operator/other', 'namespaces': ['other']}))
            second['seed_file'].write_bytes(base64.b64encode(bytes([1]) * 32))
            second['binary'].write_bytes(b'other binary')
            start = threading.Barrier(2)

            def install(args):
                start.wait(timeout=5)
                try:
                    installer.reconcile(**args)
                    return args
                except ValueError:
                    return None

            with patch.dict(os.environ, env), ThreadPoolExecutor(max_workers=2) as pool:
                results = list(pool.map(install, [first, second]))
            winners = [args for args in results if args is not None]
            self.assertEqual(len(winners), 1)
            winner = winners[0]
            guard = json.loads((host / env['CNI_CONFLIST']).read_text())['plugins'][-1]
            self.assertEqual(guard['owner'], json.loads(winner['settings'].read_text())['owner'])
            self.assertEqual((host / 'ioc-node-guard/seed').read_bytes(), winner['seed_file'].read_bytes())
            self.assertEqual((winner['binary_dir'] / 'ioc-node-guard').read_bytes(), winner['binary'].read_bytes())

    def test_owner_can_update_configuration_and_retire_before_replacement(self):
        with tempfile.TemporaryDirectory() as directory:
            host, args, env = self.installation(Path(directory))
            with patch.dict(os.environ, env):
                installer.reconcile(**args)
                args['settings'].write_text(json.dumps({'owner': 'operator/demo', 'namespaces': ['updated']}))
                installer.reconcile(**args)
                before = self.installed_files(host, args['binary_dir'])
                for owner in (None, 'operator/other'):
                    with self.assertRaisesRegex(ValueError, 'not owned exclusively'):
                        installer.remove('updated', host=host, owner=owner)
                    self.assertEqual(self.installed_files(host, args['binary_dir']), before)
                self.assertTrue(installer.remove('updated', host=host, owner='operator/demo'))
                args['settings'].write_text(json.dumps({'owner': 'operator/other', 'namespaces': ['other']}))
                installer.reconcile(**args)
            self.assertEqual(json.loads((host / env['CNI_CONFLIST']).read_text())['plugins'][-1]['owner'],
                             'operator/other')

    def test_missing_owner_does_not_write_guard_files(self):
        with tempfile.TemporaryDirectory() as directory:
            host, args, env = self.installation(Path(directory))
            args['settings'].write_text('{}')
            with patch.dict(os.environ, env), self.assertRaisesRegex(ValueError, 'owner required'):
                installer.reconcile(**args)
            self.assertFalse((host / 'ioc-node-guard').exists())
            self.assertEqual(list(args['binary_dir'].iterdir()), [])

    def test_cluster_claim_failure_prevents_all_host_writes(self):
        for error in (ValueError('foreign owner'), OSError('API unavailable')):
            with self.subTest(error=error), tempfile.TemporaryDirectory() as directory:
                host, args, env = self.installation(Path(directory))
                before = self.installed_files(host, args['binary_dir'])
                self.claim.side_effect = error
                with patch.dict(os.environ, env), self.assertRaises(type(error)):
                    installer.reconcile(**args)
                self.assertEqual(self.installed_files(host, args['binary_dir']), before)

    def test_invalid_installation_does_not_reserve_cluster_ownership(self):
        for invalid in ('seed', 'missing-seed', 'conflist', 'version', 'namespaces', 'binary', 'token'):
            with self.subTest(invalid=invalid), tempfile.TemporaryDirectory() as directory:
                host, args, env = self.installation(Path(directory))
                if invalid == 'seed':
                    args['seed_file'].write_bytes(base64.b64encode(b'too short'))
                elif invalid == 'missing-seed':
                    args['seed_file'].unlink()
                elif invalid == 'conflist':
                    env['CNI_CONFLIST'] = '../other.conflist'
                elif invalid == 'version':
                    (host / env['CNI_CONFLIST']).write_text('{"cniVersion":"0.3.1","plugins":[{"type":"bridge"}]}')
                elif invalid == 'namespaces':
                    args['settings'].write_text('{"owner":"operator/demo","namespaces":[]}')
                elif invalid == 'binary':
                    args['binary'].write_bytes(b'')
                else:
                    (args['credentials'] / 'token').write_bytes(b'')
                before = self.installed_files(host, args['binary_dir'])
                with patch.dict(os.environ, env), self.assertRaises((ValueError, OSError)):
                    installer.reconcile(**args)
                self.claim.assert_not_called()
                self.assertEqual(self.installed_files(host, args['binary_dir']), before)

    def test_preflight_is_rechecked_under_the_node_lock(self):
        with tempfile.TemporaryDirectory() as directory:
            host, args, env = self.installation(Path(directory))
            self.claim.side_effect = lambda *unused: args['seed_file'].write_bytes(base64.b64encode(b'changed'))
            with patch.dict(os.environ, env), self.assertRaisesRegex(ValueError, 'seed'):
                installer.reconcile(**args)
            self.assertFalse((host / 'ioc-node-guard').exists())
            self.assertEqual(list(args['binary_dir'].iterdir()), [])

    def test_legacy_retirement_recovers_from_interruption(self):
        for stage in ('before-entry-removal', 'after-entry-removal', 'partial-credentials'):
            with self.subTest(stage=stage), tempfile.TemporaryDirectory() as directory:
                host, args, env = self.installation(Path(directory))
                selected = host / env['CNI_CONFLIST']
                owned = host / 'ioc-node-guard'
                with patch.dict(os.environ, env):
                    installer.reconcile(**args)
                config = json.loads(selected.read_text())
                del config['plugins'][-1]['owner']
                selected.write_text(json.dumps(config))
                (owned / 'owner.json').unlink()
                atomic = installer.atomic

                def interrupted_write(path, *args):
                    if path == selected:
                        raise OSError('interrupted entry removal')
                    return atomic(path, *args)

                def interrupted_cleanup(path):
                    if stage == 'partial-credentials':
                        (path / 'seed').unlink()
                        (path / 'token').unlink()
                    raise OSError('interrupted cleanup')

                target = 'atomic' if stage == 'before-entry-removal' else 'clear_owned_files'
                fault = interrupted_write if stage == 'before-entry-removal' else interrupted_cleanup
                with patch.object(installer, target, side_effect=fault), self.assertRaisesRegex(OSError, 'interrupted'):
                    installer.remove('team', host=host, owner='operator/demo')
                self.assertTrue(json.loads((owned / 'owner.json').read_text())['retiring'])
                before = self.installed_files(host, args['binary_dir'])
                with self.assertRaisesRegex(ValueError, 'not owned exclusively'):
                    installer.remove('team', host=host, owner='operator/other')
                with patch.dict(os.environ, env), self.assertRaises(ValueError):
                    installer.reconcile(**args)
                self.assertEqual(self.installed_files(host, args['binary_dir']), before)
                self.assertTrue(installer.remove('team', host=host, owner='operator/demo'))
                for name in ('seed', 'token', 'ca.crt', 'kubeconfig', 'owner.json'):
                    self.assertFalse((owned / name).exists())
                self.assertEqual(json.loads(selected.read_text())['plugins'], [{'type': 'bridge'}])
                self.assertFalse(installer.remove('team', host=host, owner='operator/demo'))

    def test_rewritten_conflist_keeps_persistent_owner_until_retirement(self):
        with tempfile.TemporaryDirectory() as directory:
            host, args, env = self.installation(Path(directory))
            selected = host / env['CNI_CONFLIST']
            primary = selected.read_bytes()
            with patch.dict(os.environ, env):
                installer.reconcile(**args)
                selected.write_bytes(primary)
                before = self.installed_files(host, args['binary_dir'])
                source = args['settings'].read_bytes()
                args['settings'].write_text('{"owner":"operator/other","namespaces":["team"]}')
                with self.assertRaisesRegex(ValueError, 'persistent node guard ownership'):
                    installer.reconcile(**args)
                self.assertEqual(self.installed_files(host, args['binary_dir']), before)
                args['settings'].write_bytes(source)
                installer.reconcile(**args)
                self.assertEqual(json.loads(selected.read_bytes())['plugins'][-1]['owner'], 'operator/demo')
                selected.write_bytes(primary)
                self.assertTrue(installer.remove('team', host=host, owner='operator/demo'))
                self.assertFalse((host / 'ioc-node-guard/owner.json').exists())
                self.assertFalse((host / 'ioc-node-guard/token').exists())
                self.assertEqual(selected.read_bytes(), primary)

    def test_legacy_entry_cannot_be_adopted_by_adding_owner(self):
        with tempfile.TemporaryDirectory() as directory:
            host, args, env = self.installation(Path(directory))
            with patch.dict(os.environ, env):
                installer.reconcile(**args)
                (host / 'ioc-node-guard/owner.json').unlink()
                before = self.installed_files(host, args['binary_dir'])
                with self.assertRaisesRegex(ValueError, 'legacy node guard'):
                    installer.reconcile(**args)
                self.assertEqual(self.installed_files(host, args['binary_dir']), before)

    @staticmethod
    def installed_files(host, binary_dir):
        return {str(path): (path.read_bytes(), path.stat().st_mode)
                for root in (host, binary_dir) for path in root.rglob('*') if path.is_file()}

    @staticmethod
    def installation(root):
        host, binaries, credentials = (root / name for name in ('host', 'bin', 'credentials'))
        for path in (host, binaries, credentials):
            path.mkdir()
        (host / '10-network.conflist').write_text(json.dumps({'cniVersion': '1.0.0', 'plugins': [{'type': 'bridge'}]}))
        settings, seed, binary, ready = (root / name for name in ('settings.json', 'seed', 'binary', 'ready'))
        settings.write_text(json.dumps({'owner': 'operator/demo', 'namespaces': ['team']}))
        seed.write_bytes(base64.b64encode(bytes(32)))
        binary.write_bytes(b'isolated binary fixture')
        (credentials / 'token').write_text('token')
        (credentials / 'ca.crt').write_text('ca')
        return host, dict(host=host, binary_dir=binaries, settings=settings, credentials=credentials,
                          seed_file=seed, binary=binary, readiness=ready), {
            'CNI_CONFLIST': '10-network.conflist', 'KUBERNETES_SERVICE_HOST': '10.96.0.1', 'GUARD_IMAGE': 'guard-digest'}
