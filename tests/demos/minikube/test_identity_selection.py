# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Owner selection survives lifecycle restarts and inspection never republishes it."""
import importlib.util
import json
import copy
import hashlib
import uuid
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch
import yaml

ROOT=Path(__file__).resolve().parents[3]
DEMO=ROOT/'qualification/mini-kube/noa'
sys.path.insert(0,str(DEMO/'runtime'))
import chart_values


def driver():
    spec=importlib.util.spec_from_file_location('noa_selection_driver',DEMO/'runtime/run.py')
    result=importlib.util.module_from_spec(spec);spec.loader.exec_module(result)
    # These tests isolate owner selection; transition teardown has its own suite.
    result.prepare_adapter_transition=Mock(return_value=False)
    result.complete_adapter_transition=Mock()
    return result


class IdentitySelectionTest(unittest.TestCase):
    def setUp(self):
        from cli_runtime import runtime as cli_runtime
        # Installation migration is covered separately; these fixtures exercise
        # canonical artifact selection and its pre-existing ownership proofs.
        scope = patch.object(cli_runtime, 'check_ownership')
        scope.start(); self.addCleanup(scope.stop)
        cli = patch.object(cli_runtime.demo_cli, 'invoke', return_value={})
        cli.start(); self.addCleanup(cli.stop)
        environment=patch.dict(os.environ,{},clear=False);environment.start();self.addCleanup(environment.stop)
        self.tmp=tempfile.TemporaryDirectory();self.addCleanup(self.tmp.cleanup)
        self.directory=Path(self.tmp.name)
        self.supplied=yaml.safe_load((DEMO/'config/identities.yaml').read_text())
        self.supplied['mas_id']='owner-mas'
        for index,item in enumerate(self.supplied['workloads']):
            item['mcp_server_id' if item['kind']=='mcp_server' else 'agent_id']='member-'+str(index)
        self.supplied['external_destinations'][0]['agent_id']='owner-provider'
        self.owner=self.directory/'owner.json';self.owner.write_text(json.dumps(self.supplied))

    def pending_installation(self, current):
        import onboarding
        provisioner = onboarding.provisioner
        cluster = Mock(context='ioc-noa-pending')
        output = self.directory / 'pending'
        output.mkdir()
        config = onboarding.config()
        template = json.loads((DEMO / 'helm/files/provision-policy.json').read_text())
        operation = str(uuid.uuid4())
        mapping = {alias: str(uuid.uuid4()) for alias, _, _ in provisioner._agents('envoy')}
        mapping['noa-mcp'] = str(uuid.uuid4())
        receipt = {'version': 2, 'state': 'created', 'operation_id': operation,
                   'platform': 'kubernetes', 'scope': current.NAMESPACE, 'deployment_prefix': config['deployment_prefix'],
                   'management_origin': 'kubernetes:' + cluster.context + '/namespace:' + current.NAMESPACE + '/service:ioc-scale-cf-mgmt-svc:9000',
                   'input_hash': hashlib.sha256(provisioner._json_bytes(
                       {'config': config, 'ce_template': template, 'cfn_name': 'noa-minikube'})).hexdigest(),
                   'workspace': 'default', 'workspace_id': str(uuid.uuid4()),
                   'mas_id': str(uuid.uuid4()), 'identity_map': mapping,
                   'request': {'name': config['mas_name'] + '-' + operation,
                               'description': config['mas_description'],
                               'agents': [{'agent_id': mapping[alias], 'name': name}
                                          for alias, _, name in provisioner._agents('envoy')],
                               'mcp_servers': [{'name': 'NOA MCP tool server ' + operation,
                                                'transport': 'streamable-http',
                                                'config': {'url': 'http://noa-mcp:8001/mcp'}}]}}
        artifacts = provisioner._artifacts(receipt, template)
        receipt['artifact_hashes'] = {name: hashlib.sha256(raw).hexdigest()
                                      for name, raw in artifacts.items()}
        for name, raw in artifacts.items():
            (output / name).write_bytes(raw)
        (output / 'provisioning-receipt.json').write_text(json.dumps(receipt))
        live = {'metadata': {'name': 'noa-identities', 'namespace': current.OPERATOR_NAMESPACE,
                             'labels': {'app.kubernetes.io/managed-by': 'Helm',
                                        'ioc.cisco.com/identity-config': 'true'},
                             'annotations': {'meta.helm.sh/release-name': 'noa',
                                             'meta.helm.sh/release-namespace': current.OPERATOR_NAMESPACE}},
                'data': {'namespace': current.NAMESPACE, 'adapter': 'envoy',
                         'identity.yaml': artifacts['identities.json'].decode()}}
        cluster.kubectl.return_value = json.dumps(live)
        return cluster, output, receipt, live

    def test_missing_live_configmap_keeps_fresh_installation_without_local_selection(self):
        current = driver(); cluster = Mock(context='ioc-noa-fresh')
        cluster.kubectl.return_value = ''
        with patch.object(current, 'ENV', {}), \
             patch.object(__import__('onboarding').provisioner, 'validate_local_artifacts') as validate:
            self.assertFalse(current.require_fresh_installation(cluster))
            self.assertNotIn('ADAPTER_IDENTITY_CONFIG', current.ENV)
        validate.assert_not_called()
        self.assertIn('--ignore-not-found', cluster.kubectl.call_args.args)

    def test_verify_reads_owner_selection_without_resuming_or_publishing_pending_identity(self):
        current = driver()
        with patch.object(current, 'ENV', {}), \
             patch.object(current, 'Cluster', return_value=Mock()), \
             patch.object(current, 'resolve_identity', return_value=False) as resolve, \
             patch.object(current, 'require_fresh_installation') as resume, \
             patch.object(current, 'remember_identity') as remember, \
             patch.object(current, 'verify'), \
             patch.object(sys, 'argv', ['run.py', 'verify']):
            current.main()
        resolve.assert_called_once(); resume.assert_not_called(); remember.assert_not_called()

    def test_pending_owned_installation_resumes_without_management_or_committing_selection(self):
        current = driver()
        cluster, output, receipt, live = self.pending_installation(current)
        selected = self.directory / 'selection.json'
        with patch.object(current, 'ENV', {}), \
             patch.object(current, 'provisioning_output', return_value=output), \
             patch.object(current, 'selection_file', return_value=selected), \
             patch.object(__import__('onboarding'), 'prepare') as provision, \
             patch.object(__import__('onboarding'), 'associate'), \
             patch.object(current.helm_deploy, 'install'), patch.object(current, 'activate'):
            current.adopt(cluster, {})
            self.assertEqual(current.ENV['ADAPTER_IDENTITY_CONFIG'], str((output / 'identities.json').resolve()))
        provision.assert_not_called()
        self.assertFalse(selected.exists())
        self.assertTrue(all('get' in call.args for call in cluster.kubectl.call_args_list))

    def test_custom_prefix_pending_installation_resumes(self):
        current = driver()
        env = {'DEMO_CONTAINER_PREFIX': 'team-demo'}
        with patch.dict(os.environ, env), patch.object(current, 'ENV', env):
            cluster, output, receipt, live = self.pending_installation(current)
            with patch.object(current, 'provisioning_output', return_value=output):
                self.assertTrue(current.require_fresh_installation(cluster))
            self.assertEqual(current.ENV['ADAPTER_IDENTITY_CONFIG'], str((output / 'identities.json').resolve()))

    def test_prefixless_receipt_is_rejected(self):
        current = driver()
        cluster, output, receipt, live = self.pending_installation(current)
        del receipt['deployment_prefix']
        (output / 'provisioning-receipt.json').write_text(json.dumps(receipt))
        with patch.object(current, 'ENV', {}), patch.object(current, 'provisioning_output', return_value=output):
            with self.assertRaisesRegex(ValueError, 'existing canonical installation'):
                current.require_fresh_installation(cluster)

    def test_invalid_prefix_fails_before_launcher_side_effects(self):
        current = driver()
        cluster = Mock()
        with patch.object(current, 'ENV', {'DEMO_CONTAINER_PREFIX': 'bad/name'}), \
             patch.object(current, 'resolve_identity') as resolve, \
             patch.object(current, 'command') as command:
            with self.assertRaisesRegex(ValueError, 'DEMO_CONTAINER_PREFIX'):
                current.up(cluster, self.directory)
        resolve.assert_not_called()
        command.assert_not_called()
        self.assertEqual(cluster.mock_calls, [])

    def test_pending_resume_rejects_foreign_or_modified_live_declaration(self):
        current = driver()
        cluster, output, receipt, live = self.pending_installation(current)
        altered = []
        for key, value in [('namespace', 'foreign'), ('adapter', 'shadi')]:
            item = copy.deepcopy(live); item['data'][key] = value; altered.append(item)
        item = copy.deepcopy(live); item['metadata']['annotations']['meta.helm.sh/release-name'] = 'foreign'; altered.append(item)
        item = copy.deepcopy(live); item['metadata']['labels'].pop('ioc.cisco.com/identity-config'); altered.append(item)
        item = copy.deepcopy(live); declaration = json.loads(item['data']['identity.yaml']); declaration['workloads'][0]['agent_id'] = 'foreign-agent'; item['data']['identity.yaml'] = json.dumps(declaration); altered.append(item)
        item = copy.deepcopy(live); item['data']['foreign.journal-secret'] = 'foreign'; altered.append(item)
        altered.append({'data': {'identity.yaml': '{invalid'}})
        for item in altered:
            cluster.kubectl.return_value = json.dumps(item)
            with self.subTest(item=item), patch.object(current, 'ENV', {}), \
                 patch.object(current, 'provisioning_output', return_value=output):
                with self.assertRaisesRegex(ValueError, 'existing canonical installation'):
                    current.require_fresh_installation(cluster)
                self.assertNotIn('ADAPTER_IDENTITY_CONFIG', current.ENV)

    def test_pending_resume_rejects_receipt_scope_and_modified_artifacts(self):
        current = driver()
        cluster, output, receipt, live = self.pending_installation(current)
        path = output / 'provisioning-receipt.json'
        variants = []
        for key, value in [('scope', 'foreign'), ('management_origin', 'kubernetes:foreign'),
                           ('adapter', 'shadi'), ('state', 'creation_pending'), ('input_hash', 'foreign')]:
            item = copy.deepcopy(receipt); item[key] = value; variants.append(item)
        variants.append({})
        for item in variants:
            path.write_text(json.dumps(item))
            with self.subTest(item=item), patch.object(current, 'ENV', {}), \
                 patch.object(current, 'provisioning_output', return_value=output):
                with self.assertRaisesRegex(ValueError, 'existing canonical installation'):
                    current.require_fresh_installation(cluster)
                self.assertNotIn('ADAPTER_IDENTITY_CONFIG', current.ENV)
        path.write_text(json.dumps(receipt))
        (output / 'mas-id').write_text('foreign-mas\n')
        with patch.object(current, 'ENV', {}), patch.object(current, 'provisioning_output', return_value=output):
            with self.assertRaisesRegex(ValueError, 'existing canonical installation'):
                current.require_fresh_installation(cluster)

    def test_registered_store_becomes_ready_before_ce_association_or_activation(self):
        current = driver(); cluster = Mock(context='ioc-noa-selection')
        events = []
        cluster.wait.side_effect = lambda name: events.append('ready:' + name)
        def installed(*args, **kwargs):
            self.assertEqual(args[3], 'owner-mas')
            events.append('install-real-owner')
        with patch.object(current, 'ENV', {'ADAPTER_IDENTITY_CONFIG': str(self.owner)}), \
             patch.object(current.helm_deploy, 'install', side_effect=installed), \
             patch.object(__import__('onboarding'), 'associate', side_effect=lambda *args: events.append('associate-ce')), \
             patch.object(current, 'activate', side_effect=lambda *args: events.append('activate')):
            current.adopt(cluster, {})
        self.assertEqual(events, ['install-real-owner', 'ready:ioc-analytics-api',
                                  'ready:ioc-scale-cf-demo-ce', 'associate-ce', 'activate'])

    def test_register_ce_bootstrap_no_without_identity_never_registers_mas(self):
        current = driver(); cluster = Mock(context='ioc-noa-selection')
        with patch.object(current, 'ENV', {'DEMO_BOOTSTRAP': 'no'}), \
                patch.object(current, 'resolve_identity', return_value=False), \
                patch.object(current, 'require_fresh_installation', return_value=False), \
                patch.object(current, 'attached_images', return_value={}), \
                patch.object(__import__('onboarding'), 'prepare') as provision, \
                patch.object(current.helm_deploy, 'install') as install:
            with self.assertRaisesRegex(ValueError, 'mas.mode existing requires DEMO_IDENTITY_FILE'):
                current.lifecycle(cluster, 'register-ce')
        provision.assert_not_called()
        install.assert_not_called()

    def test_register_ce_preserves_running_applications_and_never_registers(self):
        current = driver(); cluster = Mock(context='ioc-noa-selection')
        with patch.object(current, 'ENV', {'DEMO_BOOTSTRAP': 'no', 'ADAPTER_IDENTITY_CONFIG': str(self.owner)}), \
                patch.object(current.cli_runtime, 'DEMO', self.directory), \
                patch.object(__import__('onboarding'), 'prepare') as provision, \
                patch.object(__import__('onboarding'), 'associate') as associate, \
                patch.object(current.helm_deploy, 'install') as install, \
                patch.object(current.helm_deploy, 'render', return_value=('', [])), \
                patch.object(current.cli_runtime, 'ce_patches', return_value=[]):
            current.lifecycle(cluster, 'register-ce')
            path = current.cli_runtime.demo_cli.invoke.call_args.args[0]
            config = yaml.safe_load(path.read_text())
            self.assertEqual(current.cli_runtime.demo_cli.invoke.call_args.args[1], 'ce-up')
            self.assertEqual(config['ce']['workloads'], ['deployment/ioc-cf-demo-ce'])
            self.assertEqual(config['ce']['release'], 'noa-demo')
        provision.assert_not_called()
        install.assert_not_called()
        cluster.kubectl.assert_not_called()
        associate.assert_called_once()

    def test_unready_real_store_stops_before_ce_association_and_business_activation(self):
        current = driver(); cluster = Mock(context='ioc-noa-selection')
        cluster.wait.side_effect = RuntimeError('real Cognition Store not ready')
        with patch.object(current, 'ENV', {'ADAPTER_IDENTITY_CONFIG': str(self.owner)}), \
             patch.object(current.helm_deploy, 'install'), \
             patch.object(__import__('onboarding'), 'associate') as associate, \
             patch.object(current, 'activate') as activate:
            with self.assertRaisesRegex(RuntimeError, 'Cognition Store not ready'):
                current.adopt(cluster, {})
        cluster.wait.assert_called_once_with('ioc-analytics-api')
        associate.assert_not_called(); activate.assert_not_called()

    def test_external_owner_selection_wins_over_old_auto_artifact_after_restart(self):
        current=driver();cluster=Mock(context='ioc-noa-selection')
        selected=self.directory/'selected.json'
        auto=self.directory/'automatic';auto.mkdir();(auto/'identities.json').write_text('{}')
        with patch.object(current,'selection_file',return_value=selected),patch.object(current,'provisioning_output',return_value=auto),patch.object(current,'ENV',{'ADAPTER_IDENTITY_CONFIG':str(self.owner)}):
            current.remember_identity(cluster)
            current.ENV.clear()
            current.resolve_identity(cluster)
            self.assertEqual(current.ENV['ADAPTER_IDENTITY_CONFIG'],str(self.owner.resolve()))
            with patch.object(current.onboarding if hasattr(current,'onboarding') else __import__('onboarding'),'prepare') as provision,patch.object(current.helm_deploy,'install'),patch.object(current,'activate'),patch.object(__import__('onboarding'),'associate'):
                current.adopt(cluster,{})
            provision.assert_not_called()

    def test_inspection_and_build_never_publish_identity_selection(self):
        for action in ('status','logs','images','template','build'):
            current=driver()
            with self.subTest(action=action),patch.object(current,'ENV',{}),patch.object(current,'resolve_identity') as resolve,patch.object(current,'remember_identity') as remember,patch.object(current,'Cluster',return_value=Mock(context='ioc-noa-test')),patch.object(current,'build'),patch.object(current,'infrastructure',return_value=[]),patch.object(sys,'argv',['run.py',action,'--linux-dir',str(self.directory)]),patch('builtins.print'):
                current.main()
            resolve.assert_not_called();remember.assert_not_called()

    def test_inherited_policy_cannot_replace_canonical_owner_ids(self):
        bad=self.directory/'foreign.json';bad.write_text('{"rules":[{"sources":["noa-moderator"],"destinations":["foreign"]}],"content_rules":[]}')
        env={'DEMO_ADAPTER':'envoy','ADAPTER_IDENTITY_CONFIG':str(self.owner),'DEMO_CONTENT_CONFIG':str(bad)}
        with self.assertRaisesRegex(ValueError,'canonical|DEMO_CONTENT_CONFIG'):
            chart_values.values(mas_id='owner-mas',env=env)
        current=driver()
        with patch.object(current,'ENV',env),patch.object(__import__('onboarding'),'prepare') as provision,patch.object(current.helm_deploy,'install') as install:
            with self.assertRaisesRegex(ValueError,'canonical'):
                current.adopt(Mock(),{})
        provision.assert_not_called();install.assert_not_called()

    def test_missing_saved_owner_never_provisions_over_existing_live_identity(self):
        current=driver();cluster=Mock(context='ioc-noa-selection')
        cluster.kubectl.return_value=json.dumps({'data':{'identity.yaml':'mas_id: existing'}})
        with patch.object(current,'ENV',{}),patch.object(current,'selection_file',return_value=self.directory/'absent'),patch.object(__import__('onboarding'),'prepare') as provision,patch.object(current.helm_deploy,'install') as install:
            with self.assertRaisesRegex(ValueError,'existing canonical installation'):
                current.adopt(cluster,{})
        provision.assert_not_called();install.assert_not_called()
        self.assertTrue(all('get' in call.args for call in cluster.kubectl.call_args_list))

    def test_partial_owner_artifact_cannot_start_demo_or_trigger_provisioning(self):
        current=driver();self.supplied['workloads']=self.supplied['workloads'][:1]
        self.owner.write_text(json.dumps(self.supplied))
        with patch.object(current,'ENV',{'ADAPTER_IDENTITY_CONFIG':str(self.owner)}),patch.object(__import__('onboarding'),'prepare') as provision,patch.object(current.helm_deploy,'install') as install:
            with self.assertRaisesRegex(ValueError,'complete'):
                current.adopt(Mock(),{})
        provision.assert_not_called();install.assert_not_called()

    def test_corrupt_saved_selection_never_falls_back_to_provisioning(self):
        current=driver();selected=self.directory/'selected.json';selected.write_text('{}')
        with patch.object(current,'selection_file',return_value=selected),patch.object(current,'ENV',{}):
            with self.assertRaisesRegex(ValueError,'selection'):
                current.resolve_identity(Mock(context='ioc-noa-selection'))
