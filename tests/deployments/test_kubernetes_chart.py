# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical controller chart and shared audit deployment contracts."""
from pathlib import Path
import subprocess
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[2]
CHART = ROOT / 'deployments/helm/ioc-enforcement-proxy'

class KubernetesChartTests(unittest.TestCase):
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

    def test_optional_shared_runtime_has_no_handwritten_adapter_requirements(self):
        docs=self.render('--set','runtime.enabled=true')
        deployments=[o['metadata']['name'] for o in docs if o['kind']=='Deployment']
        self.assertEqual(set(deployments),{'ioc-enforcement-proxy-operator','ioc-enforcement-proxy-mediation-core','ioc-enforcement-proxy-postgres'})
        claim=next(o for o in docs if o['kind']=='PersistentVolumeClaim')
        self.assertEqual(claim['metadata']['annotations']['helm.sh/resource-policy'],'keep')
        self.assertFalse(any(o['metadata']['name'].endswith(('-proxy','-shadi')) for o in docs))

    def test_compose_names_resolve_services_without_renaming_persistent_storage(self):
        docs = self.render('--set', 'runtime.enabled=true,frontend.enabled=true')
        deployments = {o['metadata']['name'] for o in docs if o['kind'] == 'Deployment'}
        self.assertEqual(deployments, {'ioc-enforcement-proxy-operator', 'ioc-enforcement-proxy-mediation-core', 'ioc-enforcement-proxy-explorer-ui', 'ioc-enforcement-proxy-postgres'})
        services = {o['metadata']['name'] for o in docs if o['kind'] == 'Service'}
        self.assertEqual(services, {'ioc-enforcement-proxy-mediation-core', 'ioc-enforcement-proxy-explorer-ui', 'ioc-enforcement-proxy-postgres'})
        claim = next(o for o in docs if o['kind'] == 'PersistentVolumeClaim')
        self.assertEqual(claim['metadata']['name'], 'test-ioc-enforcement-proxy-postgres')
        config = next(o['data'] for o in docs if o['kind'] == 'ConfigMap' and 'API_UPSTREAM_URL' in o.get('data', {}))
        self.assertEqual(config['API_UPSTREAM_URL'], 'http://ioc-enforcement-proxy-mediation-core:8082')

    def test_controller_uses_runtime_prefix_override_with_valid_rbac_names(self):
        docs = self.render('--set', 'fullnameOverride=custom-enforcement,runtime.enabled=true')
        names = {o['metadata']['name'] for o in docs if o['kind'] == 'Deployment'}
        self.assertEqual(names, {'custom-enforcement-operator',
                                'custom-enforcement-mediation-core', 'custom-enforcement-postgres'})
        self.assertEqual({o['metadata']['name'] for o in docs if o['kind'] == 'Service'},
                         {'custom-enforcement-mediation-core', 'custom-enforcement-postgres'})
        long_docs = self.render('--set', 'fullnameOverride=' + 'x' * 48)
        for obj in long_docs:
            self.assertLessEqual(len(obj.get('metadata', {}).get('name', '')), 63)
        account = next(o['metadata']['name'] for o in long_docs if o['kind'] == 'ServiceAccount')
        for obj in long_docs:
            if obj['kind'] == 'RoleBinding':
                self.assertEqual(obj['subjects'][0]['name'], account)

    def test_cfn_forwarder_reuses_protected_disposition_connection(self):
        docs = self.render('--set', 'runtime.enabled=true,postgres.enabled=false',
                           '--set-string', 'operator.runtime.CF_ENFORCEMENT_ADDRESS=cf.example:9003')
        configs = [obj['data'] for obj in docs if obj['kind'] == 'ConfigMap']
        core = next(data for data in configs if 'AUDIT_PERSISTENCE_MODE' in data)
        runtime = next(data for data in configs if 'AUDIT_JOURNAL_ADDRESS' in data)
        for key in ('CF_ENFORCEMENT_ADDRESS', 'CF_ENFORCEMENT_TIMEOUT',
                    'CF_ENFORCEMENT_ALLOW_PLAINTEXT'):
            self.assertEqual(core[key], runtime[key])
        self.assertEqual(core['CF_ENFORCEMENT_ADDRESS'], 'cf.example:9003')
        self.assertEqual(core['AUDIT_PERSISTENCE_MODE'], 'AUDIT_PERSISTENCE_MODE_CFN')
        self.assertNotIn('DB_HOST', core)

    def test_no_database_modes_and_internal_requirement(self):
        for mode in ['AUDIT_PERSISTENCE_MODE_NONE','AUDIT_PERSISTENCE_MODE_CFN']:
            docs=self.render('--set','runtime.enabled=true,postgres.enabled=false','--set','mediationCore.auditPersistenceMode='+mode)
            self.assertFalse(any(o['kind']=='PersistentVolumeClaim' for o in docs))
            core=next(o for o in docs if o['kind']=='Deployment' and o['metadata']['name'] == 'ioc-enforcement-proxy-mediation-core')
            self.assertFalse(core['spec']['template']['spec'].get('initContainers'))
        for mode in ('AUDIT_PERSISTENCE_MODE_INTERNAL', 'AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN'):
            self.assertIn('internal audit', self.render('--set', 'runtime.enabled=true,postgres.enabled=false',
                          '--set', 'mediationCore.auditPersistenceMode=' + mode, success=False))

    def test_scope_and_secure_runtime_are_explicit(self):
        self.assertIn('explicitly select',self.render('--set-json','operator.workloadNamespaces=[]',success=False))
        self.assertIn('development.allowInsecure',self.render('--set','operator.development.allowInsecure=false',success=False))
        docs=self.render('--set','operator.crd.create=false')
        self.assertFalse(any(o['kind']=='CustomResourceDefinition' for o in docs))

    def test_workload_role_can_retire_owned_shadi_credential_artifacts(self):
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

    def test_pod_recovery_delete_is_limited_to_workload_namespace_roles(self):
        docs = self.render('--namespace', 'catalog', '--set-json', 'operator.workloadNamespaces=["agents"]')
        workload = next(o for o in docs if o['kind'] == 'Role'
                        and o['metadata'].get('namespace') == 'agents')
        verbs = {v for rule in workload['rules']
                 if '' in rule['apiGroups'] and 'pods' in rule['resources']
                 for v in rule['verbs']}
        self.assertEqual(verbs, {'get', 'list', 'watch', 'delete'})
        for role in (o for o in docs if o['kind'] in ('Role', 'ClusterRole')
                     and o['metadata'].get('namespace') != 'agents'):
            self.assertFalse(any('delete' in rule['verbs'] and 'pods' in rule['resources']
                                 for rule in role['rules']))

    def test_shadi_runtime_exposes_explicit_qualified_image_inputs(self):
        values = yaml.safe_load((CHART / 'values.yaml').read_text())
        keys = ('SHADI_HOST_IMAGE', 'SHADI_MCP_HOST_IMAGE', 'SHADI_VERIFIER_IMAGE')
        for key in keys:
            self.assertEqual(values['operator']['runtime'].get(key), '')
        expected = {key: 'registry.example/' + key.lower() + '@sha256:' + 'a' * 64
                    for key in keys}
        args = []
        for key, value in expected.items():
            args.extend(('--set-string', 'operator.runtime.' + key + '=' + value))
        docs = self.render(*args)
        runtime = next(o for o in docs if o['kind'] == 'ConfigMap'
                       and o['metadata']['name'].endswith('-runtime'))
        for key, value in expected.items():
            self.assertEqual(runtime['data'][key], value)

    def test_native_shadi_identity_needs_no_istio_release_inputs(self):
        docs = self.render('-f', str(CHART / 'examples/automatic-identities.values.yaml'),
                           '--set', 'operator.identities.travel-prod-identity.adapter=shadi',
                           '--set-string', 'operator.release.bundleConfigMap=',
                           '--set-string', 'operator.istio.telemetryProvider=')
        identity = next(o for o in docs if o['kind'] == 'ConfigMap'
                        and o['metadata']['name'] == 'travel-prod-identity')
        self.assertEqual(identity['data']['adapter'], 'shadi')

    def test_shared_journal_secret_is_readonly_and_server_rotation_changes_template(self):
        def core(secret):
            docs=self.render('--set','runtime.enabled=true','--set','journal.serverSecret='+secret)
            return next(o['spec']['template'] for o in docs if o['kind']=='Deployment' and o['metadata']['name'] == 'ioc-enforcement-proxy-mediation-core')
        first=core('journal-v1');second=core('journal-v2')
        self.assertNotEqual(first,second)
        mount=next(m for m in first['spec']['containers'][0]['volumeMounts'] if m['name']=='journal')
        self.assertTrue(mount['readOnly'])
        self.assertNotIn('subPath',mount)

if __name__=='__main__':unittest.main()
