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

    def test_adapter_journals_explicitly_select_internal_storage(self):
        spec = importlib.util.spec_from_file_location('shadi_audit_boot', ROOT / 'scripts/integration/shadi_verifier_e2e.py')
        shadi = importlib.util.module_from_spec(spec)
        # Full discovery may already have loaded the Minikube activation module.
        with patch.dict(sys.modules, {'activation': composed._activation, 'composed_envoy_e2e': composed}):
            spec.loader.exec_module(shadi)

        class JournalConfigured(Exception):
            pass

        for driver in (composed, shadi):
            with self.subTest(driver=driver.__name__), tempfile.TemporaryDirectory() as temporary, ExitStack() as patches:
                emitted = []
                def docker(*args, **kwargs):
                    if args[0] == 'run' and '--network-alias' in args and args[args.index('--network-alias') + 1] == 'mediation-core':
                        emitted.extend(args)
                        raise JournalConfigured()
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
                with self.assertRaises(JournalConfigured):
                    driver.main()
                environment = dict(arg.split('=', 1) for index, arg in enumerate(emitted)
                                   if index and emitted[index - 1] == '-e')
                self.assertEqual(environment.get('AUDIT_PERSISTENCE_MODE'), 'AUDIT_PERSISTENCE_MODE_INTERNAL')
