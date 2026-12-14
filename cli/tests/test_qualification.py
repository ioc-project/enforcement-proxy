# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Local evidence lifecycle contracts; fixtures never claim a live campaign."""
from contextlib import redirect_stdout
from datetime import datetime, timezone, timedelta
from io import StringIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.cli import main
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli import qualification as q


class QualificationTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.write('ids.json', {'mas_id': 'fixture', 'workloads': [
            {'workload_ref': 'compose:sample/service:agent', 'kind': 'agent', 'agent_id': 'fixture-agent'},
            {'workload_ref': 'compose:sample/service:tool', 'kind': 'mcp_server', 'mcp_server_id': 'fixture-tool'}]})
        self.write('app.json', {'services': {
            'agent': {'image': 'sample@sha256:' + 'a' * 64, 'healthcheck': {'test': ['CMD', '/ready']},
                      'environment': {'MCP_SERVER_URL': 'http://tool:8000/mcp', 'SECRET': 'do-not-print'}},
            'tool': {'image': 'tool:1', 'healthcheck': {'test': ['CMD', '/ready']}}}})
        self.write('setup.json', {'schema_version': 1, 'name': 'sample', 'adapter': 'envoy',
            'infra': 'docker-compose', 'platform': {'mode': 'external'},
            'mas': {'mode': 'existing', 'identity_file': 'ids.json'}, 'ce': {'mode': 'none'},
            'proxy': {'project': 'sample', 'application_files': ['app.json']}})
        self.config = Config.load(self.root / 'setup.json')
        self.write('versions.json', {'runtime': 'sha256:' + 'a' * 64})
        self.scope = {'schema_version': 1, 'flows': [{'source': 'fixture-agent', 'destination': 'fixture-tool',
            'protocol': 'mcp', 'operation': 'tools/call'}], 'exclusions': ['MCP content policy; model traffic'],
            'versions': {'application': 'commit-a', 'proxy': 'sha256:a', 'cf': 'sha256:b', 'ce': 'sha256:c'},
            'inputs': ['versions.json']}
        self.write('scope.json', self.scope)
        # A qualification operation must never execute native lifecycle commands or reach CF.
        self.execute = patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError('native execution'))
        self.execute.start()
        self.addCleanup(self.execute.stop)

    def write(self, name, value):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(value))
        return path

    def snapshot(self):
        return q.snapshot(self.config, str(self.root / 'scope.json'))

    def report(self, snapshot=None, result='passed'):
        snapshot = snapshot or self.snapshot()
        self.write('observations.json', {'fixture': True, 'counter_deltas': [1, 0, 0, 1]})
        data = {'schema_version': 1, 'snapshot_id': snapshot['snapshot_id'], 'campaign_id': 'unit-fixture',
                'completed_at': datetime.now(timezone.utc).isoformat(), 'result': result,
                'checks': {name: result for name in q.CHECKS}, 'artifacts': ['observations.json']}
        return self.write('report.json', data)

    def test_static_and_live_states_stay_separate_and_status_is_read_only(self):
        setup = Setup(self.config)
        before = setup.compatibility()
        self.assertEqual(before['analysis'], 'static')
        self.assertEqual(before['live_qualification']['status'], 'not-recorded')
        self.assertFalse(self.config.state.exists())
        result = q.record(self.config, str(self.report()))
        self.assertEqual(result['status'], 'matching')
        self.assertEqual(result['result'], 'passed')
        self.assertFalse(result['runtime_checked'])
        self.assertEqual(result['scope']['flows'], self.scope['flows'])
        after = setup.compatibility()
        self.assertEqual(after['status'], 'needs-verification')
        self.assertEqual(after['qualification'], 'not-run')
        self.assertEqual(after['live_qualification']['status'], 'matching')
        self.assertNotIn('do-not-print', json.dumps(after))
        self.assertEqual((self.config.state / 'qualification/latest.json').stat().st_mode & 0o777, 0o600)
        override = setup.compatibility(input_files=['app.json'])
        self.assertEqual(override['live_qualification']['status'], 'not-compared')

    def test_input_identity_policy_and_version_changes_mark_receipt_stale(self):
        q.record(self.config, str(self.report()))
        for name in ('app.json', 'ids.json', 'versions.json', 'scope.json', 'setup.json'):
            path = self.root / name
            original = path.read_text()
            path.write_text(original + '\n')
            with self.subTest(name=name):
                self.assertEqual(q.status(self.config)['status'], 'stale')
            path.write_text(original)
        with patch.object(q, '__version__', '999.0.0'):
            self.assertEqual(q.status(self.config)['status'], 'stale')
        self.assertEqual(q.status(self.config)['status'], 'matching')

    def test_failed_campaign_cannot_be_presented_as_passed(self):
        result = q.record(self.config, str(self.report(result='failed')))
        self.assertEqual((result['status'], result['result']), ('matching', 'failed'))
        path = self.report()
        value = json.loads(path.read_text())
        value['checks']['recovery'] = 'not-run'
        self.write('report.json', value)
        with self.assertRaises(SetupError):
            q.record(self.config, str(path))

    def test_changed_or_missing_artifacts_do_not_remain_matching(self):
        q.record(self.config, str(self.report()))
        self.write('observations.json', {'changed': True})
        self.assertEqual(q.status(self.config)['status'], 'invalid')
        (self.root / 'observations.json').unlink()
        self.assertEqual(q.status(self.config)['status'], 'unverifiable')

    def test_altered_report_or_receipt_is_not_accepted(self):
        q.record(self.config, str(self.report()))
        path = self.config.state / 'qualification/latest.json'
        saved = json.loads(path.read_text())
        saved['report']['campaign_id'] = 'invented'
        path.write_text(json.dumps(saved))
        self.assertEqual(q.status(self.config)['status'], 'invalid')
        path.write_text('not valid json')
        self.assertEqual(q.status(self.config)['status'], 'unverifiable')

    def test_campaign_must_follow_snapshot_and_current_inputs(self):
        path = self.report()
        data = json.loads(path.read_text())
        for completed in ('2020-01-01T00:00:00Z', '2020-01-01',
                          (datetime.now(timezone.utc) + timedelta(days=1)).isoformat()):
            data['completed_at'] = completed
            self.write('report.json', data)
            with self.subTest(completed=completed), self.assertRaises(SetupError):
                q.record(self.config, str(path))
        path = self.report()
        self.write('versions.json', {'runtime': 'changed'})
        with self.assertRaisesRegex(SetupError, 'changed since snapshot'):
            q.record(self.config, str(path))
        self.assertFalse((self.config.state / 'qualification/latest.json').exists())

    def test_scope_or_adapter_change_never_inherits_a_pass(self):
        q.record(self.config, str(self.report()))
        self.config.data['adapter'] = 'openshell'
        self.assertEqual(q.status(self.config)['status'], 'stale')
        self.config.data['adapter'] = 'envoy'
        self.scope['versions']['proxy'] = 'sha256:changed'
        self.write('scope.json', self.scope)
        self.assertEqual(q.status(self.config)['status'], 'stale')

    def test_foreign_installation_and_path_traversal_are_rejected(self):
        path = self.report()
        data = json.loads(path.read_text())
        data['snapshot_id'] = '../latest'
        self.write('report.json', data)
        with self.assertRaises(SetupError):
            q.record(self.config, str(path))
        q.record(self.config, str(self.report()))
        foreign = Config(self.root / 'other.json', self.config.data)
        self.assertEqual(q.status(foreign)['status'], 'stale')

    def test_newer_campaign_is_not_silently_replaced_by_older_one(self):
        first = self.report()
        data = json.loads(first.read_text())
        old = self.write('old.json', data)
        q.record(self.config, str(self.report()))
        with self.assertRaisesRegex(SetupError, 'newer campaign'):
            q.record(self.config, str(old))

    def test_blocked_static_inputs_stay_blocked_with_matching_report(self):
        model = json.loads((self.root / 'app.json').read_text())
        model['services']['agent']['environment']['MCP_SERVER_URL'] = 'http://foreign:8000/mcp'
        self.write('app.json', model)
        q.record(self.config, str(self.report()))
        report = Setup(self.config).compatibility()
        self.assertEqual(report['status'], 'blocked')
        self.assertEqual(report['live_qualification']['status'], 'matching')
        self.assertEqual(report['live_qualification']['result'], 'passed')

    def test_incomplete_scope_and_missing_inputs_leave_no_snapshot(self):
        for field in ('flows', 'exclusions', 'versions', 'inputs'):
            bad = dict(self.scope)
            bad[field] = []
            self.write('scope.json', bad)
            with self.subTest(field=field), self.assertRaises(SetupError):
                self.snapshot()
        self.write('scope.json', self.scope)
        (self.root / 'versions.json').unlink()
        with self.assertRaises(OSError):
            self.snapshot()
        self.assertFalse(self.config.state.exists())

    def test_private_snapshot_contains_no_rendered_secret_and_preserves_history(self):
        first = self.snapshot()
        self.assertNotIn('do-not-print', Path(first['path']).read_text())
        q.record(self.config, str(self.report(first)))
        q.record(self.config, str(self.report()))
        history = list((self.config.state / 'qualification/reports').glob('*.json'))
        self.assertEqual(len(history), 2)
        for path in history:
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertNotIn('do-not-print', path.read_text())

    def test_cli_commands_and_missing_required_options(self):
        def cli(*args):
            output = StringIO()
            with redirect_stdout(output):
                code = main(['--json', '--config', str(self.config.path), 'qualification', *args])
            return code, json.loads(output.getvalue())
        code, value = cli()
        self.assertEqual(code, 0)
        self.assertEqual(value['data']['status'], 'not-recorded')
        self.assertFalse(self.config.state.exists())
        self.assertEqual(cli('snapshot')[0], 2)
        code, value = cli('snapshot', '--scope-file', str(self.root / 'scope.json'))
        self.assertEqual(code, 0)
        path = self.report(value['data'])
        code, value = cli('record', '--evidence-file', str(path))
        self.assertEqual(code, 0)
        self.assertEqual(value['data']['status'], 'matching')


if __name__ == '__main__':
    unittest.main()
