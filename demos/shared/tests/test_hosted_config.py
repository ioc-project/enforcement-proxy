import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class HostedConfigurationTests(unittest.TestCase):
    def test_unknown_and_duplicate_routes_fail_without_writing_credentials(self):
        import hosted_config
        identities = [{"name": "source", "agent_id": "acme/prod/triage", "slim_name": "ioc/hooks/source"},
                      {"name": "destination", "agent_id": "remediation-agent", "slim_name": "ioc/hooks/destination"}]
        for routes in ([('source', 'unknown')], [('source', 'source')],
                       [('source', 'destination'), ('source', 'destination')]):
            with tempfile.TemporaryDirectory() as root, self.assertRaises(ValueError):
                hosted_config.configure_hosted(Path(root), "mas", identities, routes, "spiffe://sre-demo/")
            self.assertFalse(Path(root).exists())

    def test_mapping_preserves_cf_scope_and_transport_identity(self):
        import hosted_config
        identities = [{"name": "source", "agent_id": "acme/prod/triage", "slim_name": "ioc/hooks/source"},
                      {"name": "destination", "agent_id": "remediation-agent", "slim_name": "ioc/hooks/destination"}]
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)
            for item in identities:
                directory = path / item['name']
                directory.mkdir()
                (directory / 'seed').write_text('existing')
                (directory / 'did').write_text('did:key:' + item['name'])
            hosted_config.configure_hosted(path, "mas", identities, [('source', 'destination')], "spiffe://sre-demo/")
            config = json.loads((path / 'shadi-hooks/hooks.json').read_text())
            self.assertEqual(config['bridges'][0]['agent_id'], 'acme/prod/triage')
            self.assertEqual(config['bridges'][0]['local_agent'], 'source')
            self.assertEqual(config['routes'], [{'source': 'source', 'destination': 'destination'}])
            self.assertEqual(json.loads((path / 'source/scope.json').read_text()),
                             {'source': 'acme/prod/triage', 'destinations': {'destination': 'remediation-agent'}})
