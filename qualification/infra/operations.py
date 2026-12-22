# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import hashlib
import json
import re

import yaml

from ioc_proxy_cli.config import document, text
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.operations import compose_command, compose_names, kubectl
from ioc_proxy_cli.operations import environment as environment, execute as execute, literal_env as literal_env
from ioc_proxy_cli.state import write_private
from .resources import PLATFORM_CHART


def helm(config, action, *, component):
    kube = config.data['kubernetes']
    options = config.data[component]
    release = options.get('release', config.data['name'] + '-' + component)
    namespace = options.get('namespace', kube['namespace'])
    return ['helm', action, release, '--kube-context', text(kube.get('context'), 'kubernetes.context'), '--namespace', namespace]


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
    if component == 'platform':
        files = options.get('compose_files')
        files = [config.resolve(p) for p in files] if files else [config.state / 'platform/docker-compose.yml']
    else:
        files = [config.resolve(p) for p in options.get('compose_files', [])] if options['mode'] == 'custom' else [config.state / 'ce-compose.yaml']
    return compose_command(config, component, project, files)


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
