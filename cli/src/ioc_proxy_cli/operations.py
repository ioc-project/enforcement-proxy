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
from .resources import CHART, LAUNCHER, PLATFORM_CHART, PROXY, materialize_platform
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


def helm(config, action, *, component='proxy'):
    kube = config.data['kubernetes']
    if component == 'proxy':
        release = kube.get('release', config.data['name'] + '-proxy')
        namespace = kube.get('operator_namespace', config.data['name'] + '-system')
    else:
        options = config.data[component]
        release = options.get('release', config.data['name'] + '-' + component)
        namespace = options.get('namespace', kube['namespace'])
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


def ce_policy(config, identity):
    policy = document(config.resolve(config.data['ce']['policy_file']))
    receipt = config.state / 'registration.json'
    ids = document(receipt).get('ids', {}) if receipt.exists() else config.data['ce'].get('identity_aliases', {})
    def render(value):
        if isinstance(value, str) and value.startswith('@identity:'):
            key = value[len('@identity:'):]
            if key not in ids:
                raise SetupError('CE policy references an unknown identity alias')
            return ids[key]
        if isinstance(value, dict):
            return {k: render(v) for k, v in value.items()}
        if isinstance(value, list):
            return [render(v) for v in value]
        return value
    write_private(config.state / 'ce-policy.json', json.dumps(render(policy), indent=2) + '\n')
    write_private(config.state / 'mas-id', identity['mas_id'] + '\n')


def prepare_ce(config, identity):
    ce = config.data['ce']
    if ce['mode'] != 'managed':
        return
    if config.managed_compose:
        from .managed_compose import prepare_template
        prepare_template(config)
        return
    ce_policy(config, identity)
    digest = hashlib.sha256((config.state / 'ce-policy.json').read_bytes() + b'\0' + identity['mas_id'].encode()).hexdigest()
    platform = config.data['platform']
    image = text(ce.get('image'), 'ce.image')
    address, health = text(ce.get('address'), 'ce.address'), text(ce.get('health_url'), 'ce.health_url')
    cfn_url = ce.get('cfn_url') or ('http://ioc-scale-cfn-svc:9002' if platform['mode'] == 'managed' else platform.get('cfn_url'))
    scope_url = ce.get('oxp_url') or ('http://ioc-analytics-api:8000' if platform['mode'] == 'managed' else platform.get('oxp_url'))
    env = {'CFN_URL': text(cfn_url, 'CE CFN endpoint'), 'SCOPE_API_URL': text(scope_url, 'CE SCOPE endpoint'),
           'CE_NAME': config.data['name'] + '-ce', 'CE_TYPE': ce.get('type', 'CASA'),
           'CE_CONFIG_FILE': '/etc/ce/config.json', 'CE_MAS_FILE': '/state/mas-id',
           'ADVERTISED_GRPC_ADDRESS': address, 'ADVERTISED_HEALTH_URL': health, 'LOG_FORMAT': 'console'}
    overrides = ce.get('environment', {})
    env.update(overrides)
    # Images before CF #179 read only the legacy name.
    if 'OXP_API_URL' in overrides and 'SCOPE_API_URL' not in overrides:
        env['SCOPE_API_URL'] = overrides['OXP_API_URL']
    env['OXP_API_URL'] = env['SCOPE_API_URL']
    if config.data['infra'] == 'docker-compose':
        service = ce.get('service', config.data['name'] + '-ce')
        value = {'services': {service: {'image': image, 'environment': env, 'restart': 'unless-stopped',
                 'labels': {'ioc.cisco.com/ce-input-digest': digest},
                 'ports': ce.get('ports', ['127.0.0.1:' + str(ce.get('http_port', 18000)) + ':18000']),
                 'volumes': [{'type': 'bind', 'source': str(config.state / 'ce-policy.json'), 'target': '/etc/ce/config.json', 'read_only': True, 'bind': {'create_host_path': False}},
                             {'type': 'bind', 'source': str(config.state / 'mas-id'), 'target': '/state/mas-id', 'read_only': True, 'bind': {'create_host_path': False}}],
                 'healthcheck': {'test': ['CMD', 'wget', '-q', '--spider', 'http://localhost:18000/readyz'], 'interval': '3s', 'timeout': '2s', 'retries': 40}}}}
        write_private(config.state / 'ce-compose.yaml', yaml.safe_dump(value))
    else:
        name, namespace = config.data['name'] + '-ce', config.data['ce'].get('namespace', config.data['kubernetes']['namespace'])
        labels = {'ioc.cisco.com/setup': config.data['name'], 'app': name}
        meta = {'name': name, 'namespace': namespace, 'labels': labels}
        pod = {'containers': [{'name': 'ce', 'image': image, 'env': [{'name': k, 'value': str(v)} for k, v in env.items()],
                'ports': [{'containerPort': 18000}, {'containerPort': 18001}],
                'readinessProbe': {'httpGet': {'path': '/readyz', 'port': 18000}},
                'volumeMounts': [{'name': 'config', 'mountPath': '/etc/ce', 'readOnly': True}, {'name': 'state', 'mountPath': '/state', 'readOnly': True}]}],
               'volumes': [{'name': 'config', 'configMap': {'name': name}}, {'name': 'state', 'configMap': {'name': name}}], 'automountServiceAccountToken': False}
        resources = [
            {'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': meta, 'data': {'config.json': (config.state / 'ce-policy.json').read_text(), 'mas-id': identity['mas_id']}},
            {'apiVersion': 'apps/v1', 'kind': 'Deployment', 'metadata': meta, 'spec': {'replicas': 1, 'selector': {'matchLabels': {'app': name}}, 'template': {'metadata': {'labels': labels, 'annotations': {'checksum/config': digest}}, 'spec': pod}}},
            {'apiVersion': 'v1', 'kind': 'Service', 'metadata': meta, 'spec': {'selector': {'app': name}, 'ports': [{'name': 'grpc', 'port': 18001}, {'name': 'http', 'port': 18000}]}},
        ]
        write_private(config.state / 'ce-kubernetes.yaml', yaml.safe_dump_all(resources))


