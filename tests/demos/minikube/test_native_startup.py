# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Production demo startup delegates qualification to the native controller."""
import contextlib
import importlib.util
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, call, patch

ROOT=Path(__file__).resolve().parents[3]
sys.path.insert(0,str(ROOT/'qualification/mini-kube/noa/runtime'))


def driver():
    spec=importlib.util.spec_from_file_location('native_startup_driver',ROOT/'qualification/mini-kube/noa/runtime/run.py')
    result=importlib.util.module_from_spec(spec);spec.loader.exec_module(result)
    return result


class NativeStartupTest(unittest.TestCase):
    def test_up_prepares_images_then_starts_profile_before_installation(self):
        current = driver()
        calls = Mock()
        args = Mock(action='up', linux_dir=Path('build'), llm_env=Path('env'))
        cluster = Mock()
        with patch.multiple(current, prepare_images=calls.prepare, cluster_up=calls.start,
                            up=calls.install, resolve_identity=calls.resolve):
            current.dispatch(args, cluster)
        self.assertEqual(calls.mock_calls, [call.prepare(args.linux_dir), call.start(cluster),
                                            call.install(cluster, args.linux_dir, args.llm_env)])

    def test_guard_and_node_must_share_each_ip_family_backend(self):
        check = driver().node_guard_transition.check_backends
        cluster = Mock(context='ioc-noa-test')
        nft = 'iptables v1.8.9 (nf_tables)\nip6tables v1.8.9 (nf_tables)\n'
        for node, error in ((nft, None), (nft.replace('nf_tables', 'legacy', 1), 'iptables backend mismatch'),
                            (nft.replace('ip6tables v1.8.9 (nf_tables)', 'ip6tables v1.8.9 (legacy)'),
                             'ip6tables backend mismatch'), ('', 'Cannot determine')):
            with self.subTest(node=node):
                command = Mock(side_effect=[node, nft])
                if error:
                    with self.assertRaisesRegex(ValueError, error):
                        check(cluster, command, 'test-guard')
                else:
                    check(cluster, command, 'test-guard')
                self.assertIn(cluster.context, command.call_args_list[0].args)
                self.assertIn('test-guard', command.call_args_list[1].args)

    def test_pull_up_does_not_build_or_execute_authorization_fixture(self):
        current=driver();cluster=Mock(context='ioc-noa-test')
        cluster.forward.return_value=contextlib.nullcontext('http://127.0.0.1:5000')
        cluster.kubectl.return_value=''
        with tempfile.TemporaryDirectory() as directory,patch.object(current,'ADAPTER','envoy'),patch.object(current,'IMAGE_MODE','pull'),patch.object(current,'ENV',{}),patch.object(current,'LOCAL_IMAGES',()),patch.object(current,'IMAGE_SOURCES',{'node-guard':'guard'}),patch.object(current.node_guard_transition,'check_backends'),patch.object(current,'deployment_image_keys',return_value=set()),patch.object(current,'resolve_identity'),patch.object(current,'require_fresh_installation'),patch.object(current,'require_network_policy'),patch.object(current,'registry'),patch.object(current,'credentials',return_value={'llm-base':'https://provider/v1','llm-key':'key','llm-model':'model'}),patch.object(current.helm_deploy,'install'),patch.object(current,'configure'),patch.object(current,'build_binaries') as build,patch.object(current,'prepare_qualification') as qualification,patch.object(current,'command',return_value='') as command:
            current.up(cluster,Path(directory))
        build.assert_not_called();qualification.assert_not_called()
        self.assertFalse(any('authorizationfixture' in str(call.args) or 'go' in call.args for call in command.call_args_list))

    def test_envoy_imports_cached_foreign_cf_image_as_an_immutable_artifact(self):
        current = driver(); cluster = Mock(context='ioc-noa-test')
        cluster.forward.return_value = contextlib.nullcontext('http://127.0.0.1:5000')
        cluster.kubectl.return_value = ''
        def command(*args, **kwargs):
            if args[:3] == ('docker', 'image', 'inspect'):
                return '[{"Architecture":"amd64","Os":"linux"}]'
            if args[:3] == ('minikube', 'image', 'ls'):
                return 'cached:cf\n'
            return ''
        with tempfile.TemporaryDirectory() as directory, patch.object(current, 'ADAPTER', 'envoy'), \
                patch.object(current, 'ENV', {}), patch.object(current, 'LOCAL_IMAGES', ()), \
                patch.object(current, 'IMAGE_SOURCES', {'cfn': 'cached:cf', 'node-guard': 'guard'}), \
                patch.object(current, 'deployment_image_keys', return_value={'cfn'}), \
                patch.object(current, 'resolve_identity'), patch.object(current, 'require_fresh_installation'), \
                patch.object(current.node_guard_transition, 'check_backends'), patch.object(current, 'require_network_policy'), patch.object(current, 'registry'), \
                patch.object(current, 'credentials', return_value={'llm-base': 'https://provider/v1', 'llm-key': 'key', 'llm-model': 'model'}), \
                patch.object(current.helm_deploy, 'install'), patch.object(current, 'configure') as configure, \
                patch.object(current, 'command', side_effect=command), \
                patch.object(current.native_images, 'push_local', return_value='localhost:5000/cfn@sha256:' + 'a' * 64) as stage:
            current.up(cluster, Path(directory))
        stage.assert_called_once()
        self.assertEqual(stage.call_args.args[0], cluster)
        self.assertEqual(stage.call_args.args[2:], ('cfn', 'cached:cf', 'http://127.0.0.1:5000'))
        self.assertEqual(configure.call_args.args[2]['cfn'], 'localhost:5000/cfn@sha256:' + 'a' * 64)

    def test_startup_reuses_only_an_existing_digest_qualified_bundle(self):
        import json
        current=driver();images={'node-guard':'guard@sha256:'+'d'*64,'envoy-runtime':'proxy@sha256:'+'e'*64,'plugin':'registry/filter@sha256:'+'a'*64,'wasm':'registry/wasm@sha256:'+'b'*64}
        cluster=Mock()
        for raw in ('',json.dumps({'data':{'bundle.json':json.dumps({'abiQualified':True})}})):
            cluster.kubectl.return_value=raw
            with self.assertRaisesRegex(ValueError,'measured qualification'):
                current.require_release_bundle(cluster,images)
        bundle={'id':'noa-qualified-v2-'+'0'*20,'istioVersion':current.helm_deploy.ISTIO_VERSION,'envoyVersion':'1.38.3-dev','abiQualified':True,'proxyImage':images['envoy-runtime'],'goImage':images['plugin'],'wasmImage':images['wasm'],'wasmSHA256':'c'*64,'nodeGuardImage':'guard@sha256:'+'d'*64,'nodeGuardPublicKey':'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='}
        cluster.kubectl.return_value=json.dumps({'data':{'bundle.json':json.dumps(bundle)}})
        with patch.dict(current.ENV, {'NOA_K8S_NODE_GUARD_PUBLIC_KEY': bundle['nodeGuardPublicKey']}):
            self.assertEqual(current.require_release_bundle(cluster,images),bundle)
        cluster.apply.assert_not_called()
        self.assertTrue(all('get' in call.args for call in cluster.kubectl.call_args_list))

    def test_fresh_install_automatically_measures_in_isolated_phase(self):
        current=driver();cluster=Mock();images={'plugin':'selected-filter'}
        bundle={'qualified':'exact-digests'}
        with patch.object(current,'require_release_bundle',side_effect=[ValueError('missing'),bundle]),patch.object(current,'qualify_release') as qualify:
            self.assertEqual(current.ensure_release_bundle(cluster,images),bundle)
        qualify.assert_called_once_with(cluster,images)

    def test_qualification_uses_only_container_go_with_separate_output(self):
        current=driver()
        with tempfile.TemporaryDirectory() as directory,patch.object(current,'ENV',{'NOA_K8S_GO_MODULE_CACHE':directory}),patch.object(current,'command',return_value='') as command:
            output=Path(directory)/'qualification'
            current.build_qualification_fixture(output)
        command.assert_called_once()
        args=command.call_args.args
        self.assertEqual(args[:4],('docker','run','--rm','--network'))
        self.assertIn('golang:1.26.11-bookworm',args)
        self.assertIn('/out/authorizationfixture',args[-1])
        self.assertFalse(any(call.args[:2]==('go','env') for call in command.call_args_list))

    def test_application_binary_build_contains_no_test_fixture(self):
        current=driver()
        for adapter in ('envoy','openshell'):
            with self.subTest(adapter=adapter),tempfile.TemporaryDirectory() as directory:
                def command(*args):
                    return directory if args[:2]==('go','env') else ''
                with patch.object(current,'ADAPTER',adapter),patch.object(current,'command',side_effect=command) as run:
                    current.build_binaries(Path(directory))
                commands=[call.args[-1] for call in run.call_args_list if call.args[:2]==('docker','run')]
                self.assertEqual(len(commands),1)
                self.assertNotIn('authorizationfixture',commands[0])
                self.assertIn('ioc-sidecar-core' if adapter=='envoy' else 'ioc-openshell-middleware',commands[0])
                for target in commands[0].replace(';',' ').split():
                    if target.startswith('./cmd/'):
                        self.assertTrue((ROOT/'backend'/target).is_dir(), 'Missing native build entrypoint: '+target)
