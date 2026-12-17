# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Shared NOA CF/OXP startup with a recorded Compose command, no live services."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'qualification/docker-compose/noa'
SCRIPT = DEMO / 'bootstrap/platform.sh'


class PlatformBootstrapTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.log = self.root / 'calls.jsonl'
        self.recorder = self.root / 'command.py'
        self.recorder.write_text('#!' + sys.executable + '''
import json, os, sys
args = sys.argv[1:]
with open(os.environ['CALL_LOG'], 'a') as output:
    output.write(json.dumps(args) + '\\n')
if args[0].endswith('/bootstrap/bootstrap.py'):
    print(os.environ.get('BIND_RESULT', 'unchanged'))
elif os.environ.get('FAIL_SERVICE') in args:
    sys.exit(42)
''')
        self.recorder.chmod(0o755)
        self.env = dict(os.environ, PYTHON=str(self.recorder), DEMO_ROOT=str(DEMO),
                        DEMO_MGMT_URL='http://owned.test:19000', CFN_NAME="owned 'workspace'",
                        DEMO_WAIT_TIMEOUT='60', CALL_LOG=str(self.log))

    def start(self, **settings):
        result = subprocess.run(['bash', str(SCRIPT), sys.executable, str(self.recorder),
                                 'compose', '-p', 'owned-cf', '-f', 'config with spaces.json'],
                                env=self.env | settings, capture_output=True, text=True, timeout=15)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()]
        return result, calls

    def test_shared_startup_keeps_scope_order_and_bounded_health_waits(self):
        result, calls = self.start()
        self.assertEqual(result.returncode, 0, result.stderr)
        compose = [call for call in calls if call[0] == 'compose']
        prefix = ['compose', '-p', 'owned-cf', '-f', 'config with spaces.json']
        self.assertTrue(all(call[:len(prefix)] == prefix for call in compose))
        operations = [call[len(prefix):] for call in compose]
        self.assertEqual(operations[0], ['up', '--wait-timeout', '60', '-d', '--wait', 'ioc-scale-db'])
        self.assertIn('CREATE DATABASE cfn_audit', ' '.join(operations[1]))
        self.assertIn('ioc-scale-cfn-svc', operations[2])
        self.assertEqual(operations[3], ['run', '--rm', '-T', 'scope-clickhouse-init'])
        self.assertEqual(operations[4][:3], ['exec', '-T', 'ioc-analytics-api'])
        self.assertEqual(operations[5][:3], ['exec', '-T', 'clickhouse-server'])
        for operation in operations:
            if '--wait' in operation:
                self.assertEqual(operation[operation.index('--wait-timeout') + 1], '60')
        binding = calls[-1]
        self.assertEqual(binding[0], str(DEMO / 'bootstrap/bootstrap.py'))
        self.assertEqual(binding[-4:], ['--mgmt', 'http://owned.test:19000', '--cfn-name', "owned 'workspace'"])
        self.assertFalse(any(arg in ('down', 'rm', '--volumes', '--remove-orphans') for call in calls for arg in call))

    def test_binding_change_restarts_only_cf_not_an_adapter(self):
        result, calls = self.start(BIND_RESULT='bound')
        self.assertEqual(result.returncode, 0, result.stderr)
        restarts = [call for call in calls if 'restart' in call]
        self.assertEqual(len(restarts), 1)
        self.assertEqual(restarts[0][-2:], ['restart', 'ioc-scale-cfn-svc'])
        self.assertEqual(calls[-1][-2:], ['--no-deps', 'ioc-scale-cfn-svc'])

    def test_platform_failure_stops_before_workspace_binding(self):
        result, calls = self.start(FAIL_SERVICE='ioc-scale-cfn-svc')
        self.assertEqual(result.returncode, 42, result.stderr)
        self.assertFalse(any(call[0].endswith('/bootstrap/bootstrap.py') for call in calls))
        self.assertFalse(any('scope-clickhouse-init' in call for call in calls))
