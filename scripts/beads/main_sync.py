#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Keep the disposable embedded Beads database tied to a reviewed main snapshot."""
from __future__ import annotations

import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import fcntl
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

SNAPSHOT = '.beads/issues.jsonl'
PREFIX = 'ioc-scaling-enforcement-proxy'
DERIVED = {'_type', 'schema_version', 'dependency_count', 'dependent_count', 'comment_count'}


class SyncError(Exception):
    pass


def run(root, *args):
    # Never let a caller's Beads/Git directory override redirect operations to another database.
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(('BEADS_', 'BD_', 'GIT_DIR', 'GIT_WORK_TREE', 'GIT_INDEX_FILE'))}
    if args[:2] == ('git', 'show') and len(args) > 2 and args[2].startswith(':'):
        # Git commit --only/-a may select a temporary index for its hooks.
        if 'GIT_INDEX_FILE' in os.environ:
            env['GIT_INDEX_FILE'] = os.environ['GIT_INDEX_FILE']
    result = subprocess.run(args, cwd=root, env=env, text=True, capture_output=True)
    if result.returncode:
        raise SyncError(f"{' '.join(args[:3])} failed: {result.stderr.strip() or result.stdout.strip()}")
    return result.stdout


def records(text):
    result = {}
    for line in text.splitlines():
        if not line.strip():
            continue
        row = json.loads(line)
        ident = row.get('id')
        if not ident or ident in result:
            raise SyncError('Snapshot has a missing or duplicate issue ID')
        row = {k: v for k, v in row.items() if k not in DERIVED}
        for field in ('labels', 'dependencies', 'comments'):
            items = row.get(field) or []
            if items:
                row[field] = sorted(items, key=lambda item: json.dumps(item, sort_keys=True))
            else:
                row.pop(field, None)
        result[ident] = row
    if not result:
        raise SyncError('Refusing an empty Beads snapshot')
    return result


def save(path, value):
    data = json.dumps(value, sort_keys=True, indent=2) + '\n'
    tmp = path.with_suffix('.tmp')
    tmp.write_text(data)
    tmp.replace(path)


def database(root):
    with tempfile.TemporaryDirectory(prefix='beads-read-') as directory:
        path = Path(directory) / 'issues.jsonl'
        context = json.loads(run(root, 'bd', 'context', '--json'))
        if (context.get('dolt_mode') != 'embedded' or
                Path(context['beads_dir']).resolve() != (root / '.beads').resolve()):
            raise SyncError('Only a checkout-owned embedded database is supported; use the primary checkout')
        run(root, 'bd', 'export', '-o', str(path))
        text = path.read_text()
        return text, records(text)


def authoritative(root, offline):
    if not offline:
        run(root, 'git', 'fetch', '--quiet', 'origin', '+refs/heads/main:refs/remotes/origin/main')
    return records(run(root, 'git', 'show', f'origin/main:{SNAPSHOT}'))


@contextmanager
def lock(beads):
    with (beads / 'main-sync.lock').open('a') as handle:
        try:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise SyncError('Another Beads synchronization is running') from exc
        yield


def rebuild(root, snapshot, existing, checkpoint):
    """Build without a remote, verify, then replace only this checkout's embedded store."""
    beads = root / '.beads'
    with tempfile.TemporaryDirectory(prefix='beads-main-build-') as directory:
        staging = Path(directory)
        run(staging, 'git', 'init', '-q')
        run(staging, 'git', 'config', 'user.name', 'Beads local bootstrap')
        run(staging, 'git', 'config', 'user.email', 'beads@localhost.invalid')
        run(staging, 'git', 'config', 'core.hooksPath', '/dev/null')
        staged = staging / '.beads'
        staged.mkdir(mode=0o700)
        (staged / 'config.yaml').write_text('dolt.local-only: true\nexport:\n  auto: false\n')
        if (beads / 'metadata.json').exists():
            shutil.copy2(beads / 'metadata.json', staged / 'metadata.json')
        (staged / 'issues.jsonl').write_text(snapshot)
        run(staging, 'bd', 'init', '--reinit-local', '--from-jsonl', '--skip-hooks',
            '--skip-agents', '--non-interactive', '--prefix', PREFIX)
        _, imported = database(staging)
        if imported != records(snapshot):
            raise SyncError('Bootstrap changed issue fields or relationships; original database retained')
        if (beads / 'issues.jsonl').read_text() != snapshot:
            raise SyncError('Snapshot changed during bootstrap; original database retained')
        if existing is not None and database(root)[1] != existing[1]:
            raise SyncError('Database changed during bootstrap; original database retained')
        backup_root = beads / 'main-sync-backups'
        backup_root.mkdir(exist_ok=True)
        backup = Path(tempfile.mkdtemp(prefix=datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%S-'),
                                       dir=backup_root))
        (backup / 'issues.jsonl').write_text(existing[0] if existing else snapshot)
        for filename in ('metadata.json', 'main-sync-state.json'):
            if (beads / filename).exists():
                shutil.copy2(beads / filename, backup / filename)
        old = beads / 'embeddeddolt'
        if old.exists():
            old.rename(backup / 'embeddeddolt')
        try:
            # Copy on the target filesystem, then rename, even when TMPDIR is on another volume.
            shutil.copytree(staged / 'embeddeddolt', beads / 'main-sync-new')
            (beads / 'main-sync-new').rename(old)
            shutil.copy2(staged / 'metadata.json', beads / 'metadata.json')
            if database(root)[1] != imported:
                raise SyncError('Installed database verification failed')
            save(beads / 'main-sync-state.json', checkpoint)
        except BaseException:
            shutil.rmtree(old, ignore_errors=True)
            shutil.rmtree(beads / 'main-sync-new', ignore_errors=True)
            if (backup / 'embeddeddolt').exists():
                (backup / 'embeddeddolt').rename(old)
            if (backup / 'metadata.json').exists():
                shutil.copy2(backup / 'metadata.json', beads / 'metadata.json')
            else:
                (beads / 'metadata.json').unlink(missing_ok=True)
            raise
        print(f'Backup: {backup}')


