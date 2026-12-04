# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Required native adapter harnesses remain independent of demo deployments."""
import importlib.util
import json
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from contextlib import ExitStack
import yaml

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('composed_adapter', ROOT / 'scripts/integration/composed_envoy_e2e.py')
composed = importlib.util.module_from_spec(spec)
spec.loader.exec_module(composed)


class AdapterIntegrationConfigurationTests(unittest.TestCase):
    def test_fixture_bootstrap_uses_exact_spec_and_mandatory_gate_in_both_directions(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'spec.json').write_text('{"mediation":{}}')
            with patch.object(composed, 'command'), composed.DockerActivationLease(root, 'fixture-control') as lease:
                config = yaml.safe_load(composed.render_config(root, lease))
                references = []
                for listener in config['static_resources']['listeners']:
                    hcm = listener['filter_chains'][0]['filters'][0]['typed_config']
                    plugin = next(f['typed_config'] for f in hcm['http_filters'] if f['name'] == 'envoy.filters.http.golang')
                    reference = json.loads(plugin['plugin_config']['value'])
                    expected = lease.reference('/test/spec.json')
                    self.assertEqual({k: reference[k] for k in expected}, expected)
                    self.assertEqual(reference['activation_file'], '/control/control.json')
                    references.append(reference['direction'])
                self.assertEqual(references, ['inbound', 'outbound'])
                upstream = config['static_resources']['clusters'][0]['load_assignment']['endpoints'][0]['lb_endpoints'][0]['endpoint']['address']['socket_address']
                self.assertEqual(upstream['address'], 'fixture')

    def test_native_lease_renews_and_revokes_without_publishing_to_host_share(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(composed, 'command') as command:
            root = Path(directory)
            lease = composed.DockerActivationLease(root, 'fixture-control')
            for revoked in (False, False, True):
                lease._write(revoked=revoked)
                args, kwargs = command.call_args
                self.assertEqual(args[:7], ('docker', 'exec', '-i', 'fixture-control', '/bin/sh', '-eu', '-c'))
                self.assertEqual(args[-1], '/control')
                self.assertEqual(kwargs['timeout'], 5)
                state = json.loads(kwargs['input'])
                self.assertEqual(state['revision'], command.call_count)
                self.assertEqual((state['epoch'], state['generation']), (lease.epoch, lease.generation))
                self.assertEqual(state['revoked'], revoked)
                remaining = (datetime.fromisoformat(state['expires_at']) - datetime.now(timezone.utc)).total_seconds()
                self.assertLessEqual(remaining, 10)
                if not revoked:
                    self.assertGreater(remaining, 9)
                else:
                    self.assertLessEqual(remaining, 0)
            self.assertFalse(lease.path.exists())
            self.assertFalse(list(root.iterdir()))

    def test_native_lease_publication_failures_stop_renewal(self):
        for error in (subprocess.CalledProcessError(1, 'docker'), subprocess.TimeoutExpired('docker', 5)):
            with self.subTest(error=type(error).__name__), tempfile.TemporaryDirectory() as directory:
                lease = composed.DockerActivationLease(Path(directory), 'fixture-control')
                with patch.object(composed, 'command', side_effect=error), patch.object(lease.stopped, 'wait', side_effect=[False, True]):
                    lease._renew()
                self.assertTrue(lease.stopped.is_set())
                self.assertIsInstance(lease.error, OSError)

    def test_initial_native_publication_failure_cleans_up_without_starting_envoy(self):
        with tempfile.TemporaryDirectory() as directory, ExitStack() as patches:
            docker = patches.enter_context(patch.object(composed, 'docker', return_value=''))
            patches.enter_context(patch.object(composed, 'command', side_effect=OSError('publication failed')))
            patches.enter_context(patch.object(composed.subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, stdout='')))
            patches.enter_context(patch.object(sys, 'argv', ['fixture', '--skip-build', '--output', directory]))
            with self.assertRaisesRegex(OSError, 'publication failed'):
                composed.main()
            calls = [call.args for call in docker.call_args_list]
            volume = next(call[2] for call in calls if call[:2] == ('volume', 'create'))
            started = [call[call.index('--name') + 1] for call in calls if call[0] == 'run']
            self.assertEqual(started, [volume])
            self.assertIn(('rm', '-f', volume), calls)
            self.assertIn(('volume', 'rm', volume), calls)

    def test_adapters_send_audit_to_shared_cf_without_local_storage(self):
        class AdapterConfigured(Exception):
            pass

        for driver in (composed,):
            with self.subTest(driver=driver.__name__), tempfile.TemporaryDirectory() as temporary, ExitStack() as patches:
                emitted = []
                calls = []
                def docker(*args, **kwargs):
                    calls.append(args)
                    if args[0] == 'run' and ('--name' in args and args[args.index('--name') + 1].endswith('-envoy')):
                        emitted.extend(args)
                        raise AdapterConfigured()
                    if '--entrypoint' in args:
                        return json.dumps({'directory': '/credentials', 'generation': 'test-generation'})
                    return 'amd64' if args[:2] == ('image', 'inspect') else ''

                patches.enter_context(patch.object(driver, 'docker', side_effect=docker))
                patches.enter_context(patch.object(driver, 'command', return_value=''))
                patches.enter_context(patch.object(driver, 'wait_until'))
                patches.enter_context(patch.object(driver, 'ROOT', Path(temporary)))
                patches.enter_context(patch.object(driver.subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, stdout='')))
                patches.enter_context(patch.object(sys, 'argv', ['fixture', '--skip-build']))
                if driver is composed:
                    patches.enter_context(patch.object(driver, 'render_config', return_value='fixture'))
                with self.assertRaises(AdapterConfigured):
                    driver.main()
                environment = dict(arg.split('=', 1) for index, arg in enumerate(emitted)
                                   if index and emitted[index - 1] == '-e')
                self.assertEqual(environment['CF_ENFORCEMENT_ADDRESS'], 'fixture:50051')
                self.assertEqual(environment['AUDIT_QUEUE_CAPACITY'], '256')
                self.assertFalse(any(key.startswith(('AUDIT_JOURNAL_', 'BFF_', 'DB_')) or key == 'AUDIT_PERSISTENCE_MODE' for key in environment))
                volume = next(call[2] for call in calls if call[:2] == ('volume', 'create'))
                writer = next(call for call in calls if call[0] == 'run' and call[call.index('--name') + 1].endswith('-control'))
                self.assertEqual(writer[writer.index('--network') + 1], 'none')
                self.assertIn(volume + ':/control', writer)
                self.assertIn(volume + ':/control:ro', emitted)
                self.assertEqual([call for call in calls if call[:2] == ('volume', 'rm')], [('volume', 'rm', volume)])
                writer_name = writer[writer.index('--name') + 1]
                self.assertLess(calls.index(('rm', '-f', writer_name)), calls.index(('volume', 'rm', volume)))


