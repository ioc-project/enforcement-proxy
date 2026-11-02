"""Required native adapter harnesses remain independent of demo deployments."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('composed_adapter', ROOT / 'scripts/integration/composed_envoy_e2e.py')
composed = importlib.util.module_from_spec(spec)
spec.loader.exec_module(composed)


class AdapterIntegrationConfigurationTests(unittest.TestCase):
    def test_fixture_bootstrap_uses_exact_spec_and_mandatory_gate_in_both_directions(self):
        from scripts.integration.activation import ActivationLease
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'spec.json').write_text('{"mediation":{}}')
            with ActivationLease(root) as lease:
                config = yaml.safe_load(composed.render_config(root, lease))
                references = []
                for listener in config['static_resources']['listeners']:
                    hcm = listener['filter_chains'][0]['filters'][0]['typed_config']
                    plugin = next(f['typed_config'] for f in hcm['http_filters'] if f['name'] == 'envoy.filters.http.golang')
                    reference = json.loads(plugin['plugin_config']['value'])
                    expected = lease.reference('/test/spec.json')
                    self.assertEqual({k: reference[k] for k in expected}, expected)
                    references.append(reference['direction'])
                self.assertEqual(references, ['inbound', 'outbound'])
                upstream = config['static_resources']['clusters'][0]['load_assignment']['endpoints'][0]['lb_endpoints'][0]['endpoint']['address']['socket_address']
                self.assertEqual(upstream['address'], 'fixture')