def compose(config, component):
    options = config.data[component]
    project = options.get('project', config.data.get('proxy', {}).get('project', config.data['name']))
    if component == 'proxy':
        # Compose stamps its project and service on the built image. Sandboxes
        # inherit those labels and must never look like unconfined originals.
        if config.data['adapter'] == 'openshell':
            project += '-build'
        files = [config.resolve(p) for p in options['compose_files']]
    elif component == 'platform':
        files = options.get('compose_files')
        files = [config.resolve(p) for p in files] if files else [config.state / 'platform/docker-compose.yml']
    else:
        files = [config.resolve(p) for p in options.get('compose_files', [])] if options['mode'] == 'custom' else [config.state / 'ce-compose.yaml']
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


def retirement_targets(options, component):
    workloads = options.get('workloads')
    label = r'[a-z0-9](?:[-a-z0-9]*[a-z0-9])?'
    reference = rf'{label}(?:\.{label})*/{label}(?:\.{label})*'
    if (not isinstance(workloads, list) or not workloads or
            any(not isinstance(target, str) or not re.fullmatch(reference, target) for target in workloads)):
        raise SetupError(component + '.workloads must be a nonempty list of exact resource/name retirement targets')
    return workloads


def platform_stages(config):
    options = config.data['platform']
    allowed = set(compose_names(options.get('services'), 'platform.services'))
    stages = options['stages']
    if not isinstance(stages, list) or not stages:
        raise SetupError('platform.stages must be a nonempty array')
    result = []
    for stage in stages:
        if not isinstance(stage, dict) or set(stage) - {'action', 'services', 'wait', 'container_name'}:
            raise SetupError('platform stages accept action, services, wait and container_name')
        services = compose_names(stage.get('services'), 'platform stage services')
        action = stage.get('action')
        if not set(services) <= allowed or action not in ('up', 'run', 'restart'):
            raise SetupError('platform stage must select an up/run/restart action within platform.services')
        if type(stage.get('wait', False)) is not bool or 'wait' in stage and action != 'up':
            raise SetupError('platform stage wait must be a boolean for an up action')
        if action == 'run' and len(services) != 1:
            raise SetupError('a platform run stage must select exactly one job service')
        args = {'up': ['up', '-d', '--no-build'], 'run': ['run', '--rm', '-T', '--no-deps'],
                'restart': ['restart', '--no-deps']}[action]
        if 'container_name' in stage:
            if action != 'run':
                raise SetupError('platform stage container_name is only supported for run jobs')
            name = compose_names([stage['container_name']], 'platform stage container_name')[0]
            args += ['--name', name]
        if stage.get('wait'):
            args += ['--wait']
        result.append({'argv': compose(config, 'platform') + args + services, 'component': 'platform',
                       'platform_stage': {'action': action, 'services': services}})
    return result


