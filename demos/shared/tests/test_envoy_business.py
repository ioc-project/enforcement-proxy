import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


class EnvoyBusinessTests(unittest.TestCase):
    def test_fail_closed_403_is_not_presented_as_a_policy_block(self):
        import envoy_transport
        import httpx
        carrier = '00-' + '1' * 32 + '-' + '2' * 16 + '-01'
        scope = '{"source":"acme/prod/triage","destinations":{"remediation":"remediation-agent"}}'
        def publish(source, destination, text, parent, bind):
            return carrier, bind(carrier)
        for raw, outcome, status in [(b'blocked by enforcement\n', 'BLOCKED', 403),
                                      (b'blocked: enforcement unavailable\n', 'DEGRADED', 503),
                                      (b'blocked: invalid enforcement input or peer binding\n', 'DEGRADED', 503)]:
            with self.subTest(raw=raw):
                received = []
                def response(request):
                    received.append(request)
                    return httpx.Response(403, content=raw)
                client = httpx.Client(transport=httpx.MockTransport(response))
                with patch.object(envoy_transport.Path, 'read_text', return_value=scope), \
                     patch.object(envoy_transport, 'publish', side_effect=publish), \
                     patch.object(envoy_transport.ssl, 'create_default_context'), \
                     patch.object(envoy_transport.httpx, 'Client', return_value=client):
                    code, result = envoy_transport.send('triage', 'remediation', 'safe', carrier)
                self.assertEqual((code, result['outcome']), (status, outcome))
                self.assertEqual(len(received), 1)
                self.assertEqual(received[0].headers['traceparent'], carrier)
                self.assertEqual(json.loads(received[0].content), {'message': 'safe',
                    'trace_id': '1' * 32, 'activity_traceparent': carrier})

    def test_receiver_rejects_a_different_activity_before_execution(self):
        import hosted_api
        validate = getattr(hosted_api, 'validate_envelope', None)
        self.assertTrue(callable(validate), 'HTTP destination must validate its held activity')
        carrier = '00-' + '1' * 32 + '-' + '2' * 16 + '-01'
        envelope = {'message': 'safe', 'trace_id': '1' * 32, 'activity_traceparent': carrier}
        self.assertEqual(validate(envelope, carrier), envelope)
        with self.assertRaises(ValueError):
            validate(envelope, carrier.replace('2' * 16, '3' * 16))
        with self.assertRaises(ValueError):
            validate(dict(envelope, trace_id='4' * 32), carrier)

    def test_envoy_configuration_binds_certificate_and_cluster_to_cf_scope(self):
        import hosted_setup
        configure = getattr(hosted_setup, 'configure_envoy', None)
        self.assertTrue(callable(configure), 'Envoy setup must not require a SHADi binary')
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            configure(root, 'sre', 'mas-fixture')
            spec = json.loads((root / 'envoy/sidecar-spec.json').read_text())
            route = spec['mediation']['inbound']['routes'][0]
            self.assertEqual(route['source_agent_id'], 'acme/prod/triage')
            self.assertEqual(route['destination_agent_id'], 'remediation-agent')
            self.assertEqual(route['source_uri_san'], 'spiffe://sre-demo/triage')
            self.assertEqual(route['upstream_cluster'], 'remediation')
            self.assertEqual(route['path'], '/remediation')
            scope = json.loads((root / 'triage/scope.json').read_text())
            self.assertEqual(scope, {'source': 'acme/prod/triage', 'destinations': {'remediation': 'remediation-agent'}})
            self.assertFalse((root / 'triage/seed').exists())
            config = json.loads((root / 'envoy/envoy.json').read_text())
            listener = config['static_resources']['listeners'][0]
            tls = listener['filter_chains'][0]['transport_socket']['typed_config']
            self.assertTrue(tls['require_client_certificate'])
