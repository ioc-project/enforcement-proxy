"""Manual onboarding never invents a MAS and keeps workload execution gated."""
import importlib.util
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import Mock

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'demos/mini-kube/noa/runtime'))
import chart_values
import onboarding


class OnboardingTest(unittest.TestCase):
    def test_manual_platform_has_no_mas_and_no_running_ce_or_app(self):
        for adapter in ('envoy', 'shadi'):
            values = chart_values.values(env={'DEMO_ADAPTER': adapter, 'DEMO_BOOTSTRAP': 'no'})
            self.assertEqual(values['mas']['id'], '')
            for name, workload in values['workloads'].items():
                if name.startswith('noa') or name in ('envoy', 'enforcement-shadi-verifier', 'ioc-scale-cf-demo-ce'):
                    self.assertEqual(workload['replicas'], 0, name)
            self.assertNotEqual(values['workloads']['ioc-scale-cfn-svc'].get('replicas'), 0)

    def test_manual_attach_activates_apps_and_matches_timeout(self):
        values = chart_values.values(mas_id='d46ca93a-7f46-4264-92bb-f97eb3c22e8f', env={'DEMO_ADAPTER': 'shadi', 'DEMO_BOOTSTRAP': 'no', 'CF_ENFORCEMENT_TIMEOUT': '3s'})
        self.assertNotEqual(values['workloads']['ioc-scale-cf-demo-ce'].get('replicas'), 0)
        env = {e['name']: e for e in values['workloads']['noa-moderator']['podSpec']['containers'][0]['env']}
        self.assertEqual(env['NOA_DECISION_TIMEOUT']['value'], '3s')

    def test_resolve_requires_explicit_selection_and_known_uuid(self):
        one = {'id': 'd46ca93a-7f46-4264-92bb-f97eb3c22e8f', 'cognition_engines': ['ce']}
        two = {'id': 'e46ca93a-7f46-4264-92bb-f97eb3c22e8f'}
        api = Mock()
        api.call.side_effect = lambda path: {'workspaces': [{'id': 'w'}]} if path == '/api/workspaces' else {'systems': [one, two]}
        with self.assertRaisesRegex(ValueError, 'lists 2 MAS'):
            onboarding.resolve(api)
        with self.assertRaisesRegex(ValueError, 'not in the management'):
            onboarding.resolve(api, 'f46ca93a-7f46-4264-92bb-f97eb3c22e8f')
        self.assertEqual(onboarding.resolve(api, one['id']), one['id'])

    def test_changed_mas_restarts_gateway_and_ce_subpath_configuration(self):
        first = chart_values.values(mas_id='first', env={'DEMO_ADAPTER': 'envoy'})
        second = chart_values.values(mas_id='second', env={'DEMO_ADAPTER': 'envoy'})
        for name in ('envoy', 'ioc-scale-cf-demo-ce'):
            self.assertNotEqual(first['workloads'][name]['podAnnotations'], second['workloads'][name]['podAnnotations'])

    def test_manual_forward_skips_stopped_ui_and_keeps_platform_forward(self):
        from unittest.mock import patch
        spec = importlib.util.spec_from_file_location('noa_minikube_serve_test', ROOT / 'demos/mini-kube/noa/runtime/run.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        cluster = Mock(context='ioc-istio-qualification')
        cluster.kubectl.side_effect = lambda *args: json.dumps({'subsets': [] if 'noa-ui' in args else [{'addresses': [{'ip': '127.0.0.1'}]}]})
        process = Mock()
        process.poll.return_value = None
        with patch.object(driver.subprocess, 'Popen', return_value=process) as popen, patch.object(driver.time, 'sleep', side_effect=KeyboardInterrupt):
            with self.assertRaises(KeyboardInterrupt):
                driver.serve(cluster)
        services = [call.args[0] for call in popen.call_args_list]
        self.assertEqual(len(services), 4)
        self.assertFalse(any('service/noa-ui' in command for command in services))
        self.assertTrue(any('service/ioc-scale-cf-mgmt-plane-ui' in command for command in services))

    def test_legacy_demo_name_migration_preserves_uuid_and_agent_ownership(self):
        api = Mock()
        wanted = onboarding.config()
        legacy = {'id': 'retained-id', 'name': 'ioc-noa-kubernetes-demo', 'agents': wanted['agents']}
        api.call.return_value = {'systems': [legacy]}
        onboarding.migrate_legacy_mas(api, 'workspace', wanted)
        api.call.assert_called_with('/api/workspaces/workspace/multi-agentic-systems/retained-id', 'PUT', {'name': wanted['mas_name'], 'description': wanted['mas_description']})

    def test_ce_association_uses_workspace_cfn_after_node_name_migration(self):
        api = Mock()
        wanted = onboarding.config()
        engines = [{'id': 'old', 'ce_type': wanted['ce_type'], 'enforcing_url': wanted['ce_address'], 'cfn_id': 'old-node', 'status': 'online'},
                   {'id': 'current', 'ce_type': wanted['ce_type'], 'enforcing_url': wanted['ce_address'], 'cfn_id': 'new-node', 'status': 'online'}]
        def call(path, *args, **kwargs):
            if path == '/api/workspaces': return {'workspaces': [{'id': 'w', 'cfn_id': 'new-node'}]}
            if path == '/api/cognition-engines': return {'cognition_engines': engines}
        api.call.side_effect = call
        onboarding.bootstrap.associate_ce(api, 'w', 'mas', wanted)
        api.call.assert_called_with('/api/workspaces/w/multi-agentic-systems/mas/cognition-engines', 'POST', {'ce_id': 'current'}, accept=(409,))

    def test_platform_restart_retains_mas_uid_input_but_stops_ce_for_manual_mode(self):
        values = chart_values.values(mas_id='retained', activate=False, env={'DEMO_ADAPTER': 'envoy', 'DEMO_BOOTSTRAP': 'no'})
        self.assertEqual(values['mas']['id'], 'retained')
        self.assertEqual(values['workloads']['noa']['replicas'], 0)
        self.assertEqual(values['workloads']['ioc-scale-cf-demo-ce']['replicas'], 0)