def restart_platform_steps(config):
    options = config.data['platform']
    if config.data['infra'] != 'docker-compose' or options['mode'] != 'managed':
        raise SetupError('platform-restart requires a managed Docker Compose platform')
    services = compose_names(options.get('restart_services'), 'platform.restart_services')
    if not set(services) <= set(compose_names(options.get('services'), 'platform.services')):
        raise SetupError('platform.restart_services must belong to platform.services')
    return [{'argv': compose(config, 'platform') + ['restart', '--no-deps', *services], 'component': 'platform'},
            {'operation': 'wait-platform', 'component': 'platform'}]


def platform_value_paths(config):
    return [config.state / ('platform-input-' + str(index) + '.yaml')
            for index, _ in enumerate(config.data['platform'].get('values_files', []))]


def apply_platform_steps(config):
    options = config.data['platform']
    if config.data['infra'] != 'kubernetes' or options['mode'] != 'managed' or not options.get('chart'):
        raise SetupError('apply-platform requires an owner-supplied Kubernetes platform chart')
    files = options.get('values_files')
    if not isinstance(files, list) or not files or not config.resolve(options['chart']).is_dir():
        raise SetupError('apply-platform requires an existing chart and nonempty values_files')
    for path in files:
        document(config.resolve(path))
    argv = helm(config, 'upgrade', component='platform') + [str(config.resolve(options['chart'])), '--install', '--create-namespace']
    if 'server_side' in options:
        argv += ['--server-side=' + str(options['server_side']).lower()]
    for path in platform_value_paths(config):
        argv += ['-f', str(path)]
    return [{'operation': 'snapshot-platform-values', 'component': 'platform'},
            {'argv': argv, 'component': 'platform'},
            {'operation': 'record-platform-revision', 'component': 'platform'}]


