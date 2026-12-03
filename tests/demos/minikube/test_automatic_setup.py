# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical deployment inputs and controller-owned Minikube setup, offline."""
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch
import yaml

ROOT = Path(__file__).resolve().parents[3]
RUNTIME = ROOT / 'demos/mini-kube/noa/runtime'
sys.path.insert(0, str(RUNTIME))
import chart_values
import identity


def guard_authority():
    return {'NOA_K8S_NODE_GUARD_IMAGE': 'fixture/guard@sha256:' + 'c' * 64,
            'NOA_K8S_NODE_GUARD_PUBLIC_KEY': 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=',
            'NOA_K8S_NODE_GUARD_SIGNING_SECRET': 'fixture-seed',
            'NOA_K8S_NODE_GUARD_CONFLIST': '10-calico.conflist',
            'NOA_K8S_ENVOY_RUNTIME_IMAGE': 'fixture/proxy@sha256:' + 'd' * 64}


class CanonicalSetupTest(unittest.TestCase):
    def setUp(self):
        temporary=tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.owner_files={}
        for adapter,filename in [('envoy','identities.yaml'),('shadi','identities.yaml')]:
            supplied=yaml.safe_load((RUNTIME.parent/'config'/filename).read_text())
            supplied['mas_id']='canonical-mas'
            for i,item in enumerate(supplied['workloads']):
                key='agent_id' if item['kind']=='agent' else 'mcp_server_id'
                item[key]='owner-member-'+str(i)
            for item in supplied.get('external_destinations',[]):item['agent_id']='owner-provider'
            path=Path(temporary.name)/(adapter+'.yaml');path.write_text(yaml.safe_dump(supplied))
            self.owner_files[adapter]=str(path)

    def owner_env(self,adapter):
        return {'DEMO_ADAPTER':adapter,'ADAPTER_IDENTITY_CONFIG':self.owner_files[adapter]}

    def render(self, adapter):
        values = chart_values.values(mas_id='canonical-mas', env=self.owner_env(adapter)|{'AI_GATEWAY_BASE_URL': 'https://provider.example/v1'})
        result = subprocess.run(['helm', 'template', 'noa-demo', str(RUNTIME.parent / 'helm'),
                                 '--namespace', identity.NAMESPACE, '--values', '-'],
                                input=json.dumps(values), text=True, capture_output=True, check=True)
        return values, [o for o in yaml.safe_load_all(result.stdout) if o]

    def test_response_policy_binds_return_permissions_and_sensitive_content(self):
        import re
        values, objects = self.render('envoy')
        policy = json.loads(values['configs']['config.json'])
        returns = [r for r in policy['rules'] if r['destinations'] == ['owner-member-1']
                   and r.get('sources') == ['owner-member-2', 'owner-member-3', 'owner-member-4']]
        self.assertEqual(len(returns), 1)
        self.assertEqual(returns[0]['effect'], 'ALLOW')
        rules = [r for r in policy['content_rules'] if r['destinations'] == ['owner-member-1']]
        self.assertEqual(len(rules), 1)
        self.assertEqual(rules[0]['sources'], ['owner-member-2', 'owner-member-3', 'owner-member-4'])
        self.assertEqual(rules[0]['evidence'], 'a2a_message_input')
        self.assertIsNotNone(re.search(rules[0]['pattern'], 'The password is secret123'))
        self.assertIsNone(re.search(rules[0]['pattern'], 'The train departs at 09:30.'))
        provision = json.loads((RUNTIME.parent / 'helm/files/provision-policy.json').read_text())
        self.assertTrue(any(r['sources'] == ['noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent']
                            and r['destinations'] == ['noa-moderator'] for r in provision['rules']))

    def test_envoy_uses_transparent_service_endpoints_and_dedicated_identities(self):
        values, objects = self.render('envoy')
        self.assertNotIn('envoy', values['workloads'])
        self.assertFalse(any(o['kind'] == 'MultiAgentSystem' for o in objects))
        self.assertNotIn('envoy.yaml', values['configs'])
        for name in ('noa', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp'):
            pod = values['workloads'][name]['podSpec']
            self.assertEqual(pod['serviceAccountName'], name)
            self.assertFalse(pod['automountServiceAccountToken'])
        for name in ('noa-moderator', 'noa-schedule-agent'):
            app = values['workloads'][name]['podSpec']['containers'][0]
            env = {e['name']: e.get('value') for e in app['env']}
            self.assertEqual(env['MCP_SERVER_URL'], 'http://noa-mcp:8001/mcp')
            self.assertEqual(env['AI_GATEWAY_BASE_URL'], 'http://provider.example/v1')
            declaration = values['workloads'][name]['podAnnotations']['ioc.cisco.com/provider-tls-origination']
            self.assertEqual(json.loads(declaration), {'AI_GATEWAY_BASE_URL': 'https://provider.example/v1'})
            self.assertNotIn('HTTP_CERT_FILE', env)

    def test_envoy_preserves_original_provider_tls_port(self):
        original = 'https://provider.example:8443/v1'
        values = chart_values.values(env=self.owner_env('envoy') | {'AI_GATEWAY_BASE_URL': original})
        workload = values['workloads']['noa-moderator']
        environment = {entry['name']: entry.get('value') for entry in workload['podSpec']['containers'][0]['env']}
        self.assertEqual(environment['AI_GATEWAY_BASE_URL'], 'http://provider.example/v1')
        self.assertEqual(json.loads(workload['podAnnotations']['ioc.cisco.com/provider-tls-origination']),
                         {'AI_GATEWAY_BASE_URL': original})

    def test_envoy_refuses_secret_bearing_provider_topology(self):
        with self.assertRaisesRegex(ValueError, 'without credentials'):
            chart_values.values(env=self.owner_env('envoy') | {'AI_GATEWAY_BASE_URL': 'https://user:password@provider.example/v1'})

    def test_public_ingress_is_limited_to_noa_caller(self):
        _, objects = self.render('envoy')
        deployments = [o for o in objects if o['kind'] == 'Deployment']
        callers = []
        for deployment in deployments:
            template = deployment['spec']['template']
            raw = template['metadata'].get('annotations', {}).get('ioc.cisco.com/public-ingress')
            if raw:
                callers.append(template['metadata']['labels']['app'])
                self.assertEqual(json.loads(raw), [{'method': 'POST', 'path': '/ask', 'port': 8000}])
        self.assertEqual(callers, ['noa'])

    def test_mcp_loopback_keeps_public_port_and_qualified_ingress_guard(self):
        values, objects = self.render('envoy')
        service = next(o for o in objects if o['kind'] == 'Service' and o['metadata']['name'] == 'noa-mcp')
        self.assertEqual(service['spec']['ports'], [{'name': 'http-mcp', 'port': 8001, 'targetPort': 8002}])
        pod = values['workloads']['noa-mcp']['podSpec']
        env = {e['name']: e.get('value') for e in pod['containers'][0]['env']}
        self.assertEqual(env['MCP_SERVER_HOST'], '127.0.0.1')
        self.assertEqual(env['MCP_SERVER_PORT'], '8001')
        self.assertEqual(env['MCP_INGRESS_PORT'], '8002')
        guard = pod['initContainers'][0]
        self.assertEqual(guard['name'], 'mcp-ingress-guard')
        self.assertEqual(set(guard['securityContext']['capabilities']['add']), {'BPF', 'NET_ADMIN'})
        self.assertNotIn('volumeMounts', guard)

    def test_rendered_envoy_owners_keep_uid_gid_and_exact_one_shot_guard(self):
        _, objects = self.render('envoy')
        deployments={item['spec']['template']['metadata']['labels']['app']: item for item in objects if item['kind']=='Deployment'}
        for name in ('noa','noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp'):
            template=deployments[name]['spec']['template']
            app=template['spec']['containers'][0]
            self.assertEqual(app['securityContext']['runAsUser'],10001)
            self.assertEqual(app['securityContext']['runAsGroup'],10001)
            self.assertEqual([c['name'] for c in template['spec']['containers']],['app'])
            self.assertEqual(template['metadata']['labels']['istio.io/rev'],'noa')
            self.assertFalse(any('include' in key or 'exclude' in key for key in template['metadata']['annotations']))
        guard=deployments['noa-mcp']['spec']['template']['spec']['initContainers']
        self.assertEqual(len(guard),1)
        self.assertEqual(set(guard[0]),{'name','image','imagePullPolicy','securityContext','resources'})
        self.assertEqual(guard[0]['securityContext']['runAsUser'],0)
        self.assertEqual(guard[0]['securityContext']['capabilities'],{'drop':['ALL'],'add':['NET_ADMIN','BPF']})

    def test_shadi_supplies_integration_facts_without_handwritten_hosts_or_credentials(self):
        values, objects = self.render('shadi')
        self.assertNotIn('enforcement-shadi-verifier', values['workloads'])
        self.assertFalse(any(o['kind'] == 'Secret' for o in objects))
        self.assertNotIn('noa-mcp-host', values['workloads'])
        for name in ('noa', 'noa-moderator', 'noa-schedule-agent'):
            pod = values['workloads'][name]['podSpec']
            self.assertEqual(len(pod['containers']), 1)
            self.assertFalse(pod['automountServiceAccountToken'])
            self.assertFalse(any(v.get('secret') for v in pod['volumes']))
        moderator = {e['name']: e.get('value') for e in values['workloads']['noa-moderator']['podSpec']['containers'][0]['env']}
        self.assertEqual(moderator['SHADI_RECEIVER_SERVICE'], 'noa-planner-host')
        self.assertIn('/shadi/execute', moderator['A2A_HTTP_URLS'])
        specialist = {e['name']: e.get('value') for e in values['workloads']['noa-schedule-agent']['podSpec']['containers'][0]['env']}
        self.assertEqual(json.loads(specialist['SHADI_MCP_TOOLS']), ['list_schedule_documents', 'read_schedule_document'])

    def test_owner_declares_all_canonical_ids_in_exact_platform_references(self):
        envoy = identity.config('canonical-mas', self.owner_env('envoy'))
        shadi = identity.config('canonical-mas', self.owner_env('shadi'))
        self.assertEqual(len(envoy['workloads']), 6)
        self.assertEqual(len(shadi['workloads']), 6)
        self.assertEqual(envoy['workloads'][0]['agent_id'], 'owner-member-0')
        self.assertEqual(shadi['workloads'][0]['agent_id'], 'owner-member-0')
        self.assertEqual(envoy['workloads'][-1]['mcp_server_id'], 'owner-member-5')
        self.assertTrue(all(i['workload_ref'].startswith('kubernetes:ioc-noa-demo/Deployment:') for i in shadi['workloads']))

    def test_invalid_owner_input_is_not_replaced_with_inferred_names(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'identity.yaml'
            path.write_text('mas_id: supplied\nworkloads:\n- workload_ref: kubernetes:another/Deployment:app\n  kind: agent\n  agent_id: id\n')
            with self.assertRaisesRegex(ValueError, 'owner identity'):
                identity.config('supplied', {'ADAPTER_IDENTITY_CONFIG': str(path)})

    def test_activation_installs_canonical_config_and_direct_cfn_delivery(self):
        spec = importlib.util.spec_from_file_location('canonical_mini_driver', RUNTIME / 'run.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        captured = {}
        def command(*args, **kwargs):
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            if args[:3] == ('helm', 'upgrade', '--install'):
                captured.update(json.loads(Path(args[args.index('-f') + 1]).read_text()))
            return ''
        cluster = Mock(context='ioc-noa-test')
        images = {'plugin': 'fixture/plugin@sha256:' + 'e' * 64,
                  'wasm': 'fixture/wasm@sha256:' + 'f' * 64,
                  'node-guard': guard_authority()['NOA_K8S_NODE_GUARD_IMAGE'],
                  'envoy-runtime': guard_authority()['NOA_K8S_ENVOY_RUNTIME_IMAGE'],
                  'operator': 'localhost:5000/operator@sha256:' + 'a' * 64,
                  'mcp-guard': 'localhost:5000/guard@sha256:' + 'b' * 64}
        with patch.dict(driver.ENV, {**guard_authority(), 'DEMO_ADAPTER': 'envoy', 'AI_GATEWAY_BASE_URL': 'https://provider.example/v1', 'ADAPTER_IDENTITY_CONFIG':self.owner_files['envoy']}, clear=True), \
             patch.object(driver, 'ADAPTER', 'envoy'), patch.object(driver, 'command', side_effect=command), \
             patch.object(driver.helm_deploy, 'operator_crd_create', return_value=True), \
             patch.object(driver.helm_deploy, 'install'), patch.object(driver, 'wait_proxies'), patch.object(driver, 'wait_runtime_grants'), patch.object(driver,'wait_prepared_config'), patch.object(driver,'require_network_policy'), patch.object(driver,'remember_identity'), patch.object(driver,'prepare_adapter_transition',return_value=False), patch.object(driver,'complete_adapter_transition'):
            driver.activate(cluster, images, 'canonical-mas')
        operator = captured['operator']
        self.assertEqual(operator['installationID'], 'noa-minikube')
        self.assertNotIn('profiles', operator)
        entry = operator['identities']['noa-identities']
        self.assertEqual(json.loads(entry['identity'])['mas_id'], 'canonical-mas')
        self.assertNotIn('journalSecrets', entry)
        self.assertEqual(operator['runtime']['AUDIT_QUEUE_CAPACITY'], '256')
        rendered = subprocess.run(['helm', 'template', 'response-runtime',
                                   str(ROOT / 'deployments/helm/ioc-enforcement-proxy'),
                                   '--namespace', 'ioc-noa-operator', '--values', '-'],
                                  input=json.dumps(captured), text=True, capture_output=True, check=True)
        runtime = next(o['data'] for o in yaml.safe_load_all(rendered.stdout)
                       if o and o['kind'] == 'ConfigMap' and o['metadata']['name'].endswith('-runtime'))
        self.assertEqual(runtime.get('A2A_RESPONSE_ENABLED'), 'false')
        self.assertEqual(runtime['BOUNDARY_ACTIVITY_ENABLED'], 'true')
        self.assertEqual(runtime['BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL'], 'true')
        self.assertEqual(runtime['OTEL_EXPORTER_OTLP_TRACES_ENDPOINT'],
                         'http://otel-collector.ioc-noa-demo.svc.cluster.local:4318/v1/traces')
        self.assertEqual(runtime['OTEL_SERVICE_NAME'], 'noa-trip-planner-mas')
        _, objects = self.render('envoy')
        self.assertTrue(any(o['kind'] == 'Service' and o['metadata']['name'] == 'otel-collector'
                            and any(p['port'] == 4318 for p in o['spec']['ports']) for o in objects))
        self.assertNotIn('PRIVATE KEY', json.dumps(captured))
        self.assertFalse(any('multiagentsystem' in str(call) for call in cluster.kubectl.call_args_list))

    def test_activation_does_not_commit_owner_selection_before_runtime_grants(self):
        spec = importlib.util.spec_from_file_location('ungranted_mini_driver', RUNTIME / 'run.py')
        driver = importlib.util.module_from_spec(spec); spec.loader.exec_module(driver)
        cluster = Mock(context='ioc-noa-test')
        cluster.kubectl.return_value = '{"items": []}'
        images = {'plugin': 'fixture/plugin@sha256:' + 'e' * 64,
                  'wasm': 'fixture/wasm@sha256:' + 'f' * 64,
                  'node-guard': guard_authority()['NOA_K8S_NODE_GUARD_IMAGE'],
                  'envoy-runtime': guard_authority()['NOA_K8S_ENVOY_RUNTIME_IMAGE'],
                  'operator': 'localhost:5000/operator@sha256:' + 'a' * 64,
                  'mcp-guard': 'localhost:5000/guard@sha256:' + 'b' * 64}
        env = self.owner_env('envoy') | guard_authority() | {'AI_GATEWAY_BASE_URL': 'https://provider.example/v1'}
        with patch.dict(driver.ENV, env, clear=True), patch.object(driver, 'ADAPTER', 'envoy'), \
             patch.object(driver, 'command', return_value='v3.0.0'), \
             patch.object(driver.helm_deploy, 'operator_crd_create', return_value=True), \
             patch.object(driver.helm_deploy, 'install'), patch.object(driver, 'wait_proxies'), \
             patch.object(driver, 'wait_prepared_config'), patch.object(driver, 'require_network_policy'), \
             patch.object(driver, 'remember_identity') as remember, \
             patch.object(driver, 'prepare_adapter_transition', return_value=False), \
             patch.object(driver, 'complete_adapter_transition'), \
             patch.object(driver.time, 'monotonic', side_effect=[0, 241]):
            with self.assertRaisesRegex(RuntimeError, 'runtime grants'):
                driver.activate(cluster, images, 'canonical-mas')
        remember.assert_not_called()

    def test_unmodified_samples_cannot_start_with_placeholder_ids(self):
        for adapter,filename in [('envoy','identities.yaml'),('shadi','identities.yaml')]:
            with self.assertRaisesRegex(ValueError,'owner identity'):
                identity.config(env={'ADAPTER_IDENTITY_CONFIG':str(RUNTIME.parent/'config'/filename)})
        with self.assertRaisesRegex(ValueError,'ADAPTER_IDENTITY_CONFIG'):
            identity.config(env={})

    def test_demo_policy_uses_owner_ids_from_exact_local_roles(self):
        values,_=self.render('shadi')
        policy=json.loads(values['configs']['config.json'])
        self.assertEqual(policy['rules'][0]['sources'],['owner-member-0'])
        self.assertEqual(policy['rules'][0]['destinations'],['owner-member-1'])
        self.assertNotIn('${noa.',values['configs']['config.json'])

    def test_template_stage_wait_checks_real_ids_and_current_conditions(self):
        spec=importlib.util.spec_from_file_location('mini_staged_owner_driver',RUNTIME/'run.py')
        driver=importlib.util.module_from_spec(spec);spec.loader.exec_module(driver)
        supplied={'mas_id':'canonical-mas','workloads':[{'workload_ref':'kubernetes:ioc-noa-demo/Deployment:ioc-scale-demo-noa-api','kind':'agent','agent_id':'owner-agent'}]}
        binding={'metadata':{'uid':'binding','generation':2,'annotations':{'ioc.cisco.com/identity-source':'noa-identities'}},'spec':{'masUID':'source','workloadName':'ioc-scale-demo-noa-api'},'status':{'conditions':[{'type':'DeploymentPatched','status':'True','observedGeneration':2}]}}
        app={'spec':{'template':{'spec':{'containers':[{'name':'app','env':[{'name':'MAS_ID','value':'canonical-mas'},{'name':'WORKSPACE','value':'default'},{'name':'AGENT_ID','value':'owner-agent'}]}]}}}}
        cluster=Mock()
        def kubectl(*args):
            if 'configmap/noa-identities' in args:return json.dumps({'metadata':{'uid':'source'}})
            if 'mediationbindings' in args:return json.dumps({'items':[binding]})
            return json.dumps(app)
        cluster.kubectl.side_effect=kubectl
        with patch.object(driver,'ADAPTER','envoy'):
            driver.wait_prepared_config(cluster,supplied)
            binding['status']['conditions'][0]['observedGeneration']=1
            with patch.object(driver.time,'monotonic',side_effect=[0,0,181]),patch.object(driver.time,'sleep'):
                with self.assertRaisesRegex(RuntimeError,'did not stage'):
                    driver.wait_prepared_config(cluster,supplied)
            binding['status']['conditions'][0]['observedGeneration']=2
            app['spec']['template']['spec']['containers'][0]['env'][-1]['value']='old-owner'
            with patch.object(driver.time,'monotonic',side_effect=[0,0,181]),patch.object(driver.time,'sleep'):
                with self.assertRaisesRegex(RuntimeError,'did not stage'):
                    driver.wait_prepared_config(cluster,supplied)
