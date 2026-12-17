# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Adapter replacement retires admission and drains proven owners before deletion."""
import copy,json,sys,tempfile,unittest
from pathlib import Path
from unittest.mock import patch
ROOT=Path(__file__).resolve().parents[3];sys.path.insert(0,str(ROOT/'qualification/mini-kube/noa/runtime'))
import adapter_transition as transition

class Cluster:
    context='ioc-noa-transition'
    def __init__(self,adapter='envoy'):
        self.events=[];self.retire=True;self.keep_pods=False;self.orphan=False;self.empty_seen=False;self.drained=False
        self.identity={'workspace':'default','mas_id':'owner-mas','workloads':[{'workload_ref':'kubernetes:ioc-noa-demo/Deployment:'+name,'kind':'agent','agent_id':name+'-id'} for name in ('noa','noa-moderator')],'external_destinations':[]}
        self.source={'metadata':{'name':'noa-identities','namespace':'ioc-noa-operator','uid':'source-uid','resourceVersion':'1','labels':{'app.kubernetes.io/managed-by':'Helm','ioc.cisco.com/identity-config':'true'},'annotations':{'meta.helm.sh/release-name':'noa','meta.helm.sh/release-namespace':'ioc-noa-operator'}},'data':{'namespace':'ioc-noa-demo','adapter':adapter,'identity.yaml':json.dumps(self.identity)}}
        self.bindings={}
        for name in (('noa','noa-moderator') if adapter=='envoy' else ('noa-identities',)):
            binding='binding-'+name
            self.bindings[binding]={'metadata':{'name':binding,'namespace':'ioc-noa-demo','uid':binding+'-uid','resourceVersion':'1','annotations':{'ioc.cisco.com/identity-source':'noa-identities'}},'spec':{'masUID':'source-uid','masID':'owner-mas','workloadName':name,'configurationHash':'generation'},'status':{'runtimeGate':{'revoked':False,'pods':{'old-pod':['10.0.0.1']}},'phase':'Active'}}
        self.deployments={}
        for name in ('noa','noa-moderator'):
            binding='binding-'+name if adapter=='envoy' else 'binding-noa-identities'
            self.deployments[name]={'metadata':{'name':name,'namespace':'ioc-noa-demo','uid':name+'-uid','resourceVersion':'1','labels':{'app.kubernetes.io/managed-by':'Helm','ioc.cisco.com/demo':'noa-minikube'},'annotations':{'meta.helm.sh/release-name':'noa-demo','meta.helm.sh/release-namespace':'ioc-noa-demo'}},'spec':{'replicas':1,'template':{'metadata':{'labels':{'ioc.cisco.com/binding':binding}},'spec':{}}}}
    def kubectl(self,*argv,data=None,**kwargs):
        args=list(argv);payload=json.loads(args[args.index('--patch')+1]) if '--patch' in args else (json.loads(data) if data else None);self.events.append((args,payload))
        if 'patch' in args:
            target=args[args.index('patch')+1];patch=payload
            if target=='configmap/noa-identities':
                self.source['data']['identity.yaml']=patch[-1]['value'];self.empty_seen=True
            else:
                name=target.split('/')[1];self.deployments[name]['spec']['replicas']=0
            return '{}'
        if '--raw' in args:
            path=args[args.index('--raw')+1];options=json.loads(data);name=path.rsplit('/',1)[1]
            assert self.drained,'deletion before unlabelled RS-owned old Pod drained'
            target=self.deployments if '/deployments/' in path else self.bindings
            assert options['preconditions']['uid']==target[name]['metadata']['uid']
            assert options['preconditions']['resourceVersion']==target[name]['metadata']['resourceVersion']
            del target[name];return '{}'
        if 'configmap/noa-identities' in args:return json.dumps(self.source) if self.source is not None else ''
        if 'mediationbindings' in args:
            if self.empty_seen and self.retire:
                for b in self.bindings.values():b['status'].update(runtimeGate={'revoked':True,'pods':{}},phase='Retired')
            return json.dumps({'items':list(self.bindings.values())})
        if 'deployments' in args:return json.dumps({'items':list(self.deployments.values())})
        if 'pods,replicasets' in args:
            stopped=all(x['spec']['replicas']==0 for x in self.deployments.values())
            if stopped and not self.keep_pods:
                self.drained=True;return '{"items":[]}'
            # Deliberately no binding label: provenance must follow RS->Deployment UID.
            return json.dumps({'items':([] if self.orphan and stopped else [{'kind':'ReplicaSet','metadata':{'uid':'old-rs','ownerReferences':[{'kind':'Deployment','uid':'noa-uid','controller':True}]}}])+[{'kind':'Pod','metadata':{'uid':'old-pod','ownerReferences':[{'kind':'ReplicaSet','uid':'old-rs','controller':True}]}}]})
        if 'get' in args:
            target=args[args.index('get')+1];kind,name=target.split('/',1);items=self.deployments if kind=='deployment' else self.bindings
            return json.dumps(items[name]) if name in items else ''
        raise AssertionError(args)

