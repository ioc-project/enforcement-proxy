# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Required native adapter harnesses remain independent of demo deployments."""
import importlib.util
import json
import subprocess
import sys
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

    def test_adapters_send_audit_to_shared_cf_without_local_storage(self):
        spec = importlib.util.spec_from_file_location('shadi_audit_boot', ROOT / 'scripts/integration/shadi_verifier_e2e.py')
        shadi = importlib.util.module_from_spec(spec)
        # Full discovery may already have loaded the Minikube activation module.
        with patch.dict(sys.modules, {'activation': composed._activation, 'composed_envoy_e2e': composed}):
            spec.loader.exec_module(shadi)

        class AdapterConfigured(Exception):
            pass

        for driver in (composed, shadi):
            with self.subTest(driver=driver.__name__), tempfile.TemporaryDirectory() as temporary, ExitStack() as patches:
                emitted = []
                def docker(*args, **kwargs):
                    if args[0] == 'run' and (driver is composed and '--name' in args and args[args.index('--name') + 1].endswith('-envoy') or driver is shadi and '--network-alias' in args and args[args.index('--network-alias') + 1] == 'enforcement-shadi-verifier'):
                        emitted.extend(args)
                        raise AdapterConfigured()
                    if '--entrypoint' in args:
                        return json.dumps({'directory': '/credentials', 'generation': 'test-generation'})
                    return 'amd64' if args[:2] == ('image', 'inspect') else ''

                patches.enter_context(patch.object(driver, 'docker', side_effect=docker))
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
