# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native commands and local preparation; previews never execute these functions."""
from datetime import datetime, timezone
import json
import hashlib
import os
from pathlib import Path
import re
import subprocess
import sys
import time

import yaml

from .config import document, text
from .errors import SetupError
from .identity import validate_identity, revision
from .resources import CHART, LAUNCHER, PROXY
from .state import save, write_private


def execute(argv, *, environment=None, input=None, timeout=240, cwd=None, include_stderr=False):
    try:
        result = subprocess.run(list(map(str, argv)), env=environment, input=input, text=True,
                                capture_output=True, timeout=timeout, cwd=cwd)
    except (OSError, subprocess.TimeoutExpired):
        raise SetupError('native command could not start or timed out: ' + Path(argv[0]).name, 'native_command') from None
    if result.returncode:
        # Match known native failures without exposing captured credentials or
        # application output. Unknown failures retain the sanitized fallback.
        diagnostic = (result.stderr or '').lower()
        hints = (
            ('native controller did not qualify the desired enrollment before timeout', 'runtime_not_ready',
             'The controller did not confirm Active within the enrollment wait window. Inspect status and the selected controller logs; reconciliation may still be running. Preserve the canonical identity and registration receipt, then retry the same installation after resolving readiness. Configure proxy.timeout (RUNTIME_WAIT_TIMEOUT or DEMO_WAIT_TIMEOUT for demos) when a longer startup window is required.'),
            ('bind source path does not exist', 'bind_source_unavailable',
             'The Docker daemon cannot access a required bind source. Verify the selected Docker context and its file sharing, and that generated inputs are regular readable files. Preserve the installation state and registration receipt when retrying; local file existence alone does not prove daemon visibility.'),
            ('password authentication failed for user', 'database_authentication_failed',
             'PostgreSQL rejected the configured credentials. Check that the selected database volume was initialized with the credentials from this installation. Preserve the volume when recovering access.'),
            ('pool overlaps', 'network_overlap',
             'Docker subnet overlaps an existing network. Inspect networks on the selected engine and configure a non-overlapping subnet.'),
            ('all predefined address pools have been fully subnetted', 'network_exhausted',
             'Docker address pools are exhausted. Inspect networks on the selected engine and retire only verified unused networks or configure additional address pools.'),
            ('port is already allocated', 'port_conflict',
             'A required host port is occupied. Inspect the selected deployment ports and choose an available port or stop its owning service.'),
            ('address already in use', 'port_conflict',
             'A required address or port is occupied. Inspect the selected deployment ports and the service holding the address.'),
            ('incorrect label com.docker.compose', 'resource_conflict',
             'An existing Docker resource has missing or incompatible Compose ownership labels. Inspect its labels and use the original project or a distinct resource name. Declare an external network only when its existing ownership and intended sharing have been verified; do not delete shared networks.'),
        )
        for marker, code, message in hints:
            if marker in diagnostic:
                raise SetupError(message, code)
        raise SetupError('native command failed: ' + Path(argv[0]).name + ' (exit ' + str(result.returncode) + ')', 'native_command')
    return result.stdout + (result.stderr or '') if include_stderr else result.stdout


def literal_env(path):
    # Use the same literal parser as the installation controller. It never sources shell code.
    import importlib.util
    spec = importlib.util.spec_from_file_location('_ioc_literal_dotenv', PROXY / 'scripts/lib/literal_dotenv.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.load([path])


def environment():
    result = dict(os.environ)
    result['PYTHON'] = sys.executable
    result['PATH'] = str(Path(sys.executable).parent) + os.pathsep + result.get('PATH', os.defpath)
    return result


def docker_engine_id(config):
    value = execute(['docker', 'info', '--format', '{{.ID}}'], environment=environment(),
                    timeout=15, cwd=config.root).strip()
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9:-]{0,255}', value):
        raise SetupError('Docker did not return an authoritative engine identity')
    return value


def proxy_environment(config):
    if config.inline_environment is not None:
        return dict(config.inline_environment)
    return literal_env(config.resolve(config.data['proxy']['env_file']))


