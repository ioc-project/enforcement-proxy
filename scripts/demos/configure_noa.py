#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Persist the demo's native context in its one protected installation env."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'lib'))
from literal_dotenv import load


def ce_input_digest(directory):
    """CE loads these inputs once; changed bytes require a new container."""
    paths = [directory / name for name in ('ce-config.json', 'mas-id')]
    if not all(path.is_file() for path in paths):
        return 'unconfigured'
    digest = hashlib.sha256()
    for path in paths:
        content = path.read_bytes()
        digest.update(path.name.encode() + b'\0')
        digest.update(len(content).to_bytes(8, 'big'))
        digest.update(content)
    return digest.hexdigest()


def configure(owner, repo, cf, adapter, images=None, identity=None, *, preview=False, require_identity=False):
    owner, repo, cf = (Path(path).resolve() for path in (owner, repo, cf))
    values = load([owner])
    mode = images or values.get('RUNTIME_IMAGES', 'local')
    if adapter not in ('envoy', 'shadi', 'openshell') or mode not in ('local', 'pull'):
        raise ValueError('adapter must be envoy, shadi or openshell; images must be local or pull')
    demo = repo / 'demos/docker-compose/noa'
    directory = demo / '.local/automatic'
    if identity:
        if not Path(identity).is_absolute():
            raise ValueError('identity must be an absolute path')
        identity = Path(identity).resolve(strict=True)
    elif values.get('DEMO_CANONICAL_IDENTITY_FILE') or values.get('RUNTIME_IDENTITY_FILE'):
        identity = Path(values.get('DEMO_CANONICAL_IDENTITY_FILE') or values['RUNTIME_IDENTITY_FILE'])
        identity = identity if identity.is_absolute() else owner.parent / identity
        identity = identity.resolve()
    else:
        identity = directory / 'identities.json'
    owned = identity == directory / 'identities.json'
    directory = directory if owned else demo / '.local/external'
    files = [cf / 'docker-compose.yml', demo / 'compose/compose.yaml', demo / f'compose/compose.{adapter}.yaml']
    if os.environ.get('DEMO_COMPOSE_OVERRIDE'):
        files.append(Path(os.environ['DEMO_COMPOSE_OVERRIDE']).resolve(strict=True))
    elif values.get('COMPOSE_FILE'):
        captured = values['COMPOSE_FILE'].split(os.pathsep)
        native = {str(demo / f'compose/compose.{name}.yaml') for name in ('envoy', 'shadi', 'openshell')}
        if captured[:2] == [str(path) for path in files[:2]] and len(captured) >= 3 and captured[2] in native:
            files.extend(Path(path) for path in captured[3:])
    state = Path(values.get('RUNTIME_STATE_DIRECTORY') or demo / '.local/runtime')
    if not state.is_absolute():
        raise ValueError('RUNTIME_STATE_DIRECTORY must be absolute')
    context = {
        'RUNTIME_ADAPTER': adapter, 'RUNTIME_IMAGES': mode,
        'RUNTIME_IDENTITY_FILE': str(identity),
        'DEMO_CANONICAL_IDENTITY_FILE': str(identity),
        'RUNTIME_IDENTITY_RECEIPT': str(directory / 'provisioning-receipt.json') if owned else '',
        'RUNTIME_IDENTITY_PROJECTION': '{}',
        'RUNTIME_STATE_DIRECTORY': str(state),
        'RUNTIME_CONTROLLER_NAME': 'ioc-scale-demo-noa-enforcement-operator',
        'RUNTIME_CONTROLLER_PROJECT': json.loads((demo / 'cf-contract.json').read_text())['project'],
        'COMPOSE_PROJECT_NAME': json.loads((demo / 'cf-contract.json').read_text())['project'],
        'COMPOSE_PROFILES': '',
        'COMPOSE_FILE': os.pathsep.join(str(path) for path in files),
        'COMPOSE_ENV_FILES': str(cf / '.env'),
        'DEMO_ROOT': str(demo), 'DEMO_PROXY_ROOT': str(repo),
        'DEMO_CONTAINER_PREFIX': values.get('DEMO_CONTAINER_PREFIX') or 'ioc-scale-demo-noa',
        'DEMO_IDENTITY_DIRECTORY': str(directory),
        'DEMO_CE_CONFIG_FILE': str(directory / 'ce-config.json'),
        'DEMO_CE_INPUT_DIGEST': ce_input_digest(directory),
        'DEMO_CE_NAME': 'noa-demo-ce',
        'AUDIT_PERSISTENCE_MODE': values.get('AUDIT_PERSISTENCE_MODE') or 'AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN',
        'NOA_RUNTIME_UID': str(os.getuid()), 'NOA_RUNTIME_GID': str(os.getgid()),
    }
    if not values.get('DEMO_MAS_IMAGE'):
        context['DEMO_MAS_IMAGE'] = 'ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest'
    if not values.get('JOURNAL_TLS_DIRECTORY'):
        journal = demo / '.local/journal'
        context['JOURNAL_TLS_DIRECTORY'] = str(journal)
    if adapter == 'openshell':
        state = Path(values.get('NOA_OPENSHELL_STATE_DIRECTORY') or demo / '.local/openshell').resolve()
        sys.path.insert(0, str(demo / 'openshell'))
        from setup import installation_settings
        context.update(installation_settings(values | context, state))
        context.update(NOA_OPENSHELL_STATE_DIRECTORY=str(state),
                       NOA_OPENSHELL_OTLP_HTTP_ENDPOINT='http://host.openshell.internal:19318')
        sys.path.insert(0, str(demo / 'verification'))
        from openshell_identity import SERVICES
        projection = {f'compose:{context["COMPOSE_PROJECT_NAME"]}/service:{alias}':
                      f'compose:{context["COMPOSE_PROJECT_NAME"]}/service:{service}'
                      for service, alias in SERVICES.items()}
        projection[f'compose:{context["COMPOSE_PROJECT_NAME"]}/service:noa'] = ''
        context['RUNTIME_IDENTITY_PROJECTION'] = json.dumps(projection, sort_keys=True)
    if require_identity:
        sys.path.insert(0, str(repo / 'demos/docker-compose/noa/verification'))
        if adapter == 'openshell':
            from openshell_identity import OpenShellIdentity
            OpenShellIdentity(identity, context['COMPOSE_PROJECT_NAME'],
                              receipt=context['RUNTIME_IDENTITY_RECEIPT'] or None)
        else:
            from deployment_identity import load_deployment_identity
            load_deployment_identity(adapter, identity, project=context['COMPOSE_PROJECT_NAME'])
    if preview:
        return context
    directory.mkdir(parents=True, exist_ok=True)
    if 'JOURNAL_TLS_DIRECTORY' in context:
        for name in ('server', 'client'):
            (Path(context['JOURNAL_TLS_DIRECTORY']) / name).mkdir(parents=True, exist_ok=True)
    # Compose and our literal reader both treat single-quoted dotenv values as
    # data. Neither command substitutions nor provider secrets are evaluated.
    # Preserve owner comments and all unrelated bytes, especially secrets.
    # Replace complete assignments, including a previously quoted multiline
    # context value; do not accumulate shadowed definitions at every invocation.
    lines, retained, index = owner.read_bytes().decode().splitlines(keepends=True), [], 0
    assignment = re.compile(r'^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*[=:](.*)$')
    while index < len(lines):
        start = index
        match = assignment.match(lines[index].strip())
        index += 1
        if match and match[2].lstrip().startswith(('"', "'")):
            raw, cursor = match[2].lstrip(), 1
            quote = raw[0]
            while True:
                if cursor >= len(raw):
                    raw, cursor = lines[index].rstrip('\n'), 0
                    index += 1
                    continue
                char = raw[cursor]
                cursor += 1
                if char == quote:
                    break
                if char == '\\' and cursor < len(raw) and (raw[cursor] == quote or quote == '"' and raw[cursor] in 'nrt\\"'):
                    cursor += 1
        if not match or match[1] not in context:
            retained.extend(lines[start:index])
    encoded = ''.join(retained)
    if encoded and not encoded.endswith(('\n', '\r')):
        encoded += '\n'
    encoded += ''.join(key + "='" + value.replace("'", "\\'") + "'\n" for key, value in context.items())
    descriptor, pending = tempfile.mkstemp(prefix='.' + owner.name + '.', dir=owner.parent)
    try:
        with os.fdopen(descriptor, 'w') as output:
            os.fchmod(output.fileno(), 0o600)
            output.write(encoded)
            output.flush()
            os.fsync(output.fileno())
        os.replace(pending, owner)
    finally:
        if os.path.exists(pending):
            os.unlink(pending)
    return context


