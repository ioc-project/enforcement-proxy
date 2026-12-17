# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Public native OpenShell lifecycle contracts without live infrastructure."""
import copy
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'qualification/mini-kube/noa/runtime'))
import chart_values
import identity
import names


class OpenShellRuntimeTests(unittest.TestCase):
    def owner(self):
        return {'workspace': 'default', 'mas_id': 'mas', 'workloads': [
            {'workload_ref': 'kubernetes:ioc-noa-demo/Deployment:' + names.deployment(role),
             'kind': 'mcp_server' if role == 'noa-mcp' else 'agent',
             'mcp_server_id' if role == 'noa-mcp' else 'agent_id': role}
            for role in ('noa', 'noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp')],
            'external_destinations': [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': 'provider'}]}

    def test_projection_preserves_owner_and_excludes_only_routing_ingress(self):
        original = self.owner(); before = copy.deepcopy(original)
        selected = identity.projection(original, 'openshell')
        self.assertEqual(len(selected['workloads']), 5)
        self.assertFalse(any(w['agent_id'] == 'noa' for w in selected['workloads'] if w['kind'] == 'agent'))
        self.assertEqual(original, before)
        self.assertEqual(identity.projection(original, 'envoy'), before)

    def test_chart_publishes_supported_native_templates_and_ungated_ingress(self):
        values = chart_values.values(env={'DEMO_ADAPTER': 'openshell'}, mas_id='mas', activate=False)
        for role in ('noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp'):
            workload = values['workloads'][role]
            self.assertEqual(workload['replicas'], 0)
            pod = workload['podSpec']; app = pod['containers'][0]
            self.assertEqual(len(pod['containers']), 1)
            self.assertEqual(app['command'], ['/app/bin/python', '-m', 'noa_demo.openshell'])
            self.assertIn('exec', app['readinessProbe'])
            self.assertFalse(set(app) & {'resources', 'volumeMounts', 'securityContext', 'livenessProbe'})
            self.assertFalse(set(pod) & {'volumes', 'securityContext', 'initContainers'})
        self.assertEqual(values['workloads']['noa']['replicas'], 0)
        self.assertEqual(values['workloads']['noa']['imageKey'], 'openshell-mas')
        self.assertFalse(values['protectedLocal'])

    def test_sources_stay_stopped_before_and_after_adoption(self):
        for mas_id,activate in (('',False),('',True),('mas',False),('mas',True)):
            values=chart_values.values(env={'DEMO_ADAPTER':'openshell','DEMO_BOOTSTRAP':'no'},mas_id=mas_id,activate=activate)
            for role in ('noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp'):
                self.assertEqual(values['workloads'][role]['replicas'],0)
                self.assertEqual(values['workloads'][role]['deploymentAnnotations'],{'ioc.cisco.com/openshell-replicas':'1'})

    def test_containerd_import_uses_explicit_foreign_platform_and_immutable_ref(self):
        import native_images
        cluster = Mock(context='ioc-noa-test')
        cluster.kubectl.return_value = json.dumps({'items': [{'status': {'nodeInfo': {'containerRuntimeVersion': 'containerd://2.2', 'architecture': 'arm64'}}}]})
        calls = []
        def command(*args, **kwargs):
            calls.append(args)
            if args[:3] == ('docker', 'image', 'inspect'):
                return json.dumps([{'Architecture': 'amd64', 'Os': 'linux'}])
            if args[:2] == ('crane', 'digest'):
                return 'sha256:' + 'a' * 64
            return ''
        ref = native_images.push_local(cluster, command, 'cf', 'cached:cf', 'http://127.0.0.1:5000')
        self.assertEqual(ref, 'localhost:5000/cf@sha256:' + 'a' * 64)
        pull = next(c for c in calls if 'pull' in c and 'ctr' in c)
        self.assertIn('--platform', pull); self.assertIn('linux/amd64', pull)
        self.assertIn('--plain-http', pull)

    def test_strict_runtime_requires_node_feature_before_installation(self):
        import openshell_runtime as openshell
        cluster = Mock()
        for status in ({'nodeInfo': {'containerRuntimeVersion': 'docker://1'}},
                       {'nodeInfo': {'containerRuntimeVersion': 'containerd://2'}, 'features': {'supplementalGroupsPolicy': False}}):
            cluster.kubectl.return_value = json.dumps({'items': [{'status': status}]})
            with self.assertRaises(ValueError): openshell.require_strict_runtime(cluster)
        cluster.apply.assert_not_called()



class OpenShellLifecycleTests(unittest.TestCase):
    def driver(self):
        import importlib.util
        spec = importlib.util.spec_from_file_location('openshell_lifecycle_driver', ROOT / 'qualification/mini-kube/noa/runtime/run.py')
        module = importlib.util.module_from_spec(spec); spec.loader.exec_module(module); return module

    def test_local_build_selects_middleware_without_rebuilding_shadi_verifier(self):
        current = self.driver()
        with tempfile.TemporaryDirectory() as directory, patch.object(current, 'ADAPTER', 'openshell'), patch.object(current, 'command', side_effect=lambda *args: directory if args[:2] == ('go', 'env') else '') as run:
            current.build_binaries(Path(directory))
        build = next(c.args[-1] for c in run.call_args_list if c.args[:2] == ('docker', 'run'))
        self.assertIn('./cmd/ioc-openshell-middleware', build)
        self.assertNotIn('./cmd/ioc-shadi-verifier', build)

    def test_pull_build_false_acquires_adapter_images_without_application_build(self):
        current = self.driver()
        with patch.object(current, 'ADAPTER', 'openshell'), patch.object(current, 'IMAGE_MODE', 'pull'), patch.object(current, 'ENV', {'DEMO_BUILD': 'false'}), patch.object(current, 'IMAGE_SOURCES', {'operator': 'reg/operator:v1', 'openshell-middleware': 'reg/middleware:v1'}), patch.object(current, 'command') as command, patch.object(current, 'build_apps') as apps, patch.object(current, 'build_openshell_app') as mas:
            current.prepare_images(Path('/unused'))
        self.assertEqual([c.args for c in command.call_args_list], [('docker', 'pull', 'reg/operator:v1'), ('docker', 'pull', 'reg/middleware:v1')])
        apps.assert_not_called(); mas.assert_not_called()

class OpenShellBuildPlatformTests(unittest.TestCase):
    def test_app_build_defaults_native_and_respects_explicit_platform(self):
        current = OpenShellLifecycleTests().driver()
        for env, expected in (({}, None), ({'DEMO_PLATFORM': 'linux/arm64'}, 'linux/arm64')):
            with patch.object(current, 'ENV', env), patch.object(current, 'IMAGE_SOURCES', {'noa': 'published:noa', 'openshell-mas': 'native:dev'}), patch.object(current, 'command') as command:
                current.build_openshell_app()
            args = command.call_args.args
            if expected is None: self.assertNotIn('--platform', args)
            else: self.assertEqual(args[args.index('--platform') + 1], expected)

class OpenShellTransitionTests(unittest.TestCase):
    def setUp(self):
        import adapter_transition
        def retire(cluster, *, source=None):
            value = json.loads(cluster.source['data']['identity.yaml'])
            value['workloads'] = []
            cluster.kubectl('-n', adapter_transition.OPERATOR_NAMESPACE, 'patch',
                'configmap/' + adapter_transition.SOURCE, '--type=json', '--patch',
                json.dumps([{'op': 'replace', 'path': '/data/identity.yaml', 'value': json.dumps(value)}]))
        cli = patch.object(adapter_transition.cli_runtime, 'retire', side_effect=retire)
        cli.start(); self.addCleanup(cli.stop)
    def test_transition_to_native_retires_previous_adapter_before_target_publication(self):
        from tests.demos.minikube.test_adapter_transition import Cluster
        import adapter_transition
        cluster = Cluster()
        with tempfile.TemporaryDirectory() as directory:
            self.assertTrue(adapter_transition.prepare(cluster, cluster.identity, 'openshell', Path(directory) / 'journal.json'))
        self.assertFalse(cluster.deployments)
        self.assertEqual(cluster.source['data']['adapter'], 'envoy')
        self.assertEqual(json.loads(cluster.source['data']['identity.yaml'])['workloads'], [])

    def test_native_transition_retains_retired_binding_and_gateway_state(self):
        from tests.demos.minikube.test_adapter_transition import Cluster
        import adapter_transition
        cluster = Cluster('openshell')
        binding = cluster.bindings['binding-noa-identities']
        binding['metadata']['annotations']['ioc.cisco.com/openshell-source'] = 'true'
        rename = {role: names.deployment(role) for role in ('noa', 'noa-moderator')}
        for member in cluster.identity['workloads']:
            old = member['workload_ref'].split('/Deployment:')[1]
            member['workload_ref'] = 'kubernetes:ioc-noa-demo/Deployment:' + rename[old]
        selected = identity.projection(cluster.identity, 'openshell')
        cluster.source['data']['identity.yaml'] = json.dumps(selected)
        cluster.deployments = {rename[name]: dict(value, metadata={**value['metadata'], 'name': rename[name], 'annotations': {**value['metadata']['annotations'], **({'ioc.cisco.com/openshell-binding': 'binding-noa-identities'} if name == 'noa-moderator' else {})}}) for name,value in cluster.deployments.items()}
        original = cluster.kubectl
        def kubectl(*args, **kwargs):
            if 'services' in args: return '{"items": []}'
            raw = original(*args, **kwargs)
            if 'mediationbindings' in args and cluster.empty_seen:
                for b in cluster.bindings.values(): b['status']['conditions'] = [{'type':'Qualified','status':'False','reason':'OpenShellNativeResourcesRetired'}]
                return json.dumps({'items': list(cluster.bindings.values())})
            return raw
        cluster.kubectl = kubectl
        with tempfile.TemporaryDirectory() as directory:
            self.assertTrue(adapter_transition.prepare(cluster, cluster.identity, 'envoy', Path(directory) / 'journal.json'))
        self.assertFalse(cluster.deployments)
        self.assertIn('binding-noa-identities', cluster.bindings)
        self.assertFalse(any('/mediationbindings/' in str(args) for args,_ in cluster.events if '--raw' in args))

class OpenShellGrantTests(unittest.TestCase):
    def fixture(self):
        from datetime import datetime, timedelta, timezone
        owner = OpenShellRuntimeTests().owner(); projected = identity.projection(owner,'openshell')
        now=datetime.now(timezone.utc)
        source={'metadata':{'uid':'source'},'data':{'namespace':'ioc-noa-demo','adapter':'openshell','identity.yaml':json.dumps(projected)}}
        gate={'epoch':'noa-minikube:uid','generation':'generation','revision':1,'revoked':False,'expires_at':(now+timedelta(seconds=30)).isoformat(),
              'pods':{'middleware-pod':[w['workload_ref'].split('/Deployment:')[1]+'-0' for w in projected['workloads']]}}
        binding={'kind':'MediationBinding','metadata':{'name':'binding','uid':'uid','generation':1,'annotations':{'ioc.cisco.com/openshell-source':'true'}},
                 'spec':{'masUID':'source','deploymentUID':'source','masID':'mas','configurationHash':'generation'},
                 'status':{'phase':'Active','observedGeneration':1,'runtimeGate':gate,'conditions':[{'type':kind,'status':'True','observedGeneration':1} for kind in ('DeploymentPatched','ProxyReady','Qualified')]}}
        pod={'kind':'Pod','metadata':{'uid':'middleware-pod','labels':{'ioc.cisco.com/binding':'binding','ioc.cisco.com/openshell-role':'middleware'},
             'annotations':{'ioc.cisco.com/configuration-hash':'generation'}},'status':{'conditions':[{'type':'Ready','status':'True'}]}}
        originals=[{'kind':'Deployment','metadata':{'name':w['workload_ref'].split('/Deployment:')[1], 'annotations':{'ioc.cisco.com/openshell-binding':'binding'}},'spec':{'replicas':0}} for w in projected['workloads']]
        registry={'gateway_id':'binding','sandboxes':[
            {'sandbox_id':'sandbox-'+str(i), 'workload_ref':w['workload_ref'], 'mas_id':'mas',
             'agent_id':w.get('agent_id') or w['mcp_server_id'], 'routes':[] if w['kind']=='mcp_server' else [
                 {'protocol':'llm','destination_agent_id':'provider'}, {'protocol':'mcp','destination_agent_id':'noa-mcp'},
                 {'protocol':'a2a','destination_agent_id':'noa-schedule-agent'}]}
            for i,w in enumerate(projected['workloads'])]}
        raw=json.dumps(registry)
        import hashlib
        pod['metadata']['annotations']['ioc.cisco.com/registry-sha256']=hashlib.sha256(raw.encode()).hexdigest()
        pod['spec']={'volumes':[{'name':'config','configMap':{'name':'registry'}}]}
        cm={'kind':'ConfigMap','immutable':True,'metadata':{'name':'registry','labels':{'ioc.cisco.com/binding':'binding'},
            'annotations':{'ioc.cisco.com/binding-uid':'uid'}},'data':{'middleware.json':raw}}
        return source,[binding,pod,*originals,cm],owner,now

    def test_grants_require_exact_native_keys_and_stopped_originals(self):
        import openshell_runtime as openshell
        source,objects,owner,now=self.fixture()
        self.assertTrue(openshell.grants_ready(source,objects,owner,now))
        bad=copy.deepcopy(objects);bad[0]['status']['runtimeGate']['pods']['middleware-pod'][0]='foreign-sandbox'
        self.assertFalse(openshell.grants_ready(source,bad,owner,now))
        bad=copy.deepcopy(objects);bad[2]['spec']['replicas']=1
        self.assertFalse(openshell.grants_ready(source,bad,owner,now))

class OpenShellRenderedTemplatesTests(unittest.TestCase):
    def test_helm_defaults_cannot_restore_unsupported_source_semantics(self):
        import helm_deploy
        import run
        _, objects = helm_deploy.render(run.command, resolved=chart_values.values(env={'DEMO_ADAPTER':'openshell'}))
        selected = {names.deployment(role) for role in ('noa','noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp')}
        for obj in objects:
            if obj['kind'] != 'Deployment' or obj['metadata']['name'] not in selected: continue
            pod=obj['spec']['template']['spec']; app=pod['containers'][0]
            self.assertEqual(obj['spec']['replicas'],0)
            if obj['metadata']['name']!=names.deployment('noa'):
                self.assertEqual(obj['metadata']['annotations']['ioc.cisco.com/openshell-replicas'],'1')
                self.assertNotIn('ioc.cisco.com/openshell-replicas',obj['spec']['template']['metadata']['annotations'])
            self.assertFalse(set(pod) & {'volumes','initContainers','securityContext','enableServiceLinks'})
            self.assertEqual(pod.get('serviceAccountName'),'default')
            self.assertEqual(pod.get('serviceAccount'),'default')
            self.assertIs(pod.get('automountServiceAccountToken'),False)
            self.assertFalse(set(app) & {'resources','securityContext','volumeMounts','livenessProbe','startupProbe'})
            self.assertEqual(set(app['readinessProbe']), {'exec'})

class OpenShellServiceAccountTests(unittest.TestCase):
    def test_all_sources_override_custom_and_legacy_service_accounts(self):
        import helm_deploy
        import run
        values=chart_values.values(env={'DEMO_ADAPTER':'openshell'})
        roles=('noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp')
        for role in roles:
            values['workloads'][role]['podSpec'].update(serviceAccountName=role,serviceAccount=role,automountServiceAccountToken=True)
        _,objects=helm_deploy.render(run.command,resolved=values)
        selected=[o for o in objects if o['kind']=='Deployment' and o['metadata']['name'] in {names.deployment(role) for role in roles}]
        self.assertEqual(len(selected),5)
        for deployment in selected:
            self.assertEqual(deployment['spec']['replicas'],0)
            pod=deployment['spec']['template']['spec']
            self.assertEqual(pod.get('serviceAccountName'),'default')
            self.assertEqual(pod.get('serviceAccount'),'default')
            self.assertIs(pod.get('automountServiceAccountToken'),False)


class OpenShellRegistryIdentityTests(unittest.TestCase):
    def test_same_mas_updates_cannot_reuse_prior_member_or_provider_registry(self):
        import openshell_runtime as openshell
        for target in ('member','provider'):
            source,objects,owner,now=OpenShellGrantTests().fixture()
            if target=='provider': owner['external_destinations'][0]['agent_id']='new-provider'
            else: owner['workloads'][1]['agent_id']='new-moderator'
            source['data']['identity.yaml']=json.dumps(identity.projection(owner,'openshell'))
            self.assertFalse(openshell.grants_ready(source,objects,owner,now))


class OpenShellApplicationProviderTests(unittest.TestCase):
    def test_application_provider_override_does_not_change_platform_settings(self):
        env={'DEMO_ADAPTER':'openshell','AI_GATEWAY_BASE_URL':'https://real.example/v1',
             'NOA_K8S_APPLICATION_LLM_BASE_URL':'http://receipt.ioc-noa-demo.svc.cluster.local:19444/v1'}
        values=chart_values.values(env=env)
        for name in ('noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent'):
            entries={e['name']:e for e in values['workloads'][name]['podSpec']['containers'][0]['env']}
            self.assertEqual(entries['AI_GATEWAY_BASE_URL']['value'],env['NOA_K8S_APPLICATION_LLM_BASE_URL'])
        self.assertNotIn('receipt.',json.dumps(values['platform']))
        self.assertNotIn('receipt.',json.dumps(values['environment']))
        del env['NOA_K8S_APPLICATION_LLM_BASE_URL']
        values=chart_values.values(env=env)
        entries={e['name']:e for e in values['workloads']['noa-moderator']['podSpec']['containers'][0]['env']}
        self.assertEqual(entries['AI_GATEWAY_BASE_URL']['value'],'https://real.example/v1')


    def test_worker_secret_keeps_primary_provider_during_native_up(self):
        import contextlib
        import openshell_runtime as openshell
        current=OpenShellLifecycleTests().driver();cluster=Mock(context='ioc-noa-provider-test')
        cluster.kubectl.return_value=''
        cluster.forward.return_value=contextlib.nullcontext('http://127.0.0.1:5000')
        env={'DEMO_ADAPTER':'openshell','AI_GATEWAY_BASE_URL':'https://real.example/v1',
             'NOA_K8S_APPLICATION_LLM_BASE_URL':'http://receipt.ioc-noa-demo.svc.cluster.local:19444/v1'}
        credentials={'llm-base':'https://real.example/v1','llm-key':'fixture','llm-model':'fixture-model'}
        with tempfile.TemporaryDirectory() as directory,patch.object(current,'ADAPTER','openshell'),patch.object(current,'ENV',env),patch.object(current,'LOCAL_IMAGES',()),patch.object(current,'IMAGE_SOURCES',{}),patch.object(current,'deployment_image_keys',return_value=set()),patch.object(current,'resolve_identity'),patch.object(current,'require_fresh_installation'),patch.object(current,'require_network_policy'),patch.object(current,'registry'),patch.object(current,'command',return_value=''),patch.object(current,'credentials',return_value=credentials),patch.object(current.helm_deploy,'install'),patch.object(current,'configure'),patch.object(openshell,'require_strict_runtime'),patch.object(openshell,'install_agent_sandbox'):
            current.up(cluster,Path(directory))
        worker=next(obj for call in cluster.apply.call_args_list for obj in call.args[0] if obj['metadata']['name']=='demo-worker-env')
        self.assertEqual(worker['stringData']['AI_GATEWAY_BASE_URL'],'https://real.example/v1')
        self.assertNotIn('receipt.',json.dumps(worker))


class OpenShellActivationOrderTests(unittest.TestCase):
    def test_failed_native_admission_never_starts_caller_or_ui(self):
        import openshell_runtime as openshell
        current=OpenShellLifecycleTests().driver();cluster=Mock(context='ioc-noa-activation-test');cluster.kubectl.return_value=''
        with tempfile.TemporaryDirectory() as directory:
            owner=Path(directory)/'owner.json';owner.write_text(json.dumps(OpenShellRuntimeTests().owner()))
            env={'DEMO_ADAPTER':'openshell','ADAPTER_IDENTITY_CONFIG':str(owner),'AI_GATEWAY_BASE_URL':'https://provider.example/v1'}
            images={key:'localhost:5000/'+key+'@sha256:'+'a'*64 for key in ('operator','openshell-middleware','openshell-mas')}
            with patch.object(current.cli_runtime,'DEMO',Path(directory)),patch.object(current.cli_runtime.demo_cli,'invoke',return_value={'phase':'Enrolled'}),patch.object(current,'ADAPTER','openshell'),patch.object(current,'ENV',env),patch.object(current,'command',side_effect=lambda *args,**kwargs:'v3.0.0' if args[:2]==('helm','version') else ''),patch.object(current,'require_network_policy'),patch.object(current,'prepare_adapter_transition',return_value=False),patch.object(current.helm_deploy,'operator_crd_create',return_value=True),patch.object(openshell,'require_strict_runtime'),patch.object(openshell,'install_agent_sandbox'),patch.object(current.node_guard_transition,'retire'),patch.object(openshell,'qualify_cni'),patch.object(current,'wait_runtime_grants',side_effect=RuntimeError('native admission pending')),patch.object(current.helm_deploy,'install') as install,patch.object(current,'remember_identity') as remember:
                with self.assertRaisesRegex(RuntimeError,'native admission pending'):current.activate(cluster,images,'mas')
            install.assert_not_called();remember.assert_not_called()
        self.assertEqual(len(cluster.wait.call_args_list),1)
        self.assertEqual(cluster.wait.call_args.args[-1],'ioc-noa-operator')


    def test_empty_owner_does_not_commit_before_native_retirement(self):
        import openshell_runtime as openshell
        current=OpenShellLifecycleTests().driver();cluster=Mock(context='ioc-noa-retire-test');cluster.kubectl.return_value=''
        with tempfile.TemporaryDirectory() as directory:
            supplied=OpenShellRuntimeTests().owner();supplied['workloads']=[]
            owner=Path(directory)/'owner.json';owner.write_text(json.dumps(supplied))
            env={'DEMO_ADAPTER':'openshell','ADAPTER_IDENTITY_CONFIG':str(owner),'AI_GATEWAY_BASE_URL':'https://provider.example/v1'}
            images={key:'localhost:5000/'+key+'@sha256:'+'a'*64 for key in ('operator','openshell-middleware','openshell-mas')}
            with patch.object(current.cli_runtime,'DEMO',Path(directory)),patch.object(current.cli_runtime.demo_cli,'invoke',return_value={'phase':'Enrolled'}),patch.object(current,'ADAPTER','openshell'),patch.object(current,'ENV',env),patch.object(current,'command',side_effect=lambda *args,**kwargs:'v3.0.0' if args[:2]==('helm','version') else ''),patch.object(current,'require_network_policy'),patch.object(current,'prepare_adapter_transition',return_value=False),patch.object(current.helm_deploy,'operator_crd_create',return_value=True),patch.object(openshell,'require_strict_runtime'),patch.object(openshell,'install_agent_sandbox'),patch.object(current.node_guard_transition,'retire'),patch.object(openshell,'qualify_cni'),patch.object(current.cli_runtime,'retire',side_effect=RuntimeError('native retirement pending')),patch.object(current.helm_deploy,'install') as install,patch.object(current,'remember_identity') as remember:
                with self.assertRaisesRegex(RuntimeError,'native retirement pending'):current.activate(cluster,images,'mas')
            install.assert_not_called();remember.assert_not_called()


class ContainerdQualificationTests(unittest.TestCase):
    def test_returning_to_envoy_checks_artifacts_without_docker_node_runtime(self):
        import native_images
        cluster=Mock(context='ioc-noa-containerd')
        cluster.kubectl.return_value=json.dumps({'items':[{'status':{'nodeInfo':{'containerRuntimeVersion':'containerd://2.2'}}}]})
        command=Mock(return_value='artifact-checksum')
        self.assertEqual(native_images.checksum(cluster,command,'local/plugin@sha256:'+'b'*64,'/ioc_sidecar_core.so'),'artifact-checksum')
        args=command.call_args.args
        self.assertIn('ctr',args);self.assertIn('run',args);self.assertIn('--rm',args)
        self.assertNotIn('docker',args);self.assertNotIn('--net-host',args);self.assertNotIn('--cni',args)
        self.assertEqual(args[-3:],('/bin/sh','-ec',"'sha256sum /ioc_sidecar_core.so'"))


class RetainedNativeBindingTests(unittest.TestCase):
    def test_retired_native_state_does_not_hide_current_envoy_readiness(self):
        current=OpenShellLifecycleTests().driver()
        active=[{'metadata':{'generation':1},'spec':{'workloadName':names.deployment(role)},
                 'status':{'conditions':[{'type':kind,'status':'True','observedGeneration':1} for kind in ('DeploymentPatched','ProxyReady')]}}
                for role in current.protected.WORKLOADS]
        retired={'metadata':{'annotations':{'ioc.cisco.com/openshell-source':'true'}},'spec':{'workloadName':'noa-identities'},
                 'status':{'phase':'Retired','runtimeGate':{'revoked':True}}}
        cluster=Mock();cluster.kubectl.return_value=json.dumps({'items':[retired,*active]})
        with patch.object(current.time,'sleep'):
            self.assertEqual(current.wait_proxies(cluster),active)


class ReturnedEnvoyVerificationTests(unittest.TestCase):
    def test_coverage_ignores_only_completed_native_retirement(self):
        import importlib.util
        spec=importlib.util.spec_from_file_location('returned_envoy_coverage',ROOT/'qualification/mini-kube/noa/verification/verify.py')
        verifier=importlib.util.module_from_spec(spec);spec.loader.exec_module(verifier)
        row={'metadata':{'annotations':{'ioc.cisco.com/openshell-source':'true'}},'spec':{'workloadName':'noa-identities'},
             'status':{'phase':'Retired','runtimeGate':{'revoked':True}}}
        cluster=Mock();cluster.kubectl.return_value=json.dumps({'items':[row]})
        self.assertEqual(verifier.current_bindings(cluster,'ioc-noa-demo',[],None,Mock(),Mock()),([],[]))
        mutations=[{'metadata':{'annotations':{}}}, {'status':{'phase':'Active','runtimeGate':{'revoked':True}}},
                   {'status':{'phase':'Retired','runtimeGate':{'revoked':False}}},
                   {'status':{'phase':'Retired','runtimeGate':{'revoked':'true'}}}]
        for patch_value in mutations:
            invalid=copy.deepcopy(row);invalid.update(patch_value)
            cluster.kubectl.return_value=json.dumps({'items':[invalid]})
            with self.assertRaisesRegex(AssertionError,'binding scope'):
                verifier.current_bindings(cluster,'ioc-noa-demo',[],None,Mock(),Mock())


class OpenShellInspectionTests(unittest.TestCase):
    def test_execution_inventory_requires_current_gateway_and_sandbox_owner_uid(self):
        import adapter_transition
        import openshell_runtime as openshell
        source={'metadata':{'uid':'source'}}
        bindings={'binding':{'metadata':{'name':'binding','annotations':{'ioc.cisco.com/openshell-source':'true'}}}}
        sandbox={'metadata':{'uid':'sandbox-cr','labels':{'openshell.ai/gateway-id':'binding','openshell.ai/sandbox-id':'native-id'}}}
        def pod(name, role='workload', owner='sandbox-cr'):
            return {'metadata':{'name':name,'labels':{'openshell.ai/boundary-pair':'native-id','openshell.ai/boundary-role':role},
                    'ownerReferences':[{'kind':'Sandbox','uid':owner,'controller':False}]}}
        cluster=Mock()
        cluster.kubectl.side_effect=lambda *args:json.dumps({'items':[sandbox] if 'sandboxes' in args else [pod('selected'),pod('supervisor','supervisor'),pod('foreign',owner='foreign')]})
        with patch.object(adapter_transition,'_source',return_value=source),patch.object(adapter_transition,'_bindings',return_value=bindings):
            name,pods=openshell.physical_pods(cluster)
        self.assertEqual(name,'binding')
        self.assertEqual([p['metadata']['name'] for p in pods],['selected'])


class RetiredSourceTransitionTests(unittest.TestCase):
    def cluster(self):
        from tests.demos.minikube.test_adapter_transition import Cluster
        import hashlib
        cluster=Cluster('openshell');cluster.retire=False
        binding=cluster.bindings['binding-noa-identities'];bm=binding['metadata']
        bm.update(generation=1,labels={'ioc.cisco.com/binding':bm['name']})
        bm['annotations']['ioc.cisco.com/openshell-source']='true'
        binding['spec'].update(masID='mas',deploymentUID='source-uid')
        binding['status']={'phase':'Retired','observedGeneration':1,'runtimeGate':{'revoked':True,'pods':{},'generation':'generation'},
            'conditions':[{'type':'Qualified','status':'False','reason':'OpenShellNativeResourcesRetired','observedGeneration':1}]}
        _,registry_objects,owner,_=OpenShellGrantTests().fixture()
        cluster.identity=owner
        retired=identity.projection(owner,'openshell');retired['workloads']=[]
        cluster.source['data']['identity.yaml']=json.dumps(retired)
        prototype=copy.deepcopy(cluster.deployments['noa-moderator']);cluster.deployments={}
        for member in owner['workloads']:
            name=member['workload_ref'].split('/Deployment:')[1];dep=copy.deepcopy(prototype)
            dep['metadata'].update(name=name,uid=name+'-uid');dep['spec']['replicas']=0
            if name!=names.deployment('noa'):dep['metadata']['annotations']['ioc.cisco.com/openshell-binding']=bm['name']
            cluster.deployments[name]=dep
        registry=registry_objects[-1]
        registry['metadata']['labels']['ioc.cisco.com/binding']=bm['name']
        registry['metadata']['annotations']['ioc.cisco.com/binding-uid']=bm['uid']
        config=json.loads(registry['data']['middleware.json']);config['gateway_id']=bm['name']
        raw=json.dumps(config);registry['data']['middleware.json']=raw
        middleware={'metadata':{'name':bm['name']+'-middleware','namespace':'ioc-noa-demo','uid':'middleware-deployment',
            'labels':{'ioc.cisco.com/binding':bm['name']},'annotations':{'ioc.cisco.com/binding-uid':bm['uid']}},
            'spec':{'template':{'metadata':{'annotations':{'ioc.cisco.com/configuration-hash':'generation','ioc.cisco.com/registry-sha256':hashlib.sha256(raw.encode()).hexdigest()}},
            'spec':{'volumes':[{'name':'config','configMap':{'name':'registry'}}]}}}}
        original=cluster.kubectl
        def kubectl(*args,**kwargs):
            if 'services' in args:return '{"items":[]}'
            if 'deployment/'+bm['name']+'-middleware' in args:return json.dumps(middleware)
            if 'configmap/registry' in args:return json.dumps(registry)
            return original(*args,**kwargs)
        cluster.kubectl=kubectl
        return cluster

    def test_completed_down_can_switch_to_envoy_without_republishing_source(self):
        import adapter_transition
        for target in ('envoy',):
            cluster=self.cluster()
            with tempfile.TemporaryDirectory() as directory:
                path=Path(directory)/'transition.json'
                self.assertTrue(adapter_transition.prepare(cluster,cluster.identity,target,path))
                self.assertEqual(json.loads(path.read_text())['phase'],'retired')
            self.assertFalse(cluster.deployments)
            self.assertIn('binding-noa-identities',cluster.bindings)
            self.assertFalse(any('patch' in args and 'configmap/noa-identities' in args for args,_ in cluster.events))

    def test_incomplete_retirement_or_changed_identity_stops_before_mutation(self):
        import adapter_transition
        for change in ('unrevoked','pods','phase','condition','stale_condition','foreign_member','foreign_provider'):
            cluster=self.cluster();binding=next(iter(cluster.bindings.values()))
            if change=='unrevoked':binding['status']['runtimeGate']['revoked']=False
            elif change=='pods':binding['status']['runtimeGate']['pods']={'old':['slot']}
            elif change=='phase':binding['status']['phase']='Active'
            elif change=='condition':binding['status']['conditions']=[]
            elif change=='stale_condition':binding['status']['conditions'][0]['observedGeneration']=0
            elif change=='foreign_member':cluster.identity['workloads'][1]['agent_id']='foreign-member'
            elif change=='foreign_provider':cluster.identity['external_destinations'][0]['agent_id']='foreign-provider'
            with tempfile.TemporaryDirectory() as directory:
                with self.subTest(change=change),self.assertRaises(ValueError):
                    adapter_transition.prepare(cluster,cluster.identity,'envoy',Path(directory)/'transition.json')
            self.assertFalse(any('patch' in args or '--raw' in args for args,_ in cluster.events))


class NativeDownDispatchTests(unittest.TestCase):
    def test_mismatched_requested_adapter_cannot_leave_native_workloads_running(self):
        import adapter_transition
        current=OpenShellLifecycleTests().driver();cluster=Mock()
        with patch.object(current,'ADAPTER','envoy'),patch.object(adapter_transition,'_source',return_value={'data':{'adapter':'openshell'}}),patch.object(current,'workload_names') as workloads:
            with self.assertRaisesRegex(ValueError,'adapter=openshell'):current.lifecycle(cluster,'down')
        workloads.assert_not_called();cluster.kubectl.assert_not_called()


class NativeNullRoutesTests(unittest.TestCase):
    def test_mcp_null_routes_are_empty_but_nonlist_values_are_rejected(self):
        import hashlib
        import openshell_runtime as openshell
        for routes,allowed in ((None,True),([],True),({},False),('',False),(0,False),(False,False),('malformed',False)):
            source,objects,owner,now=OpenShellGrantTests().fixture()
            registry=objects[-1]
            config=json.loads(registry['data']['middleware.json'])
            mcp=next(s for s in config['sandboxes'] if s['agent_id']=='noa-mcp')
            mcp['routes']=routes
            raw=json.dumps(config);registry['data']['middleware.json']=raw
            objects[1]['metadata']['annotations']['ioc.cisco.com/registry-sha256']=hashlib.sha256(raw.encode()).hexdigest()
            with self.subTest(routes=routes):self.assertEqual(openshell.grants_ready(source,objects,owner,now),allowed)


class NativeModuleNamespaceTests(unittest.TestCase):
    def test_native_runtime_and_integration_package_import_in_both_orders(self):
        import subprocess
        native="""
sys.path.insert(0, str(root/'qualification/mini-kube/noa/runtime'))
os.environ['DEMO_ADAPTER']='openshell'
import chart_values
chart_values.values(env={'DEMO_ADAPTER':'openshell'})
spec=importlib.util.spec_from_file_location('namespace_order_driver',root/'qualification/mini-kube/noa/runtime/run.py')
driver=importlib.util.module_from_spec(spec);spec.loader.exec_module(driver)
"""
        integration="""
sys.path.insert(0,str(root/'scripts/integration'))
from openshell.campaign import Campaign
import openshell
assert hasattr(openshell,'__path__')
"""
        for parts in ((native,integration),(integration,native)):
            code='import importlib.util,os,sys\nfrom pathlib import Path\nroot=Path('+repr(str(ROOT))+')\n'+''.join(parts)
            result=subprocess.run([sys.executable,'-c',code],text=True,capture_output=True)
            with self.subTest(native_first=parts[0]==native):self.assertEqual(result.returncode,0,result.stderr)


if __name__ == '__main__':
    unittest.main()
