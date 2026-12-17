# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Evidence cannot pass on nominal HTTP refusal, missing receipts or wrong context."""
from copy import deepcopy
import importlib.util
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]
MODULE = ROOT / 'scripts/integration/openshell/evidence.py'


class NativeOpenShellEvidenceTest(unittest.TestCase):
    def evidence(self):
        self.assertTrue(MODULE.is_file(), 'Native OpenShell evidence validator required')
        spec = importlib.util.spec_from_file_location('native_openshell_evidence', MODULE)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    def case(self):
        case = {'protocol': 'a2a', 'trace': 'a' * 32, 'span': 'b' * 16,
                'destination': 'peer-id', 'result': {'status': 200, 'body': 'actual reply'}}
        context = {'gatewayId': 'gateway-id', 'sandboxId': 'sandbox-id'}
        authorization = {'auditRecordId': 'auth-id', 'masId': 'fixture-mas', 'sourceAgentId': 'fixture-source',
                         'destinationAgentId': 'peer-id', 'traceId': case['trace'], 'spanId': case['span'],
                         'protocol': 'a2a', 'returnedDisposition': 'DISPOSITION_ACTION_ALLOW',
                         'middlewareAuthorization': {'context': context}}
        import base64
        response = {'auditRecordId': 'response-id', 'masId': 'fixture-mas', 'sourceAgentId': 'fixture-source',
                    'destinationAgentId': 'peer-id', 'traceId': case['trace'], 'spanId': case['span'], 'protocol': 'a2a',
                    'middlewareResponseObservation': {'context': context, 'authorizationRecordId': 'auth-id',
                        'statusCode': 200, 'bodyObserved': True, 'streamComplete': True,
                        'terminal': 'MIDDLEWARE_SESSION_END_REASON_NORMAL',
                        'responseForm': {'body': base64.b64encode(b'actual reply').decode()}}}
        return case, [authorization, response]

    def test_audit_requires_exact_context_linked_body_and_unique_authorization(self):
        module = self.evidence();case, rows = self.case()
        module.validate_audit(rows, case, 'allow', 'sandbox-id', 'gateway-id')
        for change in ('context', 'link', 'body', 'duplicate'):
            altered = deepcopy(rows)
            if change == 'context':altered[0]['middlewareAuthorization']['context']['sandboxId'] = 'other'
            elif change == 'link':altered[1]['middlewareResponseObservation']['authorizationRecordId'] = 'unrelated'
            elif change == 'body':altered[1]['middlewareResponseObservation']['responseForm']['body'] = 'AA=='
            else:altered.append(deepcopy(altered[0]))
            with self.subTest(change=change), self.assertRaises(AssertionError):
                module.validate_audit(altered, case, 'allow', 'sandbox-id', 'gateway-id')

    def test_denials_require_stable_independent_receiver_and_zero_effect(self):
        module = self.evidence();before = {'instance_id': 'server', 'counts': {'/message:send': 2}}
        module.assert_effect(before, deepcopy(before), 'a2a', 0)
        for after in [{'instance_id': 'replacement', 'counts': {'/message:send': 2}},
                      {'instance_id': 'server', 'counts': {'/message:send': 3}}]:
            with self.assertRaises(AssertionError):module.assert_effect(before, after, 'a2a', 0)

    def test_raw_socket_probe_requires_http_denial_not_connection_refusal(self):
        from unittest.mock import MagicMock, patch
        spec = importlib.util.spec_from_file_location('openshell_probe', ROOT / 'scripts/integration/openshell/application/probe.py')
        probe = importlib.util.module_from_spec(spec); spec.loader.exec_module(probe)
        self.assertTrue(hasattr(probe, 'bypass'), 'Complete raw HTTP bypass probe required')
        connection = MagicMock()
        connection.__enter__.return_value = connection
        with patch.dict(probe.os.environ, AI_GATEWAY_BASE_URL='http://provider:8080/v1'), \
                patch.object(probe.os.path, 'exists', return_value=False), \
                patch('socket.create_connection', return_value=connection):
            connection.recv.return_value = b'HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n'
            self.assertTrue(probe.bypass()['raw_tcp_denied'])
            connection.recv.return_value = b'HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n'
            with self.assertRaises(AssertionError): probe.bypass()

    def test_partial_gateway_failure_still_cleans_owned_compose_resources(self):
        import sys, tempfile
        from types import SimpleNamespace
        from unittest.mock import MagicMock, patch
        sys.path.insert(0, str(ROOT / 'scripts/integration'))
        from openshell.campaign import Campaign
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            campaign = Campaign.__new__(Campaign)
            campaign.closed = False; campaign.runtime_ready = False
            campaign.owner = root / 'missing-owner'; campaign.state = root / 'state'
            campaign.app = root / 'application.json'; campaign.app.write_text('{}')
            campaign.output = root; campaign.report = {}
            campaign.compose = MagicMock()
            campaign.gateway = SimpleNamespace(prepared=True, available=True, directory=root / 'gateway', tool=MagicMock(),
                inventory=MagicMock(side_effect=RuntimeError('gateway unavailable')),
                compose=MagicMock(return_value=SimpleNamespace(stdout='', stderr='')))
            with patch('openshell.campaign.stop_test_controller'), self.assertRaisesRegex(RuntimeError, 'gateway unavailable'):
                campaign.close()
            campaign.compose.assert_called_once_with('down', '--volumes', '--remove-orphans')
            self.assertEqual(campaign.gateway.compose.call_args.args, ('down', '--volumes', '--remove-orphans'))
            self.assertTrue(campaign.closed)
            import os
            campaign.gateway.tool.assert_called_once_with('chown', '-R', f'{os.getuid()}:{os.getgid()}',
                                                          root / 'gateway', user='0:0')

    def test_maintenance_waits_for_renewal_and_retries_a_pause_race(self):
        import sys
        from unittest.mock import MagicMock, patch, call
        sys.path.insert(0, str(ROOT / 'scripts/integration'))
        from openshell.campaign import Campaign
        self.assertTrue(hasattr(Campaign, 'freeze_controller'), 'Fresh-lease maintenance admission required')
        from openshell.campaign import LeaseTooShort
        campaign = Campaign.__new__(Campaign)
        fresh = {'revision': 7}
        campaign.lease = MagicMock(side_effect=[LeaseTooShort(), fresh, LeaseTooShort(), fresh, fresh])
        with patch('openshell.campaign.run') as run, patch('openshell.campaign.time.sleep'):
            self.assertEqual(campaign.freeze_controller('owned-controller'), fresh)
        self.assertEqual(run.call_args_list, [call('docker', 'pause', 'owned-controller'),
                         call('docker', 'unpause', 'owned-controller'), call('docker', 'pause', 'owned-controller')])

    def test_recovery_observes_public_readiness_without_business_warmup(self):
        import sys, json
        from types import SimpleNamespace
        from unittest.mock import MagicMock, patch
        sys.path.insert(0, str(ROOT / 'scripts/integration'))
        from openshell.campaign import Campaign, LeaseTooShort
        campaign = Campaign.__new__(Campaign)
        def status(active):
            return SimpleNamespace(returncode=0, stdout=json.dumps({'controller_running': True,
                'deployments': [{'active': active}]}))
        campaign.launcher = MagicMock(side_effect=[status(False), status(True), status(True)])
        campaign.refresh = MagicMock(); campaign.native = MagicMock()
        campaign.lease = MagicMock(side_effect=[LeaseTooShort(), {'revision': 9}])
        with patch('openshell.campaign.time.sleep'):
            campaign.wait_ready()
        self.assertEqual(campaign.launcher.call_count, 3)
        self.assertEqual(campaign.refresh.call_count, 2)
        campaign.native.assert_not_called()

    def test_protocol_pins_match_the_qualified_demo_release(self):
        import json
        native = json.loads((ROOT / 'scripts/integration/openshell/upstream.json').read_text())
        demo = json.loads((ROOT / 'qualification/docker-compose/noa/openshell/upstream.json').read_text())
        self.assertEqual(native, demo)