def runtime_environment(config):
    values = proxy_environment(config)
    if config.inline_members is not None and config.data['mas']['mode'] == 'existing':
        identity = validate_identity(config, config.identity_document())
        write_private(config.identity_path, yaml.safe_dump(identity))
    values.update(RUNTIME_ADAPTER=config.data['adapter'], RUNTIME_IDENTITY_FILE=str(config.identity_path),
                  RUNTIME_STATE_DIRECTORY=str(config.state / 'runtime'), RUNTIME_IMAGES=config.data['proxy'].get('images', 'pull'))
    values['CF_ENFORCEMENT_ADDRESS'] = text(config.data['platform'].get('cf_address'), 'platform.cf_address')
    files = [str(config.resolve(p)) for p in config.data['proxy'].get('compose_files', [])]
    if not files:
        raise SetupError('proxy.compose_files must select the native application')
    values.update(COMPOSE_FILE=os.pathsep.join(files), COMPOSE_PROJECT_NAME=config.data['proxy'].get('project', config.data['name']))
    values['RUNTIME_INSTALLATION_ID'] = config.data['name']
    encoded = ''.join(k + "='" + str(v).replace("'", "\\'") + "'\n" for k, v in values.items())
    write_private(config.state / 'runtime.env', encoded)
    return values


def kubectl(config, *args, namespace=None):
    kube = config.data.get('kubernetes', {})
    context = text(kube.get('context'), 'kubernetes.context')
    result = ['kubectl', '--context', context]
    if namespace:
        result += ['--namespace', namespace]
    return result + list(map(str, args))


def helm(config, action):
    kube = config.data['kubernetes']
    release = kube.get('release', config.data['name'] + '-proxy')
    namespace = kube.get('operator_namespace', config.data['name'] + '-system')
    return ['helm', action, release, '--kube-context', text(kube.get('context'), 'kubernetes.context'), '--namespace', namespace]


def proxy_values(config, identity, *, retire=False):
    if config.inline_members is not None and config.data['adapter'] == 'openshell':
        from .openshell import helm_values
        value = helm_values(config)
    else:
        value = document(config.resolve(config.data['proxy']['values_file']))
    if config.data['adapter'] == 'openshell':
        value.setdefault('openshell', {})['enabled'] = True
    value.setdefault('operator', {})
    operator = value['operator']
    operator.update(enabled=True, installationID=config.data['name'], workloadNamespaces=[config.data['kubernetes']['namespace']])
    entries = operator.setdefault('identities', {})
    key = identity_source(config)
    if set(entries) - {key}:
        raise SetupError('proxy values contain identity sources outside this installation')
    entry = entries.setdefault(key, {})
    supplied = dict(identity, workloads=[]) if retire else identity
    entry.update(namespace=config.data['kubernetes']['namespace'], adapter=config.data['adapter'], identity=json.dumps(supplied, sort_keys=True))
    operator.setdefault('runtime', {})['CF_ENFORCEMENT_ADDRESS'] = text(config.data['platform'].get('cf_address'), 'platform.cf_address')
    write_private(config.state / 'proxy-values.yaml', yaml.safe_dump(value))
    return value


def compose(config):
    options = config.data['proxy']
    project = options.get('project', config.data['name'])
    # Compose stamps its project and service on the built image. Sandboxes
    # inherit those labels and must never look like unconfined originals.
    if config.data['adapter'] == 'openshell':
        project += '-build'
    files = [config.resolve(p) for p in options['compose_files']]
    return compose_command(config, 'proxy', project, files)


def compose_command(config, component, project, files):
    options = config.data[component]
    if not files:
        raise SetupError(component + '.compose_files is required')
    result = ['docker', 'compose', '--project-name', project]
    if options.get('project_directory'):
        result += ['--project-directory', str(config.resolve(options['project_directory']))]
    if 'env_files' in options and options.get('env_file'):
        raise SetupError('select either env_file or ordered env_files for ' + component)
    env_files = options.get('env_files', [options['env_file']] if options.get('env_file') else [])
    if not isinstance(env_files, list):
        raise SetupError(component + '.env_files must be an array')
    for path in env_files:
        result += ['--env-file', str(config.resolve(path))]
    if 'profiles' in options:
        for profile in compose_names(options['profiles'], component + '.profiles'):
            result += ['--profile', profile]
    for path in files:
        result += ['-f', str(path)]
    return result