class AdapterTransitionTest(unittest.TestCase):
    def setUp(self):
        # Simulate the external installed CLI's source publication. Transition
        # ownership, journal, drain and deletion checks remain real.
        def retire(cluster, *, source=None):
            retired = json.loads(cluster.source['data']['identity.yaml'])
            retired['workloads'] = []
            cluster.kubectl('-n', transition.OPERATOR_NAMESPACE, 'patch',
                'configmap/' + transition.SOURCE, '--type=json', '--patch',
                json.dumps([{'op': 'replace', 'path': '/data/identity.yaml',
                             'value': json.dumps(retired)}]))
        installed = patch.object(transition.cli_runtime, 'retire', side_effect=retire)
        installed.start()
        self.addCleanup(installed.stop)
    def run_transition(self,cluster,target,timeout=10):
        clock=[0.0]
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/'transition.json'
            with patch.object(transition.time,'monotonic',side_effect=lambda:clock[0]),patch.object(transition.time,'sleep',side_effect=lambda n:clock.__setitem__(0,clock[0]+n)):
                result=transition.prepare(cluster,cluster.identity,target,path,timeout=timeout)
            return result,json.loads(path.read_text()) if path.exists() else None
    def test_envoy_retires_and_drains_before_exact_deployment_and_binding_deletion(self):
        c=Cluster();result,journal=self.run_transition(c,'openshell')
        self.assertTrue(result);self.assertEqual(journal['phase'],'retired');self.assertEqual(c.source['metadata']['uid'],'source-uid');self.assertEqual(c.source['data']['adapter'],'envoy');self.assertEqual(json.loads(c.source['data']['identity.yaml'])['workloads'],[])
        self.assertFalse(c.deployments);self.assertFalse(c.bindings)
        self.assertTrue(all('/deployments/' in e[0][e[0].index('--raw')+1] or '/mediationbindings/' in e[0][e[0].index('--raw')+1] for e in c.events if '--raw' in e[0]))
    def test_foreign_helm_owner_stops_before_retirement_mutation(self):
        c=Cluster();c.deployments['noa']['metadata']['annotations']['meta.helm.sh/release-name']='foreign'
        with self.assertRaisesRegex(ValueError,'ownership'):self.run_transition(c,'openshell')
        self.assertFalse(any('patch' in args for args,_ in c.events))
    def test_unrevoked_admission_cannot_scale_or_delete(self):
        c=Cluster();c.retire=False
        with self.assertRaisesRegex(RuntimeError,'retirement'):self.run_transition(c,'openshell',timeout=2)
        self.assertFalse(any('--raw' in args or ('patch' in args and 'deployment/' in str(args)) for args,_ in c.events))
    def test_unlabelled_old_rs_owned_pod_blocks_deletion_and_preserves_guard(self):
        c=Cluster();c.keep_pods=True
        with self.assertRaisesRegex(RuntimeError,'Pods'):self.run_transition(c,'openshell',timeout=2)
        self.assertFalse(any('--raw' in args for args,_ in c.events));self.assertEqual(c.deployments['noa']['spec']['template']['metadata']['labels']['ioc.cisco.com/binding'],'binding-noa')
    def test_failed_retirement_publication_resumes_only_same_source_and_identity(self):
        c=Cluster();original=c.kubectl;fail=[True]
        def kubectl(*args,**kwargs):
            if 'patch' in args and 'configmap/noa-identities' in args and fail[0]:
                fail[0]=False;raise RuntimeError('resourceVersion conflict')
            return original(*args,**kwargs)
        c.kubectl=kubectl
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/'transition.json'
            with self.assertRaisesRegex(RuntimeError,'conflict'):transition.prepare(c,c.identity,'openshell',path)
            self.assertEqual(json.loads(c.source['data']['identity.yaml']),c.identity)
            self.assertTrue(transition.prepare(c,c.identity,'openshell',path));self.assertEqual(json.loads(path.read_text())['phase'],'retired')

    def test_retired_target_resumes_only_after_native_owner_verification(self):
        from unittest.mock import patch

        cluster = Cluster()
        self.enterContext(patch.object(transition.identity.names, 'deployment', side_effect=lambda name, env=None: name))
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'transition.json'
            transition.prepare(cluster, cluster.identity, 'openshell', path)
            projected = transition.identity.projection(cluster.identity, 'openshell')
            cluster.source['data'].update(adapter='openshell', **{'identity.yaml': json.dumps(dict(projected, workloads=[]))})
            cluster.events.clear()
            with self.assertRaisesRegex(ValueError, 'one exact source binding'):
                transition.prepare(cluster, cluster.identity, 'openshell', path)
            with patch.object(transition, '_verify_completed_native_retirement') as verify:
                self.assertFalse(transition.prepare(cluster, cluster.identity, 'openshell', path))
                self.assertNotEqual(projected, cluster.identity)
                verify.assert_called_once_with(cluster, cluster.source, {}, projected)
            self.assertFalse(any('patch' in args or '--raw' in args for args, _ in cluster.events))

    def test_target_publication_resumes_barrier_without_deleting_target_generation(self):
        c=Cluster()
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/'transition.json';transition.prepare(c,c.identity,'openshell',path)
            c.source['data'].update(adapter='openshell',**{'identity.yaml':json.dumps(transition.identity.projection(c.identity,'openshell'))})
            c.deployments['noa']={'metadata':{'uid':'replacement-uid'}};c.events.clear()
            self.assertFalse(transition.prepare(c,c.identity,'openshell',path))
            self.assertFalse(any('patch' in args or '--raw' in args for args,_ in c.events))
            self.assertEqual(c.deployments['noa']['metadata']['uid'],'replacement-uid')
            transition.complete(c,c.identity,'openshell',path);self.assertEqual(json.loads(path.read_text())['phase'],'complete')

    def test_pending_transition_cannot_recreate_a_missing_source(self):
        c=Cluster()
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/'transition.json';transition.prepare(c,c.identity,'openshell',path)
            c.source=None;c.events.clear()
            with self.assertRaisesRegex(ValueError,'source UID'):transition.prepare(c,c.identity,'openshell',path)
            self.assertFalse(any('patch' in args or '--raw' in args for args,_ in c.events))

    def test_removed_replicaset_cannot_hide_its_unlabelled_old_pod(self):
        c=Cluster();c.keep_pods=True;c.orphan=True
        with self.assertRaisesRegex(RuntimeError,'Pods'):self.run_transition(c,'openshell',timeout=2)
        self.assertFalse(any('--raw' in args for args,_ in c.events))

    def test_same_adapter_is_read_only(self):
        c=Cluster();result,journal=self.run_transition(c,'envoy');self.assertFalse(result);self.assertIsNone(journal);self.assertFalse(any('patch' in args or '--raw' in args for args,_ in c.events))

