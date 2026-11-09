# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native CNI policy follows the selected API Service's actual ready backends."""
import json
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import Mock, patch
import yaml

ROOT = Path(__file__).resolve().parents[3]
DEMO = ROOT / 'demos/mini-kube/noa'
sys.path.insert(0, str(DEMO / 'runtime'))
import chart_values
import helm_deploy


class APIServerEgressTest(unittest.TestCase):
    def service(self):
        return {'metadata': {'name': 'kubernetes', 'namespace': 'default'},
                'spec': {'clusterIP': '10.96.0.1', 'clusterIPs': ['10.96.0.1'],
                         'ports': [{'name': 'https', 'protocol': 'TCP', 'port': 443, 'targetPort': 8443}]}}

    def slices(self):
        return {'items': [{'metadata': {'namespace': 'default', 'labels': {'kubernetes.io/service-name': 'kubernetes'}},
                           'addressType': 'IPv4', 'ports': [{'name': 'https', 'protocol': 'TCP', 'port': 8443}],
                           'endpoints': [{'conditions': {'ready': True}, 'addresses': ['172.17.0.2']}]}]}

    def test_discovered_backend_is_bounded_in_existing_moderator_policy(self):
        values = chart_values.values(env={'DEMO_ADAPTER': 'envoy'})
        values['apiServerEgress'] = [{'cidr': '172.17.0.2/32', 'port': 8443}]
        rendered = subprocess.run(['helm', 'template', 'noa-demo', str(DEMO / 'helm'),
                                   '--namespace', 'ioc-noa-demo', '-f', '-'],
                                  input=json.dumps(values), capture_output=True, text=True, check=True)
        policy = next(o for o in yaml.safe_load_all(rendered.stdout)
                      if o and o['kind'] == 'NetworkPolicy' and o['metadata']['name'] == 'noa-moderator-egress')
        self.assertIn({'to': [{'ipBlock': {'cidr': '172.17.0.2/32'}}],
                       'ports': [{'protocol': 'TCP', 'port': 8443}]}, policy['spec']['egress'])
        self.assertIn({'ports': [{'protocol': 'TCP', 'port': 443}]}, policy['spec']['egress'])
        caller = next(o for o in yaml.safe_load_all(rendered.stdout)
                      if o and o['kind'] == 'NetworkPolicy' and o['metadata']['name'] == 'noa-egress')
        self.assertNotIn({'ports': [{'protocol': 'TCP', 'port': 443}]}, caller['spec']['egress'])
        self.assertIn({'to': [{'podSelector': {'matchLabels': {'app': 'noa-moderator'}}}],
                       'ports': [{'protocol': 'TCP', 'port': 8000}]}, caller['spec']['egress'])

    def test_discovery_uses_actual_service_target_and_ready_ipv4_or_ipv6_backends(self):
        expected = [{'cidr': '10.96.0.1/32', 'port': 443}, {'cidr': '172.17.0.2/32', 'port': 8443}]
        self.assertEqual(helm_deploy.api_server_egress(self.service(), self.slices()), expected)
        service, slices = self.service(), self.slices()
        service['spec'].update(clusterIP='fd00::1', clusterIPs=['fd00::1'])
        slices['items'][0].update(addressType='IPv6')
        slices['items'][0]['endpoints'][0]['addresses'] = ['fd00::2']
        self.assertEqual(helm_deploy.api_server_egress(service, slices),
                         [{'cidr': 'fd00::1/128', 'port': 443}, {'cidr': 'fd00::2/128', 'port': 8443}])

    def test_malformed_unready_or_unrelated_endpoint_cannot_allow_arbitrary_ports(self):
        variants = []
        for key, value in [('port', 9443), ('port', 0), ('protocol', 'UDP'), ('name', 'unrelated')]:
            item = self.slices(); item['items'][0]['ports'][0][key] = value; variants.append(item)
        for address in ('0.0.0.0/0', 'not-an-ip', '127.0.0.1', '0.0.0.0'):
            item = self.slices(); item['items'][0]['endpoints'][0]['addresses'] = [address]; variants.append(item)
        item = self.slices(); item['items'][0]['endpoints'][0]['conditions']['ready'] = False; variants.append(item)
        item = self.slices(); item['items'][0]['metadata']['labels']['kubernetes.io/service-name'] = 'foreign'; variants.append(item)
        variants.append({'items': []})
        for slices in variants:
            with self.subTest(slices=slices), self.assertRaisesRegex(ValueError, 'API server'):
                helm_deploy.api_server_egress(self.service(), slices)

    def test_invalid_discovery_stops_before_helm_or_resource_mutations(self):
        slices = self.slices(); slices['items'][0]['endpoints'][0]['conditions']['ready'] = False
        cluster = Mock(context='ioc-noa-selected')
        cluster.kubectl.side_effect = [json.dumps(self.service()), json.dumps(slices)]
        command = Mock()
        with patch.object(chart_values, 'values', return_value={
                'protectedLocal': True, 'stack': {'enabled': True}, 'workloads': {}}):
            with self.assertRaisesRegex(ValueError, 'API server'):
                helm_deploy.install(cluster, command)
        command.assert_not_called()
        self.assertTrue(all('get' in call.args for call in cluster.kubectl.call_args_list))

    def test_install_discovers_once_and_uses_same_rules_for_render_and_upgrade(self):
        cluster = Mock(context='ioc-noa-selected')
        cluster.kubectl.side_effect = [json.dumps(self.service()), json.dumps(self.slices())]
        captured = {}
        def command(*args, data=None):
            if args[:2] == ('helm', 'version'): return 'v3.0.0'
            if args[:2] == ('helm', 'template'): captured['render'] = json.loads(data)
            if args[:3] == ('helm', 'upgrade', '--install'):
                captured['upgrade'] = json.loads(Path(args[args.index('-f') + 1]).read_text())
            return ''
        values = {'protectedLocal': True, 'stack': {'enabled': True}, 'workloads': {}}
        with patch.object(chart_values, 'values', return_value=values):
            helm_deploy.install(cluster, command)
        self.assertEqual(captured['render'], captured['upgrade'])
        self.assertIn({'cidr': '172.17.0.2/32', 'port': 8443}, captured['upgrade']['apiServerEgress'])
        self.assertEqual(cluster.kubectl.call_count, 2)
        self.assertIn('default', cluster.kubectl.call_args_list[0].args)
        self.assertIn('kubernetes.io/service-name=kubernetes', cluster.kubectl.call_args_list[1].args)