_IMAGE_KEYS = ('MEDIATION_CORE_IMAGE', 'FRONTEND_IMAGE', 'SIDECAR_IMAGE', 'TRACEPARENT_WASM_IMAGE',
               'SHADI_VERIFIER_IMAGE', 'SHADI_HOST_IMAGE', 'SLIM_MCP_HOST_IMAGE', 'OPERATOR_IMAGE',
               'OPERATOR_DOCKER_IMAGE', 'MCP_GUARD_IMAGE', 'OPENSHELL_MIDDLEWARE_IMAGE')


def execution_environment(owner, cf, context, inherited=None):
    """Build a child environment from literal source policy and nonsecret context."""
    inherited = dict(os.environ if inherited is None else inherited)
    environment = dict(inherited)
    policy = load([Path(cf) / '.env', owner])
    referenced = set(policy) | set(context)
    files = context['COMPOSE_FILE'].split(os.pathsep)
    files.append(str(Path(context['DEMO_PROXY_ROOT']) / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'))
    for name in files:
        source = Path(name)
        if source.is_file():
            referenced.update(re.findall(r'\$\{([A-Za-z_][A-Za-z0-9_]*)', source.read_text()))
    for key in referenced:
        environment.pop(key, None)
    environment.update(policy)
    environment.update(context)
    # The launcher resolves these from the same owner file after discarding
    # inherited image exports. Preserve those acquired/qualified references.
    environment.update({key: inherited[key] for key in _IMAGE_KEYS if key in inherited})
    return environment


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for key in ('owner', 'repo', 'cf', 'adapter'):
        parser.add_argument('--' + key, required=True)
    parser.add_argument('--images')
    parser.add_argument('--identity')
    parser.add_argument('--preview', action='store_true')
    parser.add_argument('--require-identity', action='store_true')
    parser.add_argument('--exec', dest='command', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    try:
        options = vars(args)
        command = options.pop('command')
        if command:
            options['preview'] = True
        context = configure(**options)
        if command:
            os.execvpe(command[0], command, execution_environment(args.owner, args.cf, context))
        elif args.preview:
            print(json.dumps(context))
    except (OSError, ValueError) as error:
        parser.exit(2, str(error) + '\n')


if __name__ == '__main__':
    main()
