# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Local, owner-reported campaign evidence; never a runtime authorization signal."""
import hashlib
import json
from datetime import datetime, timezone
from pathlib import Path
import re
import uuid

from . import __version__, resources
from .config import document, text
from .errors import SetupError
from .state import locked, save, write_private

NOTE = ('Owner-reported evidence matched against local inputs only. No live services, '
        'running image versions, enforcement or authenticity were checked. '
        'Matching evidence applies only to its recorded scope and campaign time.')
CHECKS = {'allow', 'deny', 'cf-failure', 'recovery', 'audit', 'pre-decision-evidence'}


def _hash(value):
    return hashlib.sha256(value).hexdigest()


def _digest(value):
    return _hash(json.dumps(value, sort_keys=True, separators=(',', ':')).encode())


def _read(path):
    if path.stat().st_size > 8 * 1024 * 1024:
        raise SetupError('qualification document exceeds 8 MiB', 'qualification_input')
    return document(path)


def _time(value):
    parsed = datetime.fromisoformat(text(value, 'campaign timestamp').replace('Z', '+00:00'))
    if parsed.tzinfo is None:
        raise SetupError('campaign timestamp requires a timezone', 'qualification_input')
    return parsed


def _scope(path):
    scope = _read(path)
    if set(scope) != {'schema_version', 'flows', 'exclusions', 'versions', 'inputs'} or type(scope['schema_version']) is not int or scope['schema_version'] != 1:
        raise SetupError('scope requires schema_version=1, flows, exclusions, versions and inputs', 'qualification_input')
    if not isinstance(scope['flows'], list) or not scope['flows']:
        raise SetupError('scope requires explicit flows', 'qualification_input')
    for flow in scope['flows']:
        if not isinstance(flow, dict) or set(flow) != {'source', 'destination', 'protocol', 'operation'}:
            raise SetupError('each flow requires source, destination, protocol and operation', 'qualification_input')
        for key, value in flow.items():
            text(value, 'flow.' + key)
    for field in ('exclusions', 'inputs'):
        if not isinstance(scope[field], list) or not scope[field]:
            raise SetupError('scope requires explicit ' + field, 'qualification_input')
        for value in scope[field]:
            text(value, field)
    if not isinstance(scope['versions'], dict) or not {'application', 'proxy', 'cf', 'ce'} <= scope['versions'].keys():
        raise SetupError('scope requires application, proxy, cf and ce versions', 'qualification_input')
    for key, value in scope['versions'].items():
        text(value, 'versions.' + key)
    return scope


def _file_hash(path):
    # Streaming avoids loading large referenced evidence into memory.
    with path.open('rb') as source:
        digest = hashlib.sha256()
        while chunk := source.read(1024 * 1024):
            digest.update(chunk)
        return digest.hexdigest()


def _binding(config, scope_path):
    from .compatibility import render_compose, _documents
    scope = _scope(scope_path)
    paths = {config.path.resolve(), scope_path}
    for section in ('platform', 'mas', 'ce', 'proxy'):
        for key, value in config.data[section].items():
            if key.endswith('_file') and isinstance(value, str):
                paths.add(config.resolve(value))
            elif key.endswith('_files') or key == 'manifests':
                if isinstance(value, list):
                    paths.update(config.resolve(item) for item in value)
            elif key == 'chart' and isinstance(value, str):
                chart = config.resolve(value)
                if not chart.is_dir():
                    raise SetupError('qualification requires a local chart directory', 'qualification_input')
                paths.update(p for p in chart.rglob('*') if p.is_file())
    if config.identity_path.is_file():
        paths.add(config.identity_path)
    paths.update((scope_path.parent / p).resolve() for p in scope['inputs'])
    files = {str(p): _file_hash(p) for p in sorted(paths)}
    application_files = config.data['proxy'].get('application_files', [])
    rendered = (_documents(config, application_files) if application_files else
                render_compose(config) if config.data['infra'] == 'docker-compose' else [])
    if not rendered:
        raise SetupError('qualification requires rendered application inputs or Compose files', 'qualification_input')
    resources.verify()
    inputs = config.data
    if config.inline_members is not None and config.data['adapter'] == 'openshell':
        # The YAML stores variable names. A changed gateway or image must
        # invalidate the old qualification even when the YAML is unchanged.
        inputs = {**inputs, 'openshell_environment': config.inline_environment}
    return {'config_sha256': _digest(inputs), 'files': files,
            'application_sha256': _digest(rendered), 'cli_version': __version__,
            'resources_sha256': _file_hash(resources.ASSETS / 'provenance.json'),
            'scope_sha256': _digest(scope)}, scope


def _root(config):
    return config.state / 'qualification'


def snapshot(config, scope_file):
    scope_path = Path(text(scope_file, '--scope-file')).expanduser().resolve()
    binding, scope = _binding(config, scope_path)
    identifier = uuid.uuid4().hex
    record = {'schema_version': 1, 'snapshot_id': identifier,
              'captured_at': datetime.now(timezone.utc).isoformat(),
              'installation': str(config.path.resolve()), 'adapter': config.data['adapter'],
              'infra': config.data['infra'], 'scope_path': str(scope_path),
              'scope': scope, 'binding': binding}
    with locked(_root(config)):
        path = _root(config) / 'snapshots' / (identifier + '.json')
        write_private(path, json.dumps(record, indent=2) + '\n', replace=False)
    return {'status': 'snapshot-created', 'snapshot_id': identifier, 'path': str(path),
            'scope': scope, 'note': 'Run the campaign after this snapshot; snapshot creation is not qualification.'}


