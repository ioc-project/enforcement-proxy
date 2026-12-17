#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""NOA-owned registration and CE inputs for the installed setup CLI."""
import argparse
import fcntl
import importlib.util
import json
import os
from pathlib import Path
import sys

from docker_cli import DemoCLIError, load, management, require_installed

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'qualification/docker-compose/noa'

PLATFORM_STAGES = [
    {'action': 'up', 'services': ['ioc-scale-db'], 'wait': True},
    {'action': 'run', 'services': ['demo-audit-init'], 'container_name': 'ioc-noa-audit-init'},
    {'action': 'up', 'services': ['ioc-scale-cfn-svc', 'ioc-analytics-api', 'otel-collector', 'rabbitmq'], 'wait': True},
    {'action': 'run', 'services': ['scope-clickhouse-init'], 'container_name': 'ioc-noa-clickhouse-bootstrap'},
    {'action': 'run', 'services': ['demo-telemetry-init'], 'container_name': 'ioc-noa-telemetry-init'},
    {'action': 'up', 'services': ['ioc-scale-cf-mgmt-plane-ui', 'norm']},
    {'action': 'up', 'services': ['scope-rabbitmq-init']},
    {'action': 'up', 'services': ['ioc-scale-cf-mgmt-plane-ui'], 'wait': True},
]


def provisioner():
    spec = importlib.util.spec_from_file_location('noa_cli_provision', DEMO / 'bootstrap/provision.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def register(owner, *, management_url, cfn_name, recover_id=None):
    require_installed()
    values = load([owner])
    module = provisioner()
    bootstrap = json.loads((DEMO / 'config/bootstrap.json').read_text())
    identity = Path(values['RUNTIME_IDENTITY_FILE'])
    directory = identity.parent
    legacy = directory / module.RECEIPT_NAME
    if legacy.exists():
        with (directory / '.provision.lock').open('a+b') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            return adopt_receipt(module, legacy, bootstrap, cfn_name, management_url, values)
    project = values['COMPOSE_PROJECT_NAME']
    manifest = {'name': bootstrap['mas_name'], 'description': bootstrap['mas_description'],
        'agents': [{'key': alias, 'name': name, 'workload_ref': f'compose:{project}/service:{service}'}
                   for alias, service, name in module._local_agents(values['RUNTIME_ADAPTER'], 'docker')],
        'mcp_servers': [{'key': 'noa-mcp', 'name': 'NOA MCP tool server',
                         'workload_ref': f'compose:{project}/service:noa-mcp', 'transport': 'streamable-http',
                         'config': {'url': 'http://noa-mcp:8001/mcp'}}],
        'providers': [{'key': 'noa-llm', 'name': 'NOA model gateway', 'setting': 'AI_GATEWAY_BASE_URL'}]}
    result = action(owner, 'register', management_url=management_url, cfn_name=cfn_name,
                    manifest=manifest, recover_id=recover_id)
    # Policy rendering remains owned by NOA and consumes only canonical IDs.
    from attach_noa import attach
    attach(values['RUNTIME_ADAPTER'], identity, project, directory)
    return result


def adopt_receipt(module, legacy, bootstrap, cfn_name, management_url, values):
    template = json.loads((DEMO / 'config/config.json').read_text())
    def fingerprint(policy):
        return module._digest(module._json_bytes({'config': bootstrap, 'ce_template': policy, 'cfn_name': cfn_name}))

    digest = fingerprint(template)
    scope = ('docker', values['COMPOSE_PROJECT_NAME'], management_url.rstrip('/'))
    try:
        record = module._load_receipt(legacy, *scope, digest)
    except module.ProvisioningError:
        # main's v2 receipt covered the CE template as well as registration inputs.
        # Accept only that known policy revision with the same bootstrap and CFN.
        previous = json.loads((DEMO / 'config/migrations/receipt-v2-ce-template.json').read_text())
        try:
            record = module._load_receipt(legacy, *scope, fingerprint(previous))
        except module.ProvisioningError as error:
            raise ValueError(str(error)) from None
    if record['state'] != 'complete':
        raise ValueError('Legacy NOA registration is incomplete. Recover the exact recorded operation with '
                         'bootstrap/provision.py before using the CLI; retain provisioning-receipt.json and canonical artifacts.')
    artifacts = module._artifacts(record, template, values['RUNTIME_ADAPTER'])
    for name in ('identities.json', 'mas-id'):
        path = legacy.parent / name
        if path.is_symlink() or not path.is_file() or path.read_bytes() != artifacts[name] or record.get('artifact_hashes', {}).get(name) != module._digest(artifacts[name]):
            raise ValueError('Legacy NOA canonical artifact changed; recover its recorded identity before CLI adoption')
    policy = legacy.parent / 'ce-config.json'
    if not policy.is_file() or policy.read_bytes() != artifacts[policy.name]:
        module._atomic_write(policy, artifacts[policy.name])
    # Publishing the receipt last makes an interrupted policy refresh retryable.
    if record['input_hash'] != digest:
        record['input_hash'] = digest
        module._atomic_write(legacy, module._json_bytes(record))
    return {'mas_id': record['mas_id'], 'legacy_identity_verified': True}


def action(owner, command, *, management_url, cfn_name, **options):
    values = load([owner])
    selected = values['COMPOSE_FILE'].split(values.get('COMPOSE_PATH_SEPARATOR', os.pathsep))
    overlays = DEMO / 'compose'
    application = {overlays / name for name in ('compose.yaml', 'compose.openshell.yaml', 'compose.envoy.yaml')}
    overrides = [path for path in selected[1:] if Path(path).resolve() not in application]
    base = [selected[0], overlays / 'compose.platform.yaml']
    files = [*base, overlays / 'compose.ce.yaml', *overrides]
    return management(owner, command, bootstrap=json.loads((DEMO / 'config/bootstrap.json').read_text()),
                      compose_files=files, management_url=management_url, cfn_name=cfn_name,
                      platform_files=[*base, overlays / 'compose.init.yaml', *overrides],
                      platform_stages=PLATFORM_STAGES, **options)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('platform-up', 'platform-restart', 'register', 'bind-workspace', 'ce-up', 'associate-ce'))
    parser.add_argument('--owner', required=True)
    parser.add_argument('--management-url', required=True)
    parser.add_argument('--cfn-name', default='')
    parser.add_argument('--recover-mas-id')
    args = parser.parse_args()
    try:
        kwargs = {'management_url': args.management_url, 'cfn_name': args.cfn_name}
        if args.action == 'register':
            result = register(args.owner, **kwargs, recover_id=args.recover_mas_id)
        else:
            result = action(args.owner, args.action, **kwargs)
        if args.action == 'bind-workspace':
            print('bound' if result.get('changed') else 'unchanged')
        else:
            print(json.dumps(result))
        return 0
    except (DemoCLIError, OSError, ValueError, KeyError) as error:
        print(str(error), file=sys.stderr)
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
