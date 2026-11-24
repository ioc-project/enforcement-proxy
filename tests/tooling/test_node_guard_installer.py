# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
import base64
import importlib.util
import json
import os
from pathlib import Path
import tempfile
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
    def test_transition_drains_the_owned_installer_before_editing_the_node(self):
        meta = {'name': 'demo-guard', 'namespace': 'operator', 'uid': 'guard-uid', 'resourceVersion': '12',
                'annotations': {'meta.helm.sh/release-name': 'demo', 'meta.helm.sh/release-namespace': 'operator'}}
        states = iter([[{'metadata': meta}], []])
        cluster = Mock(context='ioc-noa-test')

        def kubectl(verb, resource, *args, **kwargs):
            if verb == 'delete':
                self.assertEqual(json.loads(kwargs['data'])['preconditions'], {'uid': 'guard-uid', 'resourceVersion': '12'})
                return ''
            items = {'nodes': lambda: [{'metadata': {'name': cluster.context}}],
                     'pods': lambda: [], 'daemonsets': lambda: next(states)}
            return json.dumps({'items': items[resource]()})

        cluster.kubectl.side_effect = kubectl

        def command(*args):
            self.assertEqual(args[:5], ('minikube', 'ssh', '-p', cluster.context, '--'))
            self.assertEqual(cluster.kubectl.call_args.args[:2], ('get', 'pods'))
            self.assertEqual(cluster.kubectl.call_args_list[3].args[:2], ('delete', '--raw'))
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
            settings.write_text(json.dumps({'namespaces': ['team'], 'dns': [], 'transportImages': ['pinned']}))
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
                source = root / 'settings.json'; source.write_text('{}')
                selected = host / '10-test.conflist'
                original = json.dumps({'cniVersion': version, 'plugins': [{'type': 'calico'}]}).encode()
                selected.write_bytes(original)
                with patch.dict(os.environ, {'CNI_CONFLIST': selected.name}):
                    with self.assertRaisesRegex(ValueError, 'unsupported CNI version'):
                        installer.reconcile(host=host, settings=source, binary_dir=root / 'bin')
                self.assertEqual(selected.read_bytes(), original)
                self.assertEqual(list(host.iterdir()), [selected])
