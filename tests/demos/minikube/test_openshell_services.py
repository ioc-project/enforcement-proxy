# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Helm preserves native routing; completed retirement restores owned originals."""
import copy
import hashlib
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

import yaml

ROOT=Path(__file__).resolve().parents[3]
sys.path.insert(0,str(ROOT/'qualification/mini-kube/noa/runtime'))
import chart_values
import helm_deploy
import names


class NativeServiceRoutingTests(unittest.TestCase):
    def fixture(self,role='client'):
        binding='native-binding';uid='binding-uid';service_uid='moderator-service-uid'
        source={'metadata':{'name':'noa-identities','namespace':'ioc-noa-operator','uid':'source-uid','resourceVersion':'1',
            'labels':{'app.kubernetes.io/managed-by':'Helm','ioc.cisco.com/identity-config':'true'},
            'annotations':{'meta.helm.sh/release-name':'noa','meta.helm.sh/release-namespace':'ioc-noa-operator'}},
            'data':{'namespace':'ioc-noa-demo','adapter':'openshell'}}
        ledger_name=binding+'-svc-'+hashlib.sha256(service_uid.encode()).hexdigest()[:10]
        original={'metadata':{'name':'ioc-noa-moderator','namespace':'ioc-noa-demo','uid':service_uid,'resourceVersion':'1',
            'labels':{'app.kubernetes.io/managed-by':'Helm','ioc.cisco.com/demo':'noa-minikube'},
            'annotations':{'meta.helm.sh/release-name':'noa-demo','meta.helm.sh/release-namespace':'ioc-noa-demo'}},
            'spec':{'clusterIP':'10.0.0.4','selector':{'app':'noa-moderator'},'ports':[{'name':'http','port':8000,'targetPort':8000,'protocol':'TCP'}]}}
        service=copy.deepcopy(original);service['metadata']['resourceVersion']='2'
        service['metadata']['annotations']['ioc.cisco.com/openshell-service-ledger']=ledger_name
        service['spec']['selector']={'ioc.cisco.com/binding':binding,'ioc.cisco.com/openshell-role':role}
        if role=='client':service['spec']['ports'][0]['targetPort']=20003
        ledger={'metadata':{'name':ledger_name,'namespace':'ioc-noa-demo','uid':'ledger-uid','resourceVersion':'1',
            'labels':{'ioc.cisco.com/binding':binding},'annotations':{'ioc.cisco.com/binding-uid':uid}},'immutable':True,'data':{'service.json':json.dumps(original)}}
        native={'metadata':{'name':binding,'namespace':'ioc-noa-demo','uid':uid,'labels':{'ioc.cisco.com/binding':binding},
            'annotations':{'ioc.cisco.com/identity-source':'noa-identities','ioc.cisco.com/openshell-source':'true'}},
            'spec':{'masUID':'source-uid','deploymentUID':'source-uid','workloadName':'noa-identities'}}
        cluster=Mock(context='ioc-noa-routing-test')
        def kubectl(*args,**kwargs):
            if 'configmap/noa-identities' in args:return json.dumps(source)
            if 'mediationbindings' in args:return json.dumps({'items':[native]})
            if 'service/ioc-noa-moderator' in args:return json.dumps(service)
            if 'configmap/'+ledger_name in args:return json.dumps(ledger)
            if 'get' in args:return ''
            raise AssertionError(args)
        cluster.kubectl.side_effect=kubectl
        return cluster,source,native,service,ledger,original

    def test_owned_active_or_drained_service_is_rendered_without_app_selector_or_port_reset(self):
        import openshell_services
        import run
        for role in ('client','retired'):
            cluster,_,_,service,_,_=self.fixture(role)
            values=chart_values.values(env={'DEMO_ADAPTER':'openshell'})
            openshell_services.prepare_values(cluster,values)
            _,objects=helm_deploy.render(run.command,resolved=values)
            rendered=next(o for o in objects if o['kind']=='Service' and o['metadata']['name']=='ioc-noa-moderator')
            self.assertEqual(rendered['spec']['selector'],service['spec']['selector'])
            self.assertEqual(rendered['spec']['ports'],service['spec']['ports'])
            cluster.apply.assert_not_called()

    def test_foreign_ledger_mixed_selector_and_changed_public_ports_are_rejected(self):
        import openshell_services
        for change in ('mixed','foreign_helm','foreign_source','foreign_binding','foreign_ledger','wrong_uid','ports'):
            cluster,source,binding,service,ledger,_=self.fixture()
            if change=='mixed':service['spec']['selector']['app']='noa-moderator'
            elif change=='foreign_helm':service['metadata']['annotations']['meta.helm.sh/release-name']='foreign'
            elif change=='foreign_source':source['metadata']['uid']='another-source'
            elif change=='foreign_binding':binding['metadata']['annotations']['ioc.cisco.com/openshell-source']='false'
            elif change=='foreign_ledger':ledger['metadata']['annotations']['ioc.cisco.com/binding-uid']='foreign'
            elif change=='wrong_uid':service['metadata']['uid']='replacement-service'
            elif change=='ports':service['spec']['ports'][0]['port']=9443
            with self.subTest(change=change),self.assertRaises(ValueError):
                openshell_services.prepare_values(cluster,chart_values.values(env={'DEMO_ADAPTER':'openshell'}))
            self.assertTrue(all('get' in c.args for c in cluster.kubectl.call_args_list))

    def test_install_uses_one_verified_snapshot_for_render_and_upgrade(self):
        cluster,_,_,service,_,_=self.fixture()
        captured={}
        def command(*args,data=None):
            if args[:2]==('helm','version'):return 'v3.0.0'
            if args[:2]==('helm','template'):captured['render']=json.loads(data)
            if args[:3]==('helm','upgrade','--install'):captured['upgrade']=json.loads(Path(args[args.index('-f')+1]).read_text())
            return ''
        values=chart_values.values(env={'DEMO_ADAPTER':'openshell'})
        def invoke(path, action):
            self.assertEqual(action, 'apply-platform')
            config = yaml.safe_load(path.read_text())
            captured['upgrade'] = json.loads(Path(config['platform']['values_files'][0]).read_text())
            return {'phase': 'Applied'}
        with tempfile.TemporaryDirectory() as directory, \
                patch.object(helm_deploy.cli_runtime, 'DEMO', Path(directory)), \
                patch.object(helm_deploy.cli_runtime.demo_cli, 'invoke', side_effect=invoke), \
                patch.object(chart_values,'values',return_value=values):
            helm_deploy.install(cluster,command)
        self.assertEqual(captured['render']['nativeServiceRouting'],captured['upgrade']['nativeServiceRouting'])
        self.assertEqual(captured['upgrade']['nativeServiceRouting']['noa-moderator']['selector'],service['spec']['selector'])


