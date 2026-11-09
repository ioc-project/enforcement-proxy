# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise the synchronization contract using real Git repositories and Beads."""
import json
import os
import importlib.util
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[2] / 'scripts/beads/main_sync.py'


class SnapshotTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location('beads_main_sync', SCRIPT)
        cls.module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.module)

    def test_full_fields_and_dependencies_are_compared_even_when_ids_and_dates_match(self):
        first = {'id': 'a', 'title': 'Task', 'updated_at': '2026-11-01T00:00:00Z',
                 'description': 'Old', 'dependencies': [{'depends_on_id': 'b', 'type': 'blocks'}]}
        changed = dict(first, description='New')
        self.assertNotEqual(self.module.records(json.dumps(first)), self.module.records(json.dumps(changed)))
        changed = dict(first, dependencies=[])
        self.assertNotEqual(self.module.records(json.dumps(first)), self.module.records(json.dumps(changed)))

    def test_duplicate_or_empty_snapshot_is_rejected(self):
        for payload in ['', '{"id":"a"}\n{"id":"a"}']:
            with self.subTest(payload=payload), self.assertRaises(self.module.SyncError):
                self.module.records(payload)


@unittest.skipUnless(shutil.which('bd'), 'Beads CLI required for local database integration')
class MainSyncTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix='beads-main-test-')
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.seed = self.root / 'seed'
        self.seed.mkdir()
        self.run_cmd(self.seed, 'git', 'init', '-q', '-b', 'main')
        self.run_cmd(self.seed, 'git', 'config', 'user.name', 'Test')
        self.run_cmd(self.seed, 'git', 'config', 'user.email', 'test@example.invalid')
        self.row = {'id': 'ioc-scaling-enforcement-proxy-a1', 'title': 'Main task',
                    'status': 'open', 'priority': 2, 'issue_type': 'task',
                    'created_at': '2026-11-01T00:00:00Z', 'updated_at': '2026-11-01T00:00:00Z'}
        beads = self.seed / '.beads'
        beads.mkdir()
        (beads / 'config.yaml').write_text('export:\n  auto: false\n')
        (beads / '.gitignore').write_text('embeddeddolt/\nmetadata.json\nmain-sync*/\nmain-sync*.json\nmain-sync.lock\n')
        self.write_rows(self.seed, [self.row])
        self.commit('initial')
        # A legacy Dolt ref is deliberately advertised by origin. It must never be adopted.
        self.run_cmd(self.seed, 'git', 'update-ref', 'refs/dolt/data', 'HEAD')
        self.clone = self.root / 'clone'
        self.run_cmd(self.root, 'git', 'clone', '-q', str(self.seed), str(self.clone))
        self.run_cmd(self.clone, 'git', 'config', 'user.name', 'Test')
        self.run_cmd(self.clone, 'git', 'config', 'user.email', 'test@example.invalid')

    def run_cmd(self, cwd, *args):
        result = subprocess.run(args, cwd=cwd, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result.stdout

    def cli(self, action, *args, ok=True, env=None):
        result = subprocess.run([sys.executable, str(SCRIPT), '--repo', str(self.clone),
                                 action, *args], text=True, capture_output=True, env=env)
        if ok:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        return result

    def write_rows(self, repo, rows):
        (repo / '.beads/issues.jsonl').write_text(''.join(json.dumps(r) + '\n' for r in rows))

    def commit(self, title):
        self.run_cmd(self.seed, 'git', 'add', '.beads')
        self.run_cmd(self.seed, 'git', 'commit', '-qm', title)

    def database(self):
        path = self.root / 'export.jsonl'
        self.run_cmd(self.clone, 'bd', 'export', '-o', str(path))
        return {r['id']: r for r in map(json.loads, path.read_text().splitlines())}

    def update_main(self):
        changed = dict(self.row, title='New main title', description='New requirement')
        self.write_rows(self.seed, [changed])
        self.commit('new main')
        return changed

    def test_fresh_clone_ignores_legacy_dolt_ref_and_check_is_read_only(self):
        before = self.run_cmd(self.seed, 'git', 'rev-parse', 'refs/dolt/data')
        self.cli('sync')
        self.assertEqual(self.database()[self.row['id']]['title'], 'Main task')
        initial = self.database()
        self.cli('check')
        self.assertEqual(self.database(), initial)
        self.assertEqual(self.run_cmd(self.seed, 'git', 'rev-parse', 'refs/dolt/data'), before)
        self.assertEqual(self.run_cmd(self.clone, 'git', 'status', '--porcelain', '--untracked-files=no'), '')

    def test_sync_preserves_pending_local_edits_and_explicit_discard_has_backup(self):
        self.cli('sync')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--description', 'Pending work')
        self.cli('sync', ok=False)
        self.assertEqual(self.database()[self.row['id']]['description'], 'Pending work')
        self.cli('sync', '--discard-local')
        self.assertNotEqual(self.database()[self.row['id']].get('description'), 'Pending work')
        backups = list((self.clone / '.beads/main-sync-backups').glob('*/issues.jsonl'))
        self.assertTrue(any('Pending work' in p.read_text() for p in backups))

    def test_stale_fields_cannot_be_exported_over_new_main(self):
        self.cli('sync')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--notes', 'Local notes')
        self.update_main()
        old = (self.clone / '.beads/issues.jsonl').read_bytes()
        self.cli('export', ok=False)
        self.assertEqual((self.clone / '.beads/issues.jsonl').read_bytes(), old)
        self.assertEqual(self.database()[self.row['id']]['notes'], 'Local notes')

    def test_clean_database_advances_after_merge_and_old_fields_disappear(self):
        self.cli('sync')
        self.update_main()
        self.run_cmd(self.clone, 'git', 'pull', '--ff-only')
        self.cli('check', ok=False)
        self.cli('sync')
        self.assertEqual(self.database()[self.row['id']]['title'], 'New main title')
        self.assertEqual(self.database()[self.row['id']]['description'], 'New requirement')
        self.cli('check')

    def test_export_protects_manual_file_edits_and_allows_intentional_bd_changes(self):
        self.cli('sync')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--description', 'Intentional change')
        path = self.clone / '.beads/issues.jsonl'
        original = path.read_bytes()
        self.write_rows(self.clone, [dict(self.row, title='Unexported file edit')])
        self.cli('export', ok=False)
        self.assertIn('Unexported file edit', path.read_text())
        path.write_bytes(original)
        self.cli('export')
        self.assertIn('Intentional change', path.read_text())
        self.cli('check')
        # Exported but uncommitted work must not be discarded by a subsequent sync.
        self.cli('sync', ok=False)

    def test_sync_removes_stale_relations_and_extra_ids_only_with_authorization(self):
        self.cli('sync')
        created = json.loads(self.run_cmd(self.clone, 'bd', 'create', 'Local extra', '--type', 'task', '--json'))
        self.run_cmd(self.clone, 'bd', 'dep', 'add', self.row['id'], created['id'])
        self.cli('sync', ok=False)
        self.cli('sync', '--discard-local')
        rows = self.database()
        self.assertEqual(set(rows), {self.row['id']})
        self.assertEqual(rows[self.row['id']].get('dependencies', []), [])
        self.cli('check')

    def test_check_validates_index_and_commit_not_only_working_file(self):
        self.cli('sync')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--notes', 'Not staged yet')
        self.cli('export')
        self.cli('check', '--staged', ok=False)
        self.cli('check', '--committed', ok=False)
        self.run_cmd(self.clone, 'git', 'add', '.beads/issues.jsonl')
        self.cli('check', '--staged')
        self.cli('check', '--committed', ok=False)
        self.run_cmd(self.clone, 'git', 'commit', '-qm', 'intentional task change')
        self.cli('check', '--committed')

    def test_staged_check_uses_the_index_selected_by_git(self):
        self.cli('sync')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--notes', 'Alternate index')
        self.cli('export')
        env = dict(os.environ, GIT_INDEX_FILE=str(self.root / 'alternate-index'))
        for args in (('read-tree', 'HEAD'), ('add', '.beads/issues.jsonl')):
            result = subprocess.run(['git', *args], cwd=self.clone, env=env, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
        self.cli('check', '--staged', env=env)
        self.cli('check', '--staged', ok=False)

    def test_installed_hooks_block_unexported_changes_and_preserve_pending_merge_work(self):
        scripts = self.clone / 'scripts/beads'
        scripts.mkdir(parents=True)
        for name in ('main_sync.py', 'install-beads-hooks.sh'):
            shutil.copy2(SCRIPT.parent / name, scripts / name)
        shutil.copytree(SCRIPT.parents[1].parent / '.beads/hooks', self.clone / '.beads/hooks')
        self.run_cmd(self.clone, 'sh', str(scripts / 'install-beads-hooks.sh'))
        self.assertEqual(self.run_cmd(self.clone, 'git', 'config', 'core.hooksPath').strip(), '.beads/hooks')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--notes', 'Pending hook work')
        blocked = subprocess.run(['sh', '.beads/hooks/pre-commit'], cwd=self.clone, capture_output=True)
        self.assertNotEqual(blocked.returncode, 0)
        self.update_main()
        self.run_cmd(self.clone, 'git', 'pull', '--ff-only')
        self.assertEqual(self.database()[self.row['id']]['notes'], 'Pending hook work')
        self.assertEqual(self.database()[self.row['id']]['title'], 'Main task')

    def test_installer_accepts_verified_pending_export_without_resetting_it(self):
        self.cli('sync')
        self.run_cmd(self.clone, 'bd', 'update', self.row['id'], '--notes', 'Reviewed pending export')
        self.cli('export')
        scripts = self.clone / 'scripts/beads'
        scripts.mkdir(parents=True)
        for name in ('main_sync.py', 'install-beads-hooks.sh'):
            shutil.copy2(SCRIPT.parent / name, scripts / name)
        self.run_cmd(self.clone, 'sh', str(scripts / 'install-beads-hooks.sh'))
        self.assertEqual(self.database()[self.row['id']]['notes'], 'Reviewed pending export')

    def test_failed_bootstrap_keeps_old_database_and_baseline(self):
        self.cli('sync')
        old = self.database()
        baseline = (self.clone / '.beads/main-sync-state.json').read_bytes()
        # A malformed issue is valid JSON but cannot be imported by Beads.
        self.write_rows(self.seed, [dict(self.row, status='unsupported-status')])
        self.commit('invalid snapshot')
        self.run_cmd(self.clone, 'git', 'pull', '--ff-only')
        self.cli('sync', ok=False)
        self.assertEqual(self.database(), old)
        self.assertEqual((self.clone / '.beads/main-sync-state.json').read_bytes(), baseline)

    def test_without_baseline_export_fails_and_preserves_snapshot(self):
        original = (self.clone / '.beads/issues.jsonl').read_bytes()
        self.cli('export', ok=False)
        self.assertEqual((self.clone / '.beads/issues.jsonl').read_bytes(), original)

    def test_failed_fetch_does_not_touch_database_or_snapshot(self):
        self.cli('sync')
        before = self.database()
        original = (self.clone / '.beads/issues.jsonl').read_bytes()
        self.run_cmd(self.clone, 'git', 'remote', 'set-url', 'origin', str(self.root / 'missing'))
        self.cli('sync', '--discard-local', ok=False)
        self.assertEqual(self.database(), before)
        self.assertEqual((self.clone / '.beads/issues.jsonl').read_bytes(), original)


if __name__ == '__main__':
    unittest.main()
