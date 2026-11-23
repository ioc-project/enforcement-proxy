# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Both native adapters retain one owner identity and stable application roles."""
import copy
import importlib.util
import json
import os
import subprocess
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch
import uuid
import yaml

ROOT=Path(__file__).resolve().parents[3]
DEMO=ROOT/'demos/mini-kube/noa'
sys.path.insert(0,str(DEMO/'runtime'))
import chart_values
import identity
import onboarding


def driver():
    spec=importlib.util.spec_from_file_location('noa_unified_driver',DEMO/'runtime/run.py')
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module);return module


class StableAdapterIdentityTest(unittest.TestCase):
    def test_shadi_applications_use_private_socket_group_without_host_uid(self):
        values = chart_values.values(env={'DEMO_ADAPTER': 'shadi'})
        for name in ('noa', 'noa-moderator', 'noa-schedule-agent',
                     'noa-itinerary-agent', 'noa-concierge-agent'):
            with self.subTest(workload=name):
                security = values['workloads'][name]['podSpec']['securityContext']
                self.assertEqual(security['runAsUser'], 10001)
                self.assertEqual(security['fsGroup'], 65532)
                self.assertEqual(security['runAsGroup'], 10001)
                self.assertTrue(security['runAsNonRoot'])

    def setUp(self):
        environment=patch.dict(os.environ,{},clear=False);environment.start();self.addCleanup(environment.stop)

    def owner(self,directory):
        supplied=yaml.safe_load((DEMO/'config/identities.yaml').read_text())
        supplied['mas_id']='owner-mas'
        for index,item in enumerate(supplied['workloads']):
            item['mcp_server_id' if item['kind']=='mcp_server' else 'agent_id']='member-'+str(index)
        supplied['external_destinations'][0]['agent_id']='owner-provider'
        path=Path(directory)/'identities.yaml';path.write_text(yaml.safe_dump(supplied));return path,supplied

    def test_one_complete_six_member_yaml_is_valid_with_stable_aliases_for_both_adapters(self):
        spec=importlib.util.spec_from_file_location('noa_unified_expected',DEMO/'verification/deployment_identity.py')
        expected=importlib.util.module_from_spec(spec);spec.loader.exec_module(expected)
        with tempfile.TemporaryDirectory() as directory:
            path,supplied=self.owner(directory)
            for adapter in ('envoy','shadi'):
                parsed=identity.demo_config(env={'DEMO_ADAPTER':adapter,'ADAPTER_IDENTITY_CONFIG':str(path)})
                self.assertEqual(parsed,supplied)
                aliases=expected.load_deployment_identity(adapter,path)
                self.assertEqual(aliases.route('noa-caller','noa-moderator'),('member-0','member-1'))
                self.assertEqual(aliases.route('noa-planner','noa-mcp'),('member-1','member-5'))

    def test_native_envoy_caller_is_thin_http_and_ce_policy_is_identical(self):
        with tempfile.TemporaryDirectory() as directory:
            path,_=self.owner(directory)
            values={adapter:chart_values.values(mas_id='owner-mas',env={'DEMO_ADAPTER':adapter,'ADAPTER_IDENTITY_CONFIG':str(path)}) for adapter in ('envoy','shadi')}
        envoy=values['envoy'];caller=envoy['workloads']['noa']['podSpec']['containers'][0]
        moderator=envoy['workloads']['noa-moderator']['podSpec']['containers'][0]
        self.assertEqual(caller['command'],['/app/bin/python','/demo-runtime/noa_demo/ingress.py'])
        self.assertEqual({x['name']:x.get('value') for x in caller['env']},{'NOA_MODERATOR_URL':'http://noa-moderator:8000'})
        self.assertEqual(caller['readinessProbe']['httpGet']['path'], '/live')
        self.assertEqual(next(x['value'] for x in moderator['env'] if x['name']=='AGENT_ROLE'),'moderator')
        self.assertTrue(envoy['workloads']['noa']['adoptable'])
        self.assertEqual(values['envoy']['configs']['config.json'],values['shadi']['configs']['config.json'])
        policy=json.loads(values['envoy']['configs']['config.json'])
        ingress=next(rule for rule in policy['rules'] if rule['id']=='NOA_INGRESS')
        self.assertEqual(ingress['sources'],['member-0']);self.assertEqual(ingress['destinations'],['member-1'])

    def test_envoy_transport_policies_follow_real_caller_and_moderator_roles(self):
        values=chart_values.values(env={'DEMO_ADAPTER':'envoy'})
        raw=subprocess.check_output(['helm','template','noa',str(DEMO/'helm'),'--namespace','ioc-noa-demo','--values','-'],input=json.dumps(values),text=True)
        objects=[o for o in yaml.safe_load_all(raw) if o]
        policies={o['metadata']['name']:o for o in objects if o['kind']=='NetworkPolicy'}
        self.assertEqual(policies['noa-moderator-ingress']['spec']['ingress'][0]['from'][0]['podSelector']['matchLabels'],{'app':'noa'})
        self.assertEqual(policies['noa-schedule-agent-ingress']['spec']['ingress'][0]['from'][0]['podSelector']['matchLabels'],{'app':'noa-moderator'})
        # The operator owns the protected egress fence; chart-owned additive
        # Egress allowances would invalidate it. Ingress remains role-specific.
        self.assertNotIn('noa-egress', policies)
        self.assertNotIn('noa-moderator-egress', policies)
        self.assertTrue(all(o['spec']['policyTypes'] == ['Ingress'] for o in policies.values()))
        peers={o['metadata']['name']:o['spec']['mtls']['mode'] for o in objects if o['kind']=='PeerAuthentication'}
        self.assertEqual(peers['noa'],'PERMISSIVE');self.assertEqual(peers['noa-moderator'],'STRICT')
        authorizations={o['metadata']['name']:o['spec']['rules'][0]['from'][0]['source']['principals'] for o in objects if o['kind']=='AuthorizationPolicy'}
        self.assertEqual(authorizations['noa-moderator'],['cluster.local/ns/ioc-noa-demo/sa/noa'])
        self.assertIn('cluster.local/ns/ioc-noa-demo/sa/noa-moderator',authorizations['noa-schedule-agent'])
        self.assertNotIn('cluster.local/ns/ioc-noa-demo/sa/noa',authorizations['noa-schedule-agent'])
        runtime=next(o for o in objects if o['kind']=='ConfigMap' and o['metadata']['name']=='demo-runtime')
        self.assertEqual(runtime['data']['ingress.py'],(DEMO/'application/noa_demo/ingress.py').read_text())

    def test_legacy_receipt_is_rejected_before_registry_calls(self):
        provisioner=onboarding.provisioner
        with tempfile.TemporaryDirectory() as directory:
            output=Path(directory);(output/provisioner.RECEIPT_NAME).write_text('{"version":1}')
            client=Mock(base='http://management.invalid')
            with self.assertRaises(provisioner.ProvisioningError):
                provisioner.provision(client,onboarding.config(),'ioc-noa-demo',output)
            client.call.assert_not_called()

    def test_owner_selection_and_provisioning_directory_survive_adapter_switch(self):
        current=driver();cluster=Mock(context='ioc-noa-unified')
        with patch.object(current,'ENV',{}):
            with patch.object(current,'ADAPTER','envoy'):
                first=(current.selection_file(cluster),current.provisioning_output(cluster))
            with patch.object(current,'ADAPTER','shadi'):
                self.assertEqual((current.selection_file(cluster),current.provisioning_output(cluster)),first)
        with tempfile.TemporaryDirectory() as directory:
            path,_=self.owner(directory);selected=Path(directory)/'selection.json'
            with patch.object(current,'selection_file',return_value=selected),patch.object(current,'ENV',{'ADAPTER_IDENTITY_CONFIG':str(path)}),patch.object(current,'ADAPTER','envoy'):
                current.remember_identity(cluster)
            before=selected.read_bytes()
            with patch.object(current,'selection_file',return_value=selected),patch.object(current,'ENV',{}),patch.object(current,'ADAPTER','shadi'):
                current.resolve_identity(cluster);self.assertEqual(current.ENV['ADAPTER_IDENTITY_CONFIG'],str(path.resolve()))
            self.assertEqual(selected.read_bytes(),before)

    def test_explicit_bootstrap_creates_one_mas_and_immutable_artifacts_across_adapters(self):
        provisioner=onboarding.provisioner;config=onboarding.config();workspace=str(uuid.uuid4());node=str(uuid.uuid4());ce=str(uuid.uuid4());created=[]
        class Management:
            base='http://management.invalid'
            def call(self,path,method='GET',body=None,accept=()):
                if path=='/api/workspaces':return {'workspaces':[{'id':workspace,'name':'Default Workspace','cfn_id':node}]}
                if path=='/api/cognition-fabric-nodes':return {'nodes':[{'id':node,'name':'noa-minikube','status':'online'}]}
                if path=='/api/cognition-engines':return {'cognition_engines':[{'id':ce,'ce_type':config['ce_type'],'enforcing_url':config['ce_address'],'cfn_id':node,'status':'online'}]}
                collection='/api/workspaces/'+workspace+'/multi-agentic-systems'
                if path==collection and method=='POST':
                    detail=copy.deepcopy(body);detail['id']=str(uuid.uuid4());detail['mcp_servers'][0]['id']=str(uuid.uuid4());created.append(detail);return detail
                if created and path==collection+'/'+created[0]['id'] and method=='GET':return created[0]
                if created and path==collection+'/'+created[0]['id']+'/cognition-engines' and method=='POST':return {}
                raise AssertionError((method,path))
        with tempfile.TemporaryDirectory() as directory:
            output=Path(directory);client=Management();origin='kubernetes:ioc-noa-unified/namespace:ioc-noa-demo/service:ioc-scale-cf-mgmt-svc:9000'
            first=provisioner.provision(client,config,'ioc-noa-demo',output,cfn_name='noa-minikube',adapter='envoy',management_origin=origin)
            before={name:(output/name).read_bytes() for name in (*provisioner.ARTIFACT_NAMES,provisioner.RECEIPT_NAME)}
            second=provisioner.provision(client,config,'ioc-noa-demo',output,cfn_name='noa-minikube',adapter='shadi',management_origin=origin)
            self.assertEqual(first,second);self.assertEqual(len(created),1)
            self.assertEqual({name:(output/name).read_bytes() for name in before},before)
            receipt=json.loads(before[provisioner.RECEIPT_NAME]);self.assertEqual(receipt['version'],2);self.assertNotIn('adapter',receipt)
            supplied=json.loads(before['identities.json']);self.assertEqual(len(supplied['workloads']),6)
            for adapter in ('envoy','shadi'):
                actual=provisioner.validate_local_artifacts(config,'ioc-noa-demo',output,cfn_name='noa-minikube',adapter=adapter,ce_template_path=DEMO/'helm/files/provision-policy.json',management_origin=origin)
                self.assertEqual(actual,supplied)