class TransitionEntryPointTest(unittest.TestCase):
    def driver(self):
        import importlib.util
        spec=importlib.util.spec_from_file_location('transition_entry_driver',ROOT/'qualification/mini-kube/noa/runtime/run.py')
        module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module);return module

    def test_adopt_cannot_update_target_helm_before_transition_finishes(self):
        from unittest.mock import Mock
        import identity
        driver=self.driver();cluster=Mock(context='ioc-noa-transition');cluster.kubectl.return_value='';supplied=Cluster().identity
        with patch.object(driver,'ENV',{'ADAPTER_IDENTITY_CONFIG':'/owner.yaml'}),patch.object(driver,'resolve_identity'),patch.object(identity,'demo_config',return_value=supplied),patch.object(driver,'prepare_adapter_transition',side_effect=RuntimeError('drain incomplete')),patch.object(driver.helm_deploy,'install') as install,patch.object(driver,'activate') as activate:
            with self.assertRaisesRegex(RuntimeError,'drain incomplete'):driver.adopt(cluster,{})
        install.assert_not_called();activate.assert_not_called()

    def test_up_cannot_update_target_helm_before_transition_finishes(self):
        from unittest.mock import Mock
        import contextlib,identity
        driver=self.driver();cluster=Mock(context='ioc-noa-transition');cluster.kubectl.return_value='';cluster.forward.return_value=contextlib.nullcontext('http://registry.invalid');supplied=Cluster().identity
        with tempfile.TemporaryDirectory() as directory,patch.object(driver,'ENV',{'ADAPTER_IDENTITY_CONFIG':'/owner.yaml'}),patch.object(driver,'LOCAL_IMAGES',()),patch.object(driver,'IMAGE_SOURCES',{'node-guard':'guard'}),patch.object(driver.node_guard_transition,'check_backends'),patch.object(driver,'deployment_image_keys',return_value=set()),patch.object(driver,'resolve_identity'),patch.object(driver,'require_network_policy'),patch.object(driver,'registry'),patch.object(driver,'credentials',return_value={'llm-base':'https://provider.invalid/v1','llm-key':'test','llm-model':'model'}),patch.object(driver,'command',return_value=''),patch.object(identity,'demo_config',return_value=supplied),patch.object(identity,'config',return_value=supplied),patch.object(driver,'prepare_adapter_transition',side_effect=RuntimeError('drain incomplete')),patch.object(driver.helm_deploy,'install') as install,patch.object(driver,'configure') as configure:
            with self.assertRaisesRegex(RuntimeError,'drain incomplete'):driver.up(cluster,Path(directory))
        install.assert_not_called();configure.assert_not_called()

    def test_direct_activation_stages_stopped_target_after_transition(self):
        from unittest.mock import Mock
        import identity
        driver=self.driver();cluster=Mock(context='ioc-noa-transition');cluster.kubectl.return_value='';supplied=Cluster().identity
        images={name:'registry.invalid/'+name+'@sha256:'+'a'*64 for name in ('operator','mcp-guard')}
        with patch.object(driver,'ADAPTER','envoy'),patch.object(driver,'ENV',{}),patch.object(identity,'demo_config',return_value=supplied),patch.object(driver,'require_network_policy'),patch.object(driver,'prepare_adapter_transition',return_value=True) as transition,patch.object(driver.helm_deploy,'install',side_effect=RuntimeError('stopped target staged')) as install,patch.object(driver,'command') as command:
            with self.assertRaisesRegex(RuntimeError,'stopped target staged'):driver.activate(cluster,images,'owner-mas')
        transition.assert_called_once_with(cluster,supplied)
        self.assertEqual(install.call_args.kwargs,{'activate':False,'ce_active':True});command.assert_not_called()