class CFNAuditReadbackTests(unittest.TestCase):
    def test_outcome_selection_filters_independent_cfn_records_by_trace(self):
        spec = importlib.util.spec_from_file_location('composition_evidence', ROOT / 'scripts/integration/envoy_composition_e2e.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        trace = '1' * 32
        expected = {'auditRecordId': 'committed-target', 'recordedAt': '2026-11-09T12:00:00Z',
                    'traceId': trace, 'appliedOutcome': 'APPLIED_OUTCOME_BLOCKED'}
        other = dict(expected, auditRecordId='unrelated', traceId='2' * 32)
        with patch.object(driver, 'read_json', return_value={'records': [other, expected]}) as read:
            actual = driver.wait_for_outcome('http://fixture/audit-records', '00-' + trace + '-' + '3' * 16 + '-01', 'APPLIED_OUTCOME_BLOCKED')
        self.assertEqual(actual, expected)
        read.assert_called_once_with('http://fixture/audit-records')

    def test_duplicate_final_cfn_records_fail_qualification(self):
        spec = importlib.util.spec_from_file_location('duplicate_cfn_evidence', ROOT / 'scripts/integration/envoy_composition_e2e.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        trace = '1' * 32
        with patch.object(driver, 'read_json', return_value={'records': [{'traceId': trace}, {'traceId': trace}]}):
            with self.assertRaisesRegex(AssertionError, 'duplicate final records'):
                driver.wait_for_outcome('http://fixture/audit-records', '00-' + trace + '-' + '3' * 16 + '-01', 'APPLIED_OUTCOME_BLOCKED')