def compose_ingress(config, operation):
    """Only retire explicit trusted ingress containers created by this installation."""
    proxy = config.data['proxy']
    receipt = config.state / 'ingress.json'
    prior = document(receipt) if receipt.exists() else {}
    directory = config.resolve(proxy['compose_files'][0]).parent
    current = {}
    for service in proxy['ingress']:
        args = ['docker', 'container', 'ls', '--all', '--no-trunc', '--format', '{{.ID}}']
        for label, value in [('project', proxy['project']), ('service', service), ('oneoff', 'False')]:
            args += ['--filter', 'label=com.docker.compose.' + label + '=' + value]
        ids = execute(args, timeout=15, cwd=config.root).split()
        if not ids:
            if operation == 'record-ingress':
                raise SetupError('trusted ingress was not started', 'ownership_conflict')
            continue
        if len(ids) != 1 or not re.fullmatch('[0-9a-f]{64}', ids[0]):
            raise SetupError('ambiguous trusted ingress ownership', 'ownership_conflict')
        owner = execute(['docker', 'inspect', '--format',
                         '{{index .Config.Labels "com.docker.compose.project.working_dir"}}', ids[0]],
                        timeout=15, cwd=config.root).strip()
        if owner != str(directory) or (operation != 'record-ingress' and prior.get(service) != ids[0]):
            raise SetupError('trusted ingress belongs to another installation', 'ownership_conflict')
        current[service] = ids[0]
    if operation == 'record-ingress':
        save(receipt, current)
    elif operation == 'stop-ingress' and current:
        execute(['docker', 'container', 'stop', *current.values()], timeout=60, cwd=config.root)


def compose_names(values, field):
    if (not isinstance(values, list) or not values or
            any(not isinstance(value, str) or not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.-]*', value) for value in values) or
            len(set(values)) != len(values)):
        raise SetupError(field + ' must be a nonempty array of distinct exact Compose names')
    return values


def identity_source(config):
    return config.data.get('kubernetes', {}).get('identity_source', config.data['name'] + '-identities')


def proxy_steps(config, *, retire=False, staged=False):
    if config.data['infra'] == 'docker-compose':
        return [{'operation': 'prepare-runtime', 'component': 'proxy'}] * (not retire) + [
            {'argv': ['bash', str(LAUNCHER), 'down' if retire else 'up'], 'component': 'proxy', 'runtime': True}]
    if retire:
        return [{'operation': 'retire-source', 'component': 'proxy'}] + (
            [] if staged else [{'operation': 'wait-retired', 'component': 'proxy'}])
    chart = str(CHART)
    flags = ['--install', '--wait', '--create-namespace']
    flags += ['--timeout', str(config.proxy_timeout) + 's']
    if 'server_side' in config.data['proxy']:
        flags += ['--server-side=' + str(config.data['proxy']['server_side']).lower()]
    return [{'operation': 'prepare-kubernetes', 'component': 'proxy'},
            {'argv': helm(config, 'upgrade') + [chart, *flags, '-f', str(config.state / 'proxy-values.yaml')], 'component': 'proxy'},
            {'operation': 'record-applied-identity', 'component': 'proxy'}] + (
            [] if staged else [{'operation': 'wait-active', 'component': 'proxy'}])


def proxy_upgrade_args(argv, environment, cwd):
    """Helm 4 SSA conflicts with the guarded identity patch made by down."""
    if any(arg.startswith('--server-side=') for arg in argv):
        return argv
    version = execute(['helm', 'version', '--template', '{{.Version}}'],
                      environment=environment, cwd=cwd, timeout=15).strip()
    match = re.match(r'^v?(\d+)\.', version)
    if not match:
        raise SetupError('cannot determine Helm version')
    return [*argv, '--server-side=false'] if int(match.group(1)) >= 4 else argv