def execute(args):
    root = Path(run(args.repo, 'git', 'rev-parse', '--show-toplevel').strip()).resolve()
    beads = root / '.beads'
    # Worktrees may redirect bd into another checkout. Never reset that shared store.
    if (beads / 'redirect').exists() or (root / '.git').is_file():
        raise SyncError('Run this command in the primary checkout, not a linked worktree')
    if not beads.is_dir():
        raise SyncError('Missing versioned .beads directory')
    with lock(beads):
        main = authoritative(root, args.offline)
        path = root / SNAPSHOT
        snapshot = path.read_text()
        current = records(snapshot)
        state_path = beads / 'main-sync-state.json'
        state = json.loads(state_path.read_text()) if state_path.exists() else None
        has_database = (beads / 'embeddeddolt').exists()
        if (beads / 'dolt').exists():
            raise SyncError('Server-mode/legacy database found; automatic replacement is unsupported')
        existing = database(root) if has_database else None
        if args.action == 'sync':
            if current != main:
                raise SyncError('Checkout snapshot differs from main; preserve pending changes and integrate main first')
            if existing is not None:
                clean = existing[1] == main or (state is not None and existing[1] == state['main'])
                if not clean and not args.discard_local:
                    raise SyncError('Pending local Beads changes; export/review them or explicitly use --discard-local')
            checkpoint = {'main': main, 'exported': main}
            if existing is not None and existing[1] == main:
                save(state_path, checkpoint)
                print(f'Already synchronized: {len(main)} records')
            else:
                rebuild(root, snapshot, existing, checkpoint)
                print(f'Synchronized: {len(main)} records')
            return
        if state is None:
            raise SyncError('No synchronization baseline; run sync before editing or exporting')
        if main != state['main']:
            raise SyncError('Main changed since synchronization; integrate main and reconcile pending changes before export')
        if existing is None:
            raise SyncError('Local database is missing; run sync')
        if args.action == 'check':
            if existing[1] != current or current != state['exported']:
                raise SyncError('Database/snapshot diverged from the verified export; run sync or export as appropriate')
            revision = ':' if args.staged else 'HEAD:' if args.committed else None
            if revision is not None:
                published = records(run(root, 'git', 'show', revision + SNAPSHOT))
                if published != current:
                    raise SyncError('Staged/committed snapshot differs from the verified export')
            print(f'Verified: {len(current)} records; main baseline is current')
            return
        if current != state['exported']:
            raise SyncError('Snapshot has pending file edits; refusing to overwrite them')
        missing = main.keys() - existing[1].keys()
        if missing:
            raise SyncError(f'Export would remove main records: {sorted(missing)}')
        # Recheck the tracked file before replacing it; atomic write preserves readers on failure.
        if path.read_text() != snapshot:
            raise SyncError('Snapshot changed while exporting')
        tmp = beads / 'main-sync-export.tmp'
        tmp.write_text(existing[0])
        tmp.replace(path)
        save(state_path, {'main': main, 'exported': existing[1]})
        print(f'Exported {len(existing[1])} records; review the Git diff and regenerate docs')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--repo', type=Path, default=Path.cwd())
    commands = parser.add_subparsers(dest='action', required=True)
    for action in ('sync', 'check', 'export'):
        command = commands.add_parser(action)
        command.add_argument('--offline', action='store_true', help='Use already-fetched origin/main')
        if action == 'check':
            source = command.add_mutually_exclusive_group()
            source.add_argument('--staged', action='store_true', help='Also verify the Git index')
            source.add_argument('--committed', action='store_true', help='Also verify HEAD')
        if action == 'sync':
            command.add_argument('--discard-local', action='store_true',
                                 help='Explicitly discard pending database edits after backup; tracked file edits stay protected')
    try:
        execute(parser.parse_args())
    except (SyncError, OSError, ValueError, KeyError) as exc:
        print(f'Beads: {exc}', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
