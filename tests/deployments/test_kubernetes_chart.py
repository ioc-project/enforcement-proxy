# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical controller chart without local audit services."""
from pathlib import Path
import subprocess
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[2]
CHART = ROOT / 'deployments/helm/ioc-enforcement-proxy'
PRE_RETIREMENT_VALUES = Path(__file__).parent / 'fixtures/pre-shadi-retirement.values.yaml'

class KubernetesChartTests(unittest.TestCase):
    def test_operator_upgrade_replaces_even_an_unchanged_latest_image(self):
        charts = (CHART, ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy')
        for chart in charts:
            with self.subTest(chart=chart):
                result = subprocess.run(['helm', 'template', 'test', str(chart),
                                         '-f', str(chart / 'tests/operator-values.yaml'),
                                         '--set-string', 'operator.image.tag=latest'],
                                        text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                deployment = next(obj for obj in yaml.safe_load_all(result.stdout)
                                  if obj and obj['kind'] == 'Deployment')
                self.assertEqual(deployment['spec']['strategy'], {'type': 'Recreate'})
                template = deployment['spec']['template']
                self.assertEqual(template['metadata']['annotations']['ioc.cisco.com/leader-election'],
                                 'installation-v1')
                self.assertEqual(template['spec']['containers'][0]['imagePullPolicy'], 'Always')
                self.assertTrue(template['spec']['containers'][0]['image'].endswith(':latest'))

    def test_identity_is_bound_to_installation_in_both_charts(self):
        for chart in (CHART, ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy'):
            with self.subTest(chart=chart):
                result = subprocess.run(['helm', 'template', 'test', str(chart), '--namespace', 'catalog',
                                         '-f', str(chart / 'tests/operator-values.yaml'),
                                         '-f', str(chart / 'examples/automatic-identities.values.yaml'),
                                         '--set-string', 'operator.installationID=installation-a'],
                                        text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                identity = next(obj for obj in yaml.safe_load_all(result.stdout)
                                if obj and obj['kind'] == 'ConfigMap'
                                and obj['metadata']['name'] == 'travel-prod-identity')
                self.assertEqual(identity['metadata']['annotations']['ioc.cisco.com/installation-owner'],
                                 'catalog/installation-a')

    def test_operator_image_accepts_tag_and_digest_for_pinned_restore(self):
        for chart in (CHART, ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy'):
            digest = 'sha256:' + 'a' * 64
            result = subprocess.run(['helm', 'template', 'test', str(chart),
                                     '-f', str(chart / 'tests/operator-values.yaml'),
                                     '--set-string', 'operator.image.repository=registry.example/operator',
                                     '--set-string', 'operator.image.tag=legacy@' + digest],
                                    text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            deployment = next(obj for obj in yaml.safe_load_all(result.stdout)
                              if obj and obj['kind'] == 'Deployment')
            self.assertEqual(deployment['spec']['template']['spec']['containers'][0]['image'],
                             'registry.example/operator:legacy@' + digest)

    def test_operator_installation_has_no_local_audit_services(self):
        docs = self.render()
        deployments = {obj['metadata']['name'] for obj in docs if obj['kind'] == 'Deployment'}
        self.assertEqual(deployments, {'ioc-enforcement-proxy-operator'})
        self.assertFalse(any(obj['kind'] in ('Service', 'PersistentVolumeClaim', 'Secret') for obj in docs))
        values = yaml.safe_load((CHART / 'values.yaml').read_text())
        self.assertFalse({'journal', 'postgres', 'mediationCore', 'runtime'} & values.keys())
        self.assertNotIn('mediationCore', values['images'])
        self.assertNotIn('postgres', values['images'])

    def render(self, *args, success=True):
        result = subprocess.run(['helm','template','test',str(CHART),'-f',str(CHART/'tests/operator-values.yaml'),*args],text=True,capture_output=True)
        if success:
            self.assertEqual(result.returncode,0,result.stderr)
            return [o for o in yaml.safe_load_all(result.stdout) if o]
        self.assertNotEqual(result.returncode,0)
        return result.stderr

    def test_controller_is_the_only_adapter_resource_owner(self):
        docs=self.render()
        deployments=[o for o in docs if o['kind']=='Deployment']
        self.assertEqual(len(deployments),1)
        self.assertEqual(deployments[0]['metadata']['name'], 'ioc-enforcement-proxy-operator')
        self.assertEqual(deployments[0]['spec']['template']['spec']['containers'][0]['name'], 'operator')
        self.assertFalse(any(o['kind'] in ('ClusterRole','Secret') for o in docs))
        self.assertFalse(any('sidecar-spec.yaml' in o.get('data',{}) for o in docs))
        self.assertFalse(any('casa.io' in rule['apiGroups']
                             for obj in docs if obj['kind'] == 'Role'
                             for rule in obj['rules']))

    def test_operator_catalog_can_patch_identity_status_without_workload_namespace_rights(self):
        docs = self.render('--namespace', 'catalog', '--set-json', 'operator.workloadNamespaces=["agents"]')
        catalog = next(o for o in docs if o['kind'] == 'Role'
                       and o['metadata']['name'].endswith('-catalog-reader'))
        allowed = {verb for rule in catalog['rules']
                   if '' in rule['apiGroups'] and 'configmaps' in rule['resources']
                   for verb in rule['verbs']}
        self.assertIn('patch', allowed)
        self.assertFalse({'create', 'delete'} & allowed)

    def test_controller_uses_runtime_prefix_override_with_valid_rbac_names(self):
        docs = self.render('--set', 'fullnameOverride=custom-enforcement')
        names = {o['metadata']['name'] for o in docs if o['kind'] == 'Deployment'}
        self.assertEqual(names, {'custom-enforcement-operator'})
        self.assertEqual({o['metadata']['name'] for o in docs if o['kind'] == 'Service'},
                         set())
        long_docs = self.render('--set', 'fullnameOverride=' + 'x' * 48)
        for obj in long_docs:
            self.assertLessEqual(len(obj.get('metadata', {}).get('name', '')), 63)
        account = next(o['metadata']['name'] for o in long_docs if o['kind'] == 'ServiceAccount')
        for obj in long_docs:
            if obj['kind'] == 'RoleBinding':
                self.assertEqual(obj['subjects'][0]['name'], account)

    def test_direct_cfn_delivery_uses_protected_disposition_connection(self):
        docs = self.render('--set-string', 'operator.runtime.CF_ENFORCEMENT_ADDRESS=cf.example:9003')
        runtime = next(obj['data'] for obj in docs if obj['kind'] == 'ConfigMap'
                       and obj['metadata']['name'].endswith('-runtime'))
        self.assertEqual(runtime['CF_ENFORCEMENT_ADDRESS'], 'cf.example:9003')
        self.assertEqual(runtime['AUDIT_QUEUE_CAPACITY'], '256')
        self.assertEqual(runtime['AUDIT_RPC_TIMEOUT'], '2s')
        self.assertFalse(any(key.startswith(('DB_', 'BFF_', 'AUDIT_JOURNAL_')) for key in runtime))
        self.assertNotIn('AUDIT_PERSISTENCE_MODE', runtime)

    def test_scope_and_secure_runtime_are_explicit(self):
        self.assertIn('explicitly select',self.render('--set-json','operator.workloadNamespaces=[]',success=False))
        self.assertIn('development.allowInsecure',self.render('--set','operator.development.allowInsecure=false',success=False))
        docs=self.render('--set','operator.crd.create=false')
        self.assertFalse(any(o['kind']=='CustomResourceDefinition' for o in docs))

    def test_workload_role_can_retire_owned_runtime_artifacts(self):
        docs = self.render()
        role = next(o for o in docs if o['kind'] == 'Role'
                    and o['metadata'].get('namespace') == 'agents')
        for resource in ('secrets', 'configmaps'):
            with self.subTest(resource=resource):
                allowed = {verb for rule in role['rules']
                           if '' in rule['apiGroups'] and resource in rule['resources']
                           for verb in rule['verbs']}
                # Retirement revokes first, rotates the persisted epoch, then
                # deletes exact owned immutable artifacts with UID/RV guards.
                self.assertTrue({'get', 'list', 'delete'} <= allowed)

    def test_operator_does_not_delete_workload_pods(self):
        docs = self.render('--namespace', 'catalog', '--set-json', 'operator.workloadNamespaces=["agents"]')
        workload = next(o for o in docs if o['kind'] == 'Role'
                        and o['metadata'].get('namespace') == 'agents')
        verbs = {v for rule in workload['rules']
                 if '' in rule['apiGroups'] and 'pods' in rule['resources']
                 for v in rule['verbs']}
        self.assertEqual(verbs, {'get', 'list', 'watch'})
        for role in (o for o in docs if o['kind'] in ('Role', 'ClusterRole')
                     and o['metadata'].get('namespace') != 'agents'):
            self.assertFalse(any('delete' in rule['verbs'] and 'pods' in rule['resources']
                                 for rule in role['rules']))

    def test_inherited_retired_defaults_do_not_change_supported_adapter_manifests(self):
        for chart in (CHART, ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy'):
            for adapter in ('envoy', 'openshell'):
                with self.subTest(chart=chart, adapter=adapter):
                    command = ['helm', 'template', 'test', str(chart),
                               '-f', str(chart / 'tests/operator-values.yaml'),
                               '-f', str(chart / 'examples/automatic-identities.values.yaml'),
                               '--set-string', 'operator.identities.travel-prod-identity.adapter=' + adapter]
                    if adapter == 'openshell':
                        command += ['--set', 'openshell.enabled=true,openshell.cniQualified=true,openshell.agentSandboxInstalled=true']
                        for key in ('OPENSHELL_CLIENT_IMAGE', 'OPENSHELL_MIDDLEWARE_IMAGE'):
                            command += ['--set-string', 'operator.runtime.' + key + '=registry.example/test@sha256:' + 'a' * 64]
                    fresh = subprocess.run(command, text=True, capture_output=True)
                    inherited = subprocess.run(command + ['-f', str(PRE_RETIREMENT_VALUES)], text=True, capture_output=True)
                    self.assertEqual(fresh.returncode, 0, fresh.stderr)
                    self.assertEqual(inherited.returncode, 0, inherited.stderr)
                    docs = [obj for obj in yaml.safe_load_all(inherited.stdout) if obj]
                    self.assertEqual(docs, [obj for obj in yaml.safe_load_all(fresh.stdout) if obj])
                    runtime = next(obj['data'] for obj in docs if obj['kind'] == 'ConfigMap'
                                   and obj['metadata']['name'].endswith('-runtime'))
                    self.assertFalse(any(key.startswith(('SHADI_', 'SLIM_MCP_')) for key in runtime))
                    identity = next(obj for obj in docs if obj['kind'] == 'ConfigMap'
                                    and obj['metadata']['name'] == 'travel-prod-identity')
                    self.assertEqual(identity['data']['adapter'], adapter)

    def test_removed_adapter_and_runtime_settings_fail_explicitly(self):
        for chart in (CHART, ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy'):
            for setting in ('operator.identities.travel-prod-identity.adapter=shadi',
                            'operator.runtime.SHADI_IDENTITY_BINARY=/custom/identity',
                            'operator.runtime.SHADI_HOST_IMAGE=removed:dev',
                            'operator.runtime.SHADI_MCP_HOST_IMAGE=removed:dev',
                            'operator.runtime.SHADI_VERIFIER_IMAGE=removed:dev',
                            'operator.runtime.SHADI_UNKNOWN=',
                            'operator.runtime.SLIM_MCP_HOST_IMAGE='):
                with self.subTest(chart=chart, setting=setting):
                    result = subprocess.run(['helm', 'template', 'test', str(chart),
                                             '-f', str(chart / 'tests/operator-values.yaml'),
                                             '-f', str(chart / 'examples/automatic-identities.values.yaml'),
                                             '-f', str(PRE_RETIREMENT_VALUES),
                                             '--set-string', setting], text=True, capture_output=True)
                    self.assertNotEqual(result.returncode, 0)
                    message = 'identity adapter must be envoy or openshell' if setting.endswith('adapter=shadi') else 'no longer supported'
                    self.assertIn(message, result.stderr)

if __name__=='__main__':unittest.main()