class NativeServiceRetirementTests(unittest.TestCase):
    def test_retired_adapter_owned_alias_cannot_be_restored(self):
        import adapter_transition
        owner = 'ioc-shadi-b149139fa2219fb524de'
        for current_owner in (owner, 'ioc-shadi-' + 'f' * 20):
            cluster, _, binding, service, ledger, original = NativeServiceRoutingTests().fixture('retired')
            name, ledger_name = 'noa-moderator-host', ledger['metadata']['name']
            original['metadata'].update(name=name, labels={'ioc.cisco.com/binding': owner}, annotations={})
            original['spec']['ports'] = [{'name': 'slim', 'port': 46357, 'targetPort': 46357, 'protocol': 'TCP'}]
            service['metadata'].update(name=name, labels={'ioc.cisco.com/binding': current_owner})
            service['metadata']['annotations'] = {'ioc.cisco.com/openshell-service-ledger': ledger_name}
            ledger['data']['service.json'] = json.dumps(original)
            changes = []

            def kubectl(*args, **kwargs):
                if 'get' in args:
                    objects = {'services': {'items': [service]}, 'service/' + name: service,
                               'configmap/' + ledger_name: ledger}
                    return json.dumps(objects[args[3]])
                changes.append((args, kwargs))
                return ''

            cluster.kubectl.side_effect = kubectl
            bindings = {binding['metadata']['name']: binding['metadata']['uid']}
            with self.subTest(owner=current_owner), tempfile.TemporaryDirectory() as directory:
                journal, path = {'source_uid': 'source-uid'}, Path(directory) / 'retirement.json'
                with self.assertRaisesRegex(ValueError, 'ledger ownership differs'):
                    adapter_transition.restore_openshell_services(cluster, bindings, journal, path)
                self.assertEqual(changes, [])

    def test_completed_down_restores_services_before_reporting_success(self):
        import openshell_runtime
        import adapter_transition
        from tests.demos.minikube.test_openshell_runtime import RetiredSourceTransitionTests
        cluster=RetiredSourceTransitionTests().cluster()
        with tempfile.TemporaryDirectory() as directory,patch.object(adapter_transition.cli_runtime,'down',return_value={'phase':'Retired'}),patch.object(openshell_runtime,'DEMO',Path(directory)),patch.object(adapter_transition,'restore_openshell_services') as restore:
            openshell_runtime.down(cluster,cluster.identity,{})
        restore.assert_called_once()
        self.assertEqual(restore.call_args.args[1],{'binding-noa-identities':'binding-noa-identities-uid'})

    def test_live_original_pod_prevents_service_restoration(self):
        import openshell_runtime
        import adapter_transition
        from tests.demos.minikube.test_openshell_runtime import RetiredSourceTransitionTests
        cluster=RetiredSourceTransitionTests().cluster();cluster.keep_pods=True
        # Prove the Pod belongs to one of the selected stopped source owners.
        original=cluster.kubectl
        selected=next(w['workload_ref'].split('/Deployment:')[1] for w in cluster.identity['workloads'] if w['agent_id']=='noa-moderator')
        def kubectl(*args,**kwargs):
            if 'pods,replicasets' in args:return json.dumps({'items':[
                {'kind':'ReplicaSet','metadata':{'uid':'source-rs','ownerReferences':[{'kind':'Deployment','uid':selected+'-uid','controller':True}]}},
                {'kind':'Pod','metadata':{'uid':'source-pod','ownerReferences':[{'kind':'ReplicaSet','uid':'source-rs','controller':True}]}}]})
            return original(*args,**kwargs)
        cluster.kubectl=kubectl
        with tempfile.TemporaryDirectory() as directory,patch.object(adapter_transition.cli_runtime,'down',return_value={'phase':'Retired'}),patch.object(openshell_runtime,'DEMO',Path(directory)),patch.object(adapter_transition,'restore_openshell_services') as restore:
            with self.assertRaisesRegex(RuntimeError,'source Pods'):openshell_runtime.down(cluster,cluster.identity,{})
        restore.assert_not_called()


if __name__=='__main__':unittest.main()