def retire_source(config, source=None):
    """Condition retirement on the exact source the application owner observed."""
    kube = config.data['kubernetes']
    namespace = kube.get('operator_namespace', config.data['name'] + '-system')
    name = identity_source(config)
    if source is None:
        source = json.loads(execute(kubectl(config, 'get', 'configmap/' + name, '-o', 'json', namespace=namespace)))
    selected_path = config.state / 'selected-identity.json'
    pending_path = config.state / 'pending-identity.json'
    applied = document(selected_path) if selected_path.is_file() else None
    pending = document(pending_path) if pending_path.is_file() else None
    # An already-empty source cannot by itself prove which pending workloads ran.
    intent_path = config.state / 'pending-retirement.json'
    intent = document(intent_path) if intent_path.is_file() else None
    try:
        metadata, data = source['metadata'], source['data']
        annotations = metadata.get('annotations', {})
        if (metadata['name'] != name or metadata['namespace'] != namespace or
                not isinstance(metadata['uid'], str) or not metadata['uid'] or
                not isinstance(metadata['resourceVersion'], str) or not metadata['resourceVersion'] or metadata.get('deletionTimestamp') or
                annotations.get('meta.helm.sh/release-name') != kube.get('release', config.data['name'] + '-proxy') or
                annotations.get('meta.helm.sh/release-namespace') != namespace or
                metadata.get('labels', {}).get('app.kubernetes.io/managed-by') != 'Helm' or
                data.get('namespace') != kube['namespace'] or data.get('adapter') != config.data['adapter']):
            raise ValueError()
        live = yaml.safe_load(data['identity.yaml'])
        pending_intent = {'uid': metadata['uid'], 'identity': pending}
        if pending is not None and (live == pending or
                (intent == pending_intent and live == dict(pending, workloads=[]))):
            selected = pending
        elif applied is not None and live in (applied, dict(applied, workloads=[])):
            selected = applied
        else:
            raise ValueError()
        retired = dict(selected, workloads=[])
    except (ValueError, KeyError, TypeError, AttributeError, yaml.YAMLError):
        raise SetupError('retirement source differs from the exact owned canonical identity', 'ownership_conflict') from None
    edits = [{'op': 'test', 'path': '/metadata/uid', 'value': metadata['uid']},
             {'op': 'test', 'path': '/metadata/resourceVersion', 'value': metadata['resourceVersion']},
             {'op': 'test', 'path': '/data', 'value': data},
             {'op': 'replace', 'path': '/data/identity.yaml', 'value': json.dumps(retired, sort_keys=True)}]
    if pending is not None and selected == pending:
        save(intent_path, pending_intent)
    execute(kubectl(config, 'patch', 'configmap/' + name, '--type=json', '-p', json.dumps(edits), namespace=namespace))
    if pending_path.exists():
        save(selected_path, selected)
        pending_path.unlink()
        intent_path.unlink(missing_ok=True)
    return {'operation': 'retire-source', 'completed': True}


def binding_snapshot(config, *, allow_missing=False):
    kube = config.data['kubernetes']
    flags = ['--ignore-not-found'] if allow_missing else []
    raw = execute(kubectl(config, 'get', 'configmap/' + identity_source(config), '-o', 'json', *flags,
                          namespace=kube.get('operator_namespace', config.data['name'] + '-system')))
    if allow_missing and not raw.strip():
        return None, []
    source = json.loads(raw)
    uid = source['metadata']['uid']
    rows = json.loads(execute(kubectl(config, 'get', 'mediationbindings', '-o', 'json', namespace=kube['namespace'])))['items']
    return source, [row for row in rows if row['spec'].get('masUID') == uid]


def bindings(config):
    return binding_snapshot(config)[1]


