# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native owner templates must satisfy the operator's physical qualification."""
import json
import importlib.util
from unittest.mock import Mock, patch
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'demos/mini-kube/noa/runtime'))
import chart_values


class NativeBoundaryTest(unittest.TestCase):
    def test_envoy_owner_templates_have_explicit_nonproxy_uid_and_primary_gid(self):
        values = chart_values.values(env={'DEMO_ADAPTER': 'envoy'})
        self.assertNotIn('envoy', values['workloads'])
        for name in ('noa','noa-moderator','noa-schedule-agent','noa-itinerary-agent','noa-concierge-agent','noa-mcp'):
            pod = values['workloads'][name]['podSpec']
            self.assertFalse(any(c['name']=='istio-proxy' for c in pod['containers']))
            app = pod['containers'][0]
            security = app.get('securityContext', {})
            self.assertEqual(security.get('runAsUser'), 10001, name)
            self.assertEqual(security.get('runAsGroup'), 10001, name)
            self.assertNotIn(1337, (security['runAsUser'],security['runAsGroup']))

    def test_native_admission_refuses_docker_runtime_before_cni_checks(self):
        spec = importlib.util.spec_from_file_location('native_noa_runtime_driver', ROOT / 'demos/mini-kube/noa/runtime/run.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        cluster = Mock(kubectl=Mock(return_value=json.dumps({'items': [
            {'status': {'nodeInfo': {'containerRuntimeVersion': 'docker://29.2.1'}}}]})))
        with self.assertRaisesRegex(ValueError, 'containerd.*separate.*NOA_K8S_PROFILE'):
            driver.require_network_policy(cluster)
        self.assertEqual(cluster.kubectl.call_count, 1)

    def test_native_admission_rejects_missing_or_unready_network_policy_substrate(self):
        spec=importlib.util.spec_from_file_location('native_noa_policy_driver',ROOT/'demos/mini-kube/noa/runtime/run.py')
        driver=importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        runtime_patch = patch.object(driver.native_images, 'node_runtime', return_value='containerd')
        runtime_patch.start()
        self.addCleanup(runtime_patch.stop)
        cluster=Mock()
        for live in ('', json.dumps({'metadata':{'generation':2},'status':{'desiredNumberScheduled':1,'numberReady':0,'observedGeneration':2}}),json.dumps({'metadata':{'generation':2},'status':{'desiredNumberScheduled':1,'numberReady':1,'observedGeneration':1}})):
            cluster.kubectl.return_value=live
            with self.assertRaisesRegex(ValueError,'NetworkPolicy'):
                driver.require_network_policy(cluster)
        cluster.kubectl.return_value=json.dumps({'metadata':{'generation':2},'status':{'desiredNumberScheduled':1,'numberReady':1,'observedGeneration':2}})
        driver.require_network_policy(cluster)
        self.assertTrue(all('get' in call.args for call in cluster.kubectl.call_args_list))

    def test_shadi_does_not_preinstall_native_transport_or_privileged_guard(self):
        values=chart_values.values(env={'DEMO_ADAPTER':'shadi'})
        for name, workload in values['workloads'].items():
            if name.startswith('noa') and name != 'noa-ui':
                pod=workload['podSpec']
                self.assertEqual([c['name'] for c in pod['containers']], ['app'])
                self.assertFalse(pod.get('initContainers'))
                self.assertEqual(pod['serviceAccountName'], name)
                self.assertFalse(pod['automountServiceAccountToken'])
        self.assertNotIn('enforcement-shadi-verifier',values['workloads'])