def _report(value):
    if not isinstance(value, dict) or set(value) != {'schema_version', 'snapshot_id', 'campaign_id', 'completed_at', 'result', 'checks', 'artifacts'} or type(value['schema_version']) is not int or value['schema_version'] != 1:
        raise SetupError('invalid campaign report fields or schema version', 'qualification_input')
    if not isinstance(value['snapshot_id'], str) or not re.fullmatch('[a-f0-9]{32}', value['snapshot_id']):
        raise SetupError('invalid snapshot_id', 'qualification_input')
    text(value['campaign_id'], 'campaign_id')
    if value['result'] not in ('passed', 'failed') or not isinstance(value['checks'], dict) or set(value['checks']) != CHECKS:
        raise SetupError('report requires all six named qualification checks and passed|failed result', 'qualification_input')
    if any(result not in ('passed', 'failed', 'not-run') for result in value['checks'].values()):
        raise SetupError('invalid qualification check result', 'qualification_input')
    if value['result'] == 'passed' and set(value['checks'].values()) != {'passed'}:
        raise SetupError('passed campaign requires every check to pass', 'qualification_input')
    if not isinstance(value['artifacts'], list) or not value['artifacts']:
        raise SetupError('report requires local evidence artifacts', 'qualification_input')
    for name in value['artifacts']:
        text(name, 'artifact path')
    return value


def record(config, evidence_file):
    path = Path(text(evidence_file, '--evidence-file')).expanduser().resolve()
    report = _report(_read(path))
    root = _root(config)
    snap_path = root / 'snapshots' / (report['snapshot_id'] + '.json')
    snap = _read(snap_path)
    if (snap.get('schema_version') != 1 or snap.get('snapshot_id') != report['snapshot_id']
            or _digest(snap.get('scope')) != snap.get('binding', {}).get('scope_sha256')):
        raise SetupError('invalid local snapshot', 'qualification_input')
    if snap['installation'] != str(config.path.resolve()):
        raise SetupError('snapshot belongs to another installation', 'qualification_input')
    completed = _time(report['completed_at'])
    if not _time(snap['captured_at']) <= completed <= datetime.now(timezone.utc):
        raise SetupError('campaign must complete after snapshot and not in the future', 'qualification_input')
    current, _ = _binding(config, Path(snap['scope_path']))
    if current != snap['binding']:
        raise SetupError('installation changed since snapshot; do not attach this campaign to current inputs', 'qualification_stale')
    artifacts = {str((path.parent / name).resolve()): _file_hash((path.parent / name).resolve())
                 for name in report['artifacts']}
    saved = {'schema_version': 1, 'snapshot': snap, 'report': report,
             'evidence_path': str(path), 'evidence_sha256': _file_hash(path), 'artifacts': artifacts}
    with locked(root):
        latest = root / 'latest.json'
        if latest.exists() and _time(_read(latest)['report']['completed_at']) > completed:
            raise SetupError('a newer campaign is already recorded', 'qualification_input')
        # Keep old reports as history, and replace the selected campaign atomically.
        save(root / 'reports' / (uuid.uuid4().hex + '.json'), saved)
        save(latest, saved)
    return status(config)


def status(config):
    base = {'mode': 'local-evidence', 'runtime_checked': False, 'note': NOTE}
    path = _root(config) / 'latest.json'
    if not path.exists():
        return dict(base, status='not-recorded')
    try:
        saved = _read(path)
        report = _report(saved['report'])
        snap = saved['snapshot']
        if saved['schema_version'] != 1 or snap['schema_version'] != 1 or snap['snapshot_id'] != report['snapshot_id']:
            raise ValueError()
        if snap['installation'] != str(config.path.resolve()):
            return dict(base, status='stale', reason='installation-changed')
        original = _read(_root(config) / 'snapshots' / (report['snapshot_id'] + '.json'))
        if original != snap or _digest(snap['scope']) != snap['binding']['scope_sha256']:
            return dict(base, status='invalid', reason='snapshot-changed')
        if (_file_hash(Path(saved['evidence_path'])) != saved['evidence_sha256']
                or _read(Path(saved['evidence_path'])) != report):
            return dict(base, status='invalid', reason='campaign-report-changed')
        if not saved['artifacts'] or any(_file_hash(Path(p)) != digest for p, digest in saved['artifacts'].items()):
            return dict(base, status='invalid', reason='evidence-artifact-changed')
        current, _ = _binding(config, Path(snap['scope_path']))
        changed = [key for key in current if current[key] != snap['binding'].get(key)]
        result = dict(base, campaign_id=report['campaign_id'], completed_at=report['completed_at'],
                      result=report['result'], checks=report['checks'], scope=snap['scope'],
                      adapter=snap['adapter'], infra=snap['infra'])
        return dict(result, status='stale' if changed else 'matching', changed=changed)
    except (OSError, SetupError, ValueError, KeyError, TypeError, AttributeError):
        return dict(base, status='unverifiable', reason='required-local-input-or-evidence-missing-or-invalid')


def run(config, action='status', *, scope_file=None, evidence_file=None):
    if action == 'status' and not scope_file and not evidence_file:
        return status(config)
    if action == 'snapshot' and scope_file and not evidence_file:
        return snapshot(config, scope_file)
    if action == 'record' and evidence_file and not scope_file:
        return record(config, evidence_file)
    raise SetupError('qualification expects status, snapshot --scope-file, or record --evidence-file', 'arguments')