def readiness(config, source, rows, desired, *, retire=False):
    try:
        if not isinstance(source, dict) or not isinstance(rows, list):
            return False
        observed = yaml.safe_load(source['data']['identity.yaml'])
        expected = dict(desired, workloads=[]) if retire else desired
        if source['data']['adapter'] != config.data['adapter'] or revision(observed) != revision(expected):
            return False
        openshell = config.data['adapter'] == 'openshell'
        if openshell:
            namespace = config.data['kubernetes']['namespace']
            source_name = identity_source(config)
            if (source['metadata'].get('name') != source_name or not source['metadata'].get('uid') or
                source['metadata'].get('deletionTimestamp') or source['data'].get('namespace') != namespace):
                return False
            name = 'ioc-openshell-' + hashlib.sha256((config.data['name'] + '|' + namespace + '|' + source_name).encode()).hexdigest()[:18]
            # Native OpenShell has one binding for the whole source topology.
            native_rows = []
            for row in rows:
                meta, spec = row['metadata'], row['spec']
                if meta.get('name') != name and meta.get('annotations', {}).get('ioc.cisco.com/openshell-source') != 'true':
                    status = row.get('status', {})
                    if (spec.get('masUID') != source['metadata']['uid'] or status.get('phase') != 'Retired' or
                        status.get('runtimeGate', {}).get('revoked') is not True):
                        return False
                    continue
                if (meta.get('name') != name or meta.get('namespace') != namespace or not meta.get('uid') or
                    meta.get('deletionTimestamp') or meta.get('labels', {}).get('ioc.cisco.com/binding') != name or
                    meta.get('annotations', {}).get('ioc.cisco.com/identity-source') != source_name or
                    meta.get('annotations', {}).get('ioc.cisco.com/openshell-source') != 'true' or
                    spec.get('masName') != source_name or spec.get('workloadName') != source_name or
                    spec.get('masUID') != source['metadata']['uid'] or spec.get('deploymentUID') != source['metadata']['uid']):
                    return False
                native_rows.append(row)
            if len(native_rows) != 1:
                return False
            rows = native_rows
        if retire:
            if openshell:
                row = rows[0]
                status, gate = row['status'], row['status']['runtimeGate']
                generation = row['metadata'].get('generation')
                # Phase/gate revocation happens before native deletion completes.
                # The controller publishes these conditions only after cleanup.
                return (type(generation) is int and generation > 0 and status.get('observedGeneration') == generation and
                        status.get('phase') == 'Retired' and gate.get('revoked') is True and gate.get('pods') == {} and
                        all(any(c.get('type') == kind and c.get('status') == 'False' and
                                c.get('reason') == 'OpenShellNativeResourcesRetired' and c.get('observedGeneration') == generation
                                for c in status.get('conditions', [])) for kind in ('Qualified', 'ProxyReady')))
            return all(r.get('status', {}).get('phase') == 'Retired' and r.get('status', {}).get('runtimeGate', {}).get('revoked', True) for r in rows)
        workload_names = {m['workload_ref'].split('/', 1)[1].split(':', 1)[1] for m in desired['workloads']}
        expected_names = workload_names
        if config.data['adapter'] == 'openshell':
            expected_names = {identity_source(config)}
        live = [r for r in rows if r.get('status', {}).get('phase') != 'Retired']
        if len(live) != len(expected_names) or {r['spec'].get('workloadName') for r in live} != expected_names:
            return False
        desired_revision = revision(desired)
        for row in live:
            spec, status = row['spec'], row.get('status', {})
            gate = status.get('runtimeGate', {})
            expiry = datetime.fromisoformat(gate.get('expires_at', '1970-01-01T00:00:00+00:00').replace('Z', '+00:00'))
            generation = spec.get('configurationHash')
            if openshell:
                meta = row['metadata']
                pods = gate.get('pods')
                if (not isinstance(generation, str) or not re.fullmatch(r'[a-f0-9]{64}', generation) or
                    type(meta.get('generation')) is not int or meta['generation'] <= 0 or
                    type(gate.get('revision')) is not int or gate['revision'] <= 0 or
                    gate.get('epoch') != config.data['name'] + ':' + meta['uid'] or
                    not isinstance(pods, dict) or len(pods) != 1 or
                    any(not isinstance(uid, str) or not uid or not isinstance(slots, list) or not slots or
                        any(not isinstance(slot, str) or not slot for slot in slots) for uid, slots in pods.items()) or
                    not any(c.get('type') == 'Qualified' and c.get('status') == 'True' and
                            c.get('observedGeneration') == meta['generation'] for c in status.get('conditions', []))):
                    return False
                slots = next(iter(pods.values()))
                allowed_slots = {name + '-' + str(ordinal) for name in workload_names for ordinal in range(64)}
                if (len(set(slots)) != len(slots) or not set(slots) <= allowed_slots or
                    any(name + '-0' not in slots for name in workload_names)):
                    return False
            if (spec.get('masID') != desired['mas_id'] or spec.get('identityRevision') != desired_revision or
                spec.get('masUID') != source['metadata']['uid'] or
                status.get('observedGeneration') != row['metadata'].get('generation') or
                not any(c.get('type') == 'Qualified' and c.get('status') == 'True' for c in status.get('conditions', [])) or
                status.get('phase') != 'Active' or gate.get('revoked') is not False or expiry <= datetime.now(timezone.utc) or
                not generation or gate.get('generation') != generation or
                status.get('desiredGeneration') != generation or status.get('appliedGeneration') != generation):
                return False
        return True
    except (AttributeError, IndexError, KeyError, ValueError, TypeError, yaml.YAMLError):
        return False


def wait_bindings(config, *, retire=False):
    deadline = time.monotonic() + config.proxy_timeout
    desired = document(config.state / 'selected-identity.json')
    while True:
        source, rows = binding_snapshot(config)
        if readiness(config, source, rows, desired, retire=retire):
            return {'bindings': len(rows), 'phase': 'Retired' if retire else 'Active'}
        if time.monotonic() >= deadline:
            raise SetupError('timed out waiting for owned runtime bindings to qualify' if not retire else 'timed out waiting for owned binding retirement', 'runtime_not_ready')
        time.sleep(1)