def dependency_steps(config, component, *, stop=False):
    options = config.data[component]
    if (component == 'platform' and options['mode'] != 'managed') or (component == 'ce' and options['mode'] not in ('managed', 'custom')):
        raise SetupError(component + ' deployment is externally managed')
    steps = []
    if config.data['infra'] == 'docker-compose' and component == 'platform' and not stop and 'stages' in options:
        return ([{'operation': 'prepare-platform', 'component': 'platform'}] + platform_stages(config) +
                [{'operation': 'wait-platform', 'component': 'platform'}])
    if config.data['infra'] == 'docker-compose':
        if not stop:
            steps.append({'operation': 'prepare-' + component, 'component': component})
        argv = compose(config, component)
        if stop:
            argv += ['stop']
            if component == 'ce':
                argv += [options.get('service', config.data['name'] + '-ce')]
        else:
            # One-shot init services cannot satisfy --wait's running/healthy requirement.
            argv += ['up', '-d', '--no-build']
            if component == 'ce':
                argv += ['--wait', options.get('service', config.data['name'] + '-ce')]
        if component == 'platform' and 'services' in options:
            argv += compose_names(options['services'], 'platform.services')
        steps.append({'argv': argv, 'component': component})
    else:
        kube = config.data['kubernetes']
        namespace = options.get('namespace', kube['namespace'])
        if component == 'ce' and options['mode'] == 'managed':
            if not stop:
                steps.append({'operation': 'prepare-ce', 'component': 'ce'})
                steps.append({'argv': kubectl(config, 'apply', '-f', config.state / 'ce-kubernetes.yaml', namespace=namespace), 'component': 'ce'})
                steps.append({'argv': kubectl(config, 'rollout', 'status', 'deployment/' + config.data['name'] + '-ce', '--timeout=180s', namespace=namespace), 'component': 'ce'})
            else:
                steps.append({'argv': kubectl(config, 'scale', 'deployment/' + config.data['name'] + '-ce', '--replicas=0', namespace=namespace), 'component': 'ce'})
        elif options.get('chart'):
            workloads = retirement_targets(options, component)
            if stop:
                # A native chart defines data retention; scale only its explicitly selected workloads.
                steps.append({'argv': kubectl(config, 'scale', *workloads, '--replicas=0', namespace=namespace), 'component': component})
            else:
                argv = helm(config, 'upgrade', component=component) + [str(config.resolve(options['chart'])), '--install', '--wait', '--create-namespace']
                for path in options.get('values_files', []):
                    argv += ['-f', str(config.resolve(path))]
                steps.append({'argv': argv, 'component': component})
        elif options.get('manifests'):
            workloads = retirement_targets(options, component)
            if stop:
                argv = kubectl(config, 'scale', *workloads, '--replicas=0', namespace=namespace)
            else:
                argv = kubectl(config, 'apply', namespace=namespace)
                for path in options['manifests']:
                    argv += ['-f', str(config.resolve(path))]
            steps.append({'argv': argv, 'component': component})
        elif component == 'ce' and options.get('workloads'):
            workloads = retirement_targets(options, component)
            text(options.get('release'), 'ce.release')
            if any(target.split('/')[0] not in ('deployment', 'statefulset') for target in workloads):
                raise SetupError('existing CE workloads must select exact deployment or statefulset names')
            steps.append({'operation': 'verify-ce-workloads', 'component': 'ce'})
            if options.get('patches') and not stop:
                from .ce_patches import inputs
                inputs(config)
                steps.append({'operation': 'patch-ce-inputs', 'component': 'ce'})
            steps.append({'argv': kubectl(config, 'scale', *workloads,
                '--replicas=' + ('0' if stop else '1'), namespace=namespace), 'component': 'ce'})
            if not stop:
                for workload in workloads:
                    steps.append({'argv': kubectl(config, 'rollout', 'status', workload,
                        '--timeout=180s', namespace=namespace), 'component': 'ce'})
        elif component == 'platform':
            if stop:
                selector = ('app.kubernetes.io/instance=' + options.get('release', config.data['name'] + '-platform')
                            + ',app.kubernetes.io/part-of=ioc-platform')
                steps.append({'argv': kubectl(config, 'scale', 'deployment', '--selector', selector,
                                              '--replicas=0', namespace=namespace), 'component': component})
            else:
                steps.append({'operation': 'prepare-platform', 'component': component})
                steps.append({'argv': kubectl(config, 'apply', '-f', config.state / 'platform-namespace.yaml',
                                              namespace=namespace), 'component': component})
                steps.append({'operation': 'ensure-platform-credentials', 'component': component})
                argv = helm(config, 'upgrade', component='platform') + [str(PLATFORM_CHART), '--install', '--wait',
                        '--wait-for-jobs', '--timeout', str(options.get('timeout', 900)) + 's', '--create-namespace', '-f', str(config.state / 'platform-values.yaml')]
                for path in options.get('values_files', []):
                    argv += ['-f', str(config.resolve(path))]
                steps.append({'argv': argv, 'component': component})
        else:
            raise SetupError(component + ' Kubernetes deployment requires a native chart or manifests')
    if not stop and component == 'platform':
        steps.append({'operation': 'wait-platform', 'component': 'platform'})
    return steps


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
