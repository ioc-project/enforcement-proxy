# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Selection commits require fresh grants for current physical participants."""
import copy
from datetime import datetime, timedelta, timezone
import json
import hashlib
import importlib.util
from unittest.mock import Mock, patch
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / 'demos/mini-kube/noa/runtime'))
import activation


class RuntimeGrantTest(unittest.TestCase):
    def snapshot(self, adapter='envoy'):
        now = datetime.now(timezone.utc)
        supplied = {'mas_id': 'canonical-mas', 'workspace': 'default', 'workloads': [
            {'workload_ref': 'kubernetes:ioc-noa-demo/Deployment:' + name,
             'kind': 'agent', 'agent_id': name + '-id'} for name in ('noa', 'noa-specialist')]}
        source = {'metadata': {'name': 'noa-identities', 'namespace': 'ioc-noa-operator', 'uid': 'source-uid'},
                  'data': {'namespace': 'ioc-noa-demo', 'adapter': adapter, 'identity.yaml': json.dumps(supplied)}}
        objects = []
        for name in (('noa', 'noa-specialist') if adapter == 'envoy' else ('noa-identities',)):
            binding = 'binding-' + name
            generation = 'generation-' + name
            names = [name] if adapter == 'envoy' else ['noa', 'noa-specialist', binding + '-verifier']
            grant = {'epoch': 'noa-minikube:' + binding, 'generation': generation,
                     'revision': 1, 'revoked': False, 'expires_at': (now + timedelta(seconds=30)).isoformat(), 'pods': {}}
            objects.append({'kind': 'MediationBinding', 'metadata': {'name': binding, 'uid': binding, 'generation': 3},
                            'spec': {'masUID': 'source-uid', 'workloadName': name, 'configurationHash': generation,
                                     'masID': supplied['mas_id'],
                                     'identityRevision': hashlib.sha256(json.dumps({
                                         'workspace': 'default', 'mas_id': supplied['mas_id'],
                                         'workloads': supplied['workloads']}, separators=(',', ':')).encode()).hexdigest(),
                                     'deploymentUID': name + '-uid' if adapter == 'envoy' else 'source-uid'},
                            'status': {'observedGeneration': 3, 'desiredGeneration': generation,
                                       'phase': 'Prepared', 'coverage': {'unsupported': ['OpaqueHTTPSProvider']},
                                       'conditions': [{'type': 'Qualified', 'status': 'False', 'reason': 'PartialUnsupportedCoverage'}],
                                       'runtimeGate': grant}})
            for index, workload in enumerate(names):
                labels = {activation.OWNER: binding}
                annotations = {activation.GENERATION: generation}
                objects.append({'kind': 'Deployment', 'metadata': {'name': workload, 'uid': workload + '-uid'},
                                'spec': {'replicas': 1, 'template': {'metadata': {'labels': labels, 'annotations': annotations}, 'spec': {'serviceAccountName': workload}}}})
                objects.append({'kind': 'ReplicaSet', 'metadata': {'uid': workload + '-rs', 'ownerReferences': [
                    {'kind': 'Deployment', 'uid': workload + '-uid', 'controller': True}]}})
                ip = '10.0.0.' + str(index + 1)
                objects.append({'kind': 'Pod', 'metadata': {'name': workload + '-pod', 'uid': workload + '-pod-uid',
                                'labels': labels, 'annotations': annotations,
                                'ownerReferences': [{'kind': 'ReplicaSet', 'uid': workload + '-rs', 'controller': True}]},
                                'spec': {'containers': [{'name': 'app'}, {'name': 'trusted-adapter'}]},
                                'status': {'phase': 'Running', 'podIPs': [{'ip': ip}],
                                           'conditions': [{'type': 'Ready', 'status': 'True'}],
                                           'containerStatuses': [{'name': 'app', 'ready': True}, {'name': 'trusted-adapter', 'ready': True}]}})
                grant['pods'][workload + '-pod-uid'] = [ip]
        return source, objects, supplied, now

    def projections(self, objects, supplied):
        delivered = {}
        for binding in [o for o in objects if o['kind'] == 'MediationBinding']:
            spec, meta = binding['spec'], binding['metadata']
            member = next(item for item in supplied['workloads']
                          if item['workload_ref'].endswith('/Deployment:' + spec['workloadName']))
            proof = {'binding_uid': meta['uid'], 'configuration_hash': spec['configurationHash'],
                     'identity': {'mas_id': supplied['mas_id'], 'source_agent_id': member['agent_id'],
                                  'namespace': 'ioc-noa-demo', 'service_account': spec['workloadName'],
                                  'deployment_uid': spec['deploymentUID']},
                     'pods': binding['status']['runtimeGate']['pods']}
            objects.append({'kind': 'ConfigMap', 'metadata': {'name': meta['name'] + '-profile',
                            'labels': {activation.OWNER: meta['name']}},
                            'data': {'local-workload.json': json.dumps(proof)}})
            for pod in objects:
                if pod['kind'] == 'Pod' and pod['metadata']['uid'] in proof['pods']:
                    delivered[pod['metadata']['name']] = json.dumps(proof)
        return delivered

    def test_status_grants_cannot_declare_ready_before_actual_projection_delivery(self):
        source, objects, supplied, now = self.snapshot()
        delivered = self.projections(objects, supplied)
        self.assertTrue(activation.grants_ready(source, objects, supplied, 'envoy', now))
        runtime = Path(__file__).resolve().parents[3] / 'demos/mini-kube/noa/runtime/run.py'
        spec = importlib.util.spec_from_file_location('projection_wait_driver', runtime)
        driver = importlib.util.module_from_spec(spec); spec.loader.exec_module(driver)
        def kubectl(*args):
            if 'exec' in args:
                stale = json.loads(next(iter(delivered.values())))
                stale['pods'] = {}
                return json.dumps(stale)
            return json.dumps(source if 'configmap/noa-identities' in args else {'items': objects})
        cluster = Mock(kubectl=Mock(side_effect=kubectl))
        with patch.object(driver, 'ADAPTER', 'envoy'), \
             patch.object(driver.time, 'monotonic', side_effect=[0, 0, 241]), \
             patch.object(driver.time, 'sleep'):
            with self.assertRaisesRegex(RuntimeError, 'runtime grants|projection'):
                driver.wait_runtime_grants(cluster, supplied)

    def test_delivered_projection_matches_current_binding_identity_and_physical_members(self):
        source, objects, supplied, now = self.snapshot()
        delivered = self.projections(objects, supplied)
        self.assertTrue(activation.local_projections_ready(objects, supplied, delivered.__getitem__))
        for field in ('binding_uid', 'configuration_hash', 'identity', 'pods'):
            changed = dict(delivered)
            key = next(iter(changed)); proof = json.loads(changed[key])
            proof[field] = {} if field in ('identity', 'pods') else 'stale'
            changed[key] = json.dumps(proof)
            with self.subTest(field=field):
                self.assertFalse(activation.local_projections_ready(objects, supplied, changed.__getitem__))
        self.assertTrue(activation.local_projections_ready(objects, supplied, delivered.__getitem__))

    def test_inbound_only_profile_does_not_require_a_nonexistent_projection(self):
        source, objects, supplied, now = self.snapshot()
        delivered = self.projections(objects, supplied)
        profile = next(o for o in objects if o['kind'] == 'ConfigMap')
        profile['data'].pop('local-workload.json')
        reader = Mock(side_effect=delivered.__getitem__)
        self.assertTrue(activation.local_projections_ready(objects, supplied, reader))
        self.assertEqual(reader.call_count, 1)
        reader = Mock(return_value='{invalid')
        self.assertFalse(activation.local_projections_ready(objects, supplied, reader))

    def test_valid_partial_coverage_grants_allow_selection_for_both_adapters(self):
        for adapter in ('envoy', 'shadi'):
            source, objects, supplied, now = self.snapshot(adapter)
            self.assertTrue(activation.grants_ready(source, objects, supplied, adapter, now))

    def test_identity_revision_matches_go_declaration_contract(self):
        # Measured with declaration.DecodeIdentity(...).Revision(), including
        # omitted workspace, MCP identity, entry ordering and Go JSON escaping.
        supplied = {'mas_id': 'mas<&>\u2028\u2029é', 'workloads': [
            {'mcp_server_id': 'mcp-1', 'kind': 'mcp_server',
             'workload_ref': 'kubernetes:ioc-noa-demo/Deployment:z'},
            {'agent_id': 'agent-1', 'workload_ref': 'kubernetes:ioc-noa-demo/Deployment:a', 'kind': 'agent'}],
            'external_destinations': [{'agent_id': 'provider', 'setting': 'AI_GATEWAY_BASE_URL'}]}
        expected = '16516d6553d0209d1b9008642866dbfa9c7acc11d01a20921733280f7ccdd5cf'
        self.assertEqual(activation.identity_revision(supplied), expected)
        supplied['workloads'].reverse()
        supplied['workspace'] = 'default'
        self.assertEqual(activation.identity_revision(supplied), expected)

    def test_owner_identity_change_rejects_previous_physical_grants(self):
        for adapter in ('envoy', 'shadi'):
            for change in ('mas', 'member', 'provider', 'missing-revision', 'wrong-binding-mas'):
                with self.subTest(adapter=adapter, change=change):
                    source, objects, supplied, now = self.snapshot(adapter)
                    if change == 'mas': supplied['mas_id'] = 'replacement-mas'
                    elif change == 'member': supplied['workloads'][0]['agent_id'] = 'replacement-agent'
                    elif change == 'provider':
                        supplied['external_destinations'] = [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': 'replacement-provider'}]
                    elif change == 'missing-revision': objects[0]['spec'].pop('identityRevision')
                    else: objects[0]['spec']['masID'] = 'foreign-mas'
                    source['data']['identity.yaml'] = json.dumps(supplied)
                    self.assertFalse(activation.grants_ready(source, objects, supplied, adapter, now))

    def test_expired_revoked_stale_or_wrong_binding_grants_do_not_commit(self):
        source, objects, supplied, now = self.snapshot()
        for key, value in [('expires_at', (now - timedelta(seconds=1)).isoformat()),
                           ('revoked', True), ('generation', 'old-generation'),
                           ('epoch', 'noa-minikube:replaced-binding'), ('revision', 0)]:
            changed = copy.deepcopy(objects)
            changed[0]['status']['runtimeGate'][key] = value
            with self.subTest(key=key):
                self.assertFalse(activation.grants_ready(source, changed, supplied, 'envoy', now))
        changed = copy.deepcopy(objects); changed[0]['status']['observedGeneration'] = 2
        self.assertFalse(activation.grants_ready(source, changed, supplied, 'envoy', now))

    def test_missing_unready_or_replaced_physical_participants_do_not_commit(self):
        for adapter in ('envoy', 'shadi'):
            source, objects, supplied, now = self.snapshot(adapter)
            for mutation in ('missing', 'unready', 'replaced-owner', 'wrong-ip', 'stale-generation'):
                changed = copy.deepcopy(objects)
                pod = next(o for o in changed if o['kind'] == 'Pod')
                if mutation == 'missing': changed.remove(pod)
                elif mutation == 'unready': pod['status']['containerStatuses'][0]['ready'] = False
                elif mutation == 'replaced-owner': pod['metadata']['ownerReferences'][0]['uid'] = 'foreign-rs'
                elif mutation == 'wrong-ip': pod['status']['podIPs'] = [{'ip': '10.9.9.9'}]
                else: pod['metadata']['annotations'][activation.GENERATION] = 'old-generation'
                with self.subTest(adapter=adapter, mutation=mutation):
                    self.assertFalse(activation.grants_ready(source, changed, supplied, adapter, now))

    def test_shadi_verifier_and_exact_live_identity_are_required(self):
        source, objects, supplied, now = self.snapshot('shadi')
        changed = [o for o in objects if not (o['kind'] == 'Deployment' and o['metadata']['name'].endswith('-verifier'))]
        self.assertFalse(activation.grants_ready(source, changed, supplied, 'shadi', now))
        source['data']['identity.yaml'] = json.dumps(dict(supplied, mas_id='foreign'))
        self.assertFalse(activation.grants_ready(source, objects, supplied, 'shadi', now))
        self.assertFalse(activation.grants_ready(source, objects, {'workloads': []}, 'shadi', now))
