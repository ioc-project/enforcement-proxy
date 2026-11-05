#!/usr/bin/env python3
"""NOA orchestration; automatic setup owns OpenShell sandboxes, routes and bindings."""
import argparse
import copy
import json
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'demos/docker-compose/noa'
sys.path.insert(0, str(ROOT / 'scripts/lib'))
sys.path.insert(0, str(DEMO / 'openshell'))
sys.path.insert(0, str(ROOT / 'scripts/demos'))
from check_cf_contract import violations as cf_contract_violations
from literal_dotenv import load as load_environment
from setup import Installation, PINS, installation_settings, store

SERVICES = {'noa': 'noa-moderator', 'noa-schedule-agent': 'noa-schedule-agent',
            'noa-itinerary-agent': 'noa-itinerary-agent', 'noa-concierge-agent': 'noa-concierge-agent',
            'noa-mcp': 'noa-mcp'}
PROJECT = 'ioc-noa-openshell'
CF_PROJECT = 'ioc-noa-openshell-cf'
RECIPE = ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'


def validate_platform(value, env):
    contract = json.loads((DEMO / 'cf-contract.json').read_text())
    contract['listens']['ioc-scale-cf-demo-ce'] = [18000, 18001]
    problems = cf_contract_violations(contract, value)
    ce = value.get('services', {}).get('ioc-scale-cf-demo-ce', {})
    repository = ce.get('image', '').split('@', 1)[0].rsplit(':', 1)[0]
    if not repository.endswith('/ioc-scale-cf-demo-ce/demo-ce'):
        problems.append('ioc-scale-cf-demo-ce must select the current Go demo-ce image, not legacy Python ce-demo')
    settings = ce.get('environment', {})
    if settings.get('ADVERTISED_GRPC_ADDRESS') != 'ioc-scale-cf-demo-ce:18001':
        problems.append('Go Demo CE must advertise ioc-scale-cf-demo-ce:18001')
    target = settings.get('CE_CONFIG_FILE')
    expected = str(Path(env['DEMO_CE_CONFIG_FILE']).resolve())
    mounts = [mount for mount in ce.get('volumes', []) if mount.get('target') == target]
    if not target or len(mounts) != 1 or mounts[0].get('type') != 'bind' or \
            mounts[0].get('source') != expected or not mounts[0].get('read_only'):
        problems.append('Go Demo CE must mount the selected NOA content config read-only at CE_CONFIG_FILE')
    if problems:
        raise ValueError('CF contract mismatch before startup: ' + '; '.join(problems) +
                         '. Select the current CF deployment checkout; no deployment was changed.')


def identities(mas_id):
    if not isinstance(mas_id, str) or not mas_id.strip():
        raise ValueError('A canonical MAS ID is required')
    return {'workspace': 'default', 'mas_id': mas_id, 'workloads': [
        {'workload_ref': f'compose:{PROJECT}/service:{service}',
         **({'kind': 'mcp_server', 'mcp_server_id': identity} if service == 'noa-mcp'
            else {'kind': 'agent', 'agent_id': identity})}
        for service, identity in SERVICES.items()],
        'external_destinations': [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': 'noa-llm'}]}


def isolate_platform(value):
    """Keep CF service DNS; never reuse its global Docker names, storage or host ports."""
    result = copy.deepcopy(value)
    result['name'] = CF_PROJECT
    ports = {'ioc-scale-cf-mgmt-svc': 19000, 'ioc-scale-cf-mgmt-plane-ui': 19001, 'oxp-api': 19081}
    for name, service in result['services'].items():
        service.pop('container_name', None)
        original = service.pop('ports', [])
        if name in ports:
            if not original:
                raise ValueError('CF contract lost published port for ' + name)
            selected = dict(original[0])
            selected.update(published=str(ports[name]), host_ip='127.0.0.1')
            service['ports'] = [selected]
        if name == 'otel-collector':
            service['ports'] = [{'target': 4318, 'published': '19318', 'host_ip': '0.0.0.0', 'protocol': 'tcp'}]
    for category in ('networks', 'volumes'):
        for name, resource in result.get(category, {}).items():
            if resource.get('external'):
                raise ValueError('Isolated NOA CF refuses external ' + category)
            resource['name'] = CF_PROJECT + '_' + name
    return result


def installation(owner, state, cf, demo_env):
    return owner | {'RUNTIME_ADAPTER': 'openshell', 'RUNTIME_IDENTITY_FILE': str(state / 'identities.yaml'),
        'COMPOSE_PROJECT_NAME': PROJECT, 'COMPOSE_FILE': str(DEMO / 'compose/compose.openshell.yaml'),
        'COMPOSE_ENV_FILES': ','.join(str(path) for path in (cf / '.env', demo_env)),
        # CF's amd64 default must not constrain the native shared runtime images.
        'DOCKER_DEFAULT_PLATFORM': '',
        'DEMO_ROOT': str(DEMO), 'NOA_OPENSHELL_STATE_DIRECTORY': str(state),
        'NOA_OPENSHELL_UID': str(os.getuid()), 'NOA_OPENSHELL_GID': str(os.getgid()),
        'NOA_OPENSHELL_OTLP_HTTP_ENDPOINT': 'http://host.openshell.internal:19318'}


def resolve_images(env):
    script = '''set -euo pipefail
source "$1"
ENFORCEMENT_ENV_FILES=(/dev/null); ENFORCEMENT_LOCAL_ENV_FILES=(/dev/null)
enforcement_resolve_images "${DEMO_IMAGES:-local}"
OPERATOR_DOCKER_IMAGE="$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-scaling-enforcement-proxy-operator-docker)"
export OPERATOR_DOCKER_IMAGE
"$2" -c 'import os,json; print(json.dumps({key:os.environ[key] for key in ("MEDIATION_CORE_IMAGE","OPENSHELL_MIDDLEWARE_IMAGE","OPERATOR_DOCKER_IMAGE","FRONTEND_IMAGE")}))'
'''
    result = subprocess.run(['bash', '-c', script, 'noa-images', str(ROOT / 'scripts/lib/enforcement-images.sh'), sys.executable],
                            env=env, check=True, capture_output=True, text=True)
    return json.loads(result.stdout)


def switch_from_legacy(env, run, cf):
    contract = json.loads((DEMO / 'cf-contract.json').read_text())
    for adapter, service in (('envoy', 'enforcement-envoy'), ('shadi', 'enforcement-shadi-verifier')):
        ids = run(['docker', 'ps', '-aq', '--filter', f'label=com.docker.compose.project={contract["project"]}',
                   '--filter', f'label=com.docker.compose.service={service}'], capture_output=True, text=True).stdout.splitlines()
        if not ids:
            continue
        actual = json.loads(run(['docker', 'inspect', *ids], capture_output=True, text=True).stdout)
        for container in actual:
            labels = container['Config']['Labels']
            files = labels.get('com.docker.compose.project.config_files', '').split(',')
            if str(DEMO / f'compose/compose.{adapter}.yaml') not in files or \
                    Path(labels.get('com.docker.compose.project.working_dir', '/')).resolve() != cf:
                raise ValueError('Refusing to switch an unrelated legacy deployment')
        run(['bash', ROOT / 'scripts/demos/demo.sh', 'noa', 'down', adapter, 'docker'])


def retire_ui(run):
    ids = run(['docker', 'ps', '-aq', '--filter', f'label=com.docker.compose.project={PROJECT}',
               '--filter', 'label=com.docker.compose.service=demo-noa-ui'], capture_output=True, text=True).stdout.splitlines()
    if not ids:
        return
    actual = json.loads(run(['docker', 'inspect', *ids], capture_output=True, text=True).stdout)
    for container in actual:
        files = container['Config']['Labels'].get('com.docker.compose.project.config_files', '').split(',')
        if str(DEMO / 'compose/compose.openshell.yaml') not in files:
            raise ValueError('Refusing to stop an unrelated UI deployment')
    run(['docker', 'container', 'rm', '--force', *ids])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('up', 'verify', 'down', 'doctor', 'config', 'status'))
    args = parser.parse_args()
    cf = Path(os.getenv('DEMO_CFN_DEPLOYMENT_ROOT', ROOT.parent / 'ioc-scale-cf-deployment')).resolve()
    demo_env = Path(os.getenv('DEMO_ENV_FILE', DEMO / '.env')).resolve()
    state = Path(os.getenv('NOA_OPENSHELL_STATE_DIRECTORY', DEMO / '.local/openshell')).resolve()
    runtime_env = state / 'installation.env'
    env = load_environment([cf / '.env', demo_env]) | dict(os.environ)
    env.update(DEMO_ROOT=str(DEMO), NOA_OPENSHELL_STATE_DIRECTORY=str(state),
        DEMO_CE_CONFIG_FILE=env.get('DEMO_CONTENT_CONFIG', str(DEMO / 'config/config.json')),
        DEMO_CE_NAME='noa-demo-ce', COMPOSE_PROFILES='demo-ce',
        DEMO_MGMT_URL=env.get('DEMO_MGMT_URL', 'http://127.0.0.1:19000'),
        NOA_DEMO_BASE_URL=env.get('NOA_DEMO_BASE_URL', 'http://127.0.0.1:' + env.get('NOA_UI_PORT', '18190')),
        DEMO_AUDIT_BASE_URL=env.get('DEMO_AUDIT_BASE_URL', 'http://127.0.0.1:18182'))
    command_timeout = int(env.get('DEMO_COMMAND_TIMEOUT', '300'))
    pull_timeout = int(env.get('DEMO_PULL_TIMEOUT', '180'))
    wait_timeout = int(env.get('DEMO_WAIT_TIMEOUT', '180'))
    if min(command_timeout, pull_timeout, wait_timeout) <= 0:
        raise ValueError('Demo command, pull and wait timeouts must be positive seconds')

    def run(command, **kwargs):
        default_timeout = pull_timeout if list(command[:2]) == ['docker', 'pull'] else command_timeout
        kwargs.setdefault('timeout', default_timeout)
        return subprocess.run([str(item) for item in command], cwd=ROOT, env=kwargs.pop('env', env), check=True, **kwargs)

    def platform(*command, **kwargs):
        if command and command[0] == 'up' and '--wait' in command:
            command = (command[0], '--wait-timeout', str(wait_timeout), *command[1:])
        return run(['docker', 'compose', '-p', CF_PROJECT, '-f', state / 'cf.compose.json', *command], **kwargs)

    def application(*command, bootstrap=False):
        files = ['-f', DEMO / 'compose/compose.openshell.yaml', '-f', RECIPE]
        if bootstrap:
            files += ['-f', state / 'bootstrap.compose.json']
        if command and command[0] == 'up':
            command = (command[0], '--pull', 'never', *command[1:])
            if '--wait' in command:
                command = (command[0], '--wait-timeout', str(wait_timeout), *command[1:])
        return run(['docker', 'compose', '-p', PROJECT, '--profile', 'openshell',
                    '--env-file', cf / '.env', '--env-file', demo_env, '--env-file', runtime_env,
                    *files, *command], env={key: value for key, value in env.items() if key != 'DOCKER_DEFAULT_PLATFORM'})

    def controller(action):
        # The protected runtime file owns application Compose inputs, not the
        # separate controller container's Compose invocation.
        return subprocess.run(['bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), action],
            cwd=ROOT, check=True, timeout=command_timeout,
            env={key: value for key, value in env.items()
                 if key != 'DOCKER_DEFAULT_PLATFORM' and not key.startswith('COMPOSE_')} |
                {'RUNTIME_ENV': str(runtime_env), 'DEV_BUILD': 'false'})

    if args.action in ('down', 'status'):
        if not runtime_env.is_file():
            raise ValueError('No recorded OpenShell NOA installation; refusing unscoped cleanup/inspection')
        if args.action == 'down':
            retire_ui(run)
        controller(args.action)
        if args.action == 'down':
            Installation(state, env, {}).down()
        return
    if args.action == 'verify':
        if not runtime_env.is_file():
            raise ValueError('Run OpenShell NOA up before verification')
        # Resolve only this isolated CF stack; never use global legacy container names.
        for key, service in (('OXP_CLICKHOUSE_CONTAINER', 'clickhouse-server'), ('DEMO_CFN_CONTAINER', 'ioc-scale-cfn-svc')):
            env[key] = platform('ps', '-q', service, capture_output=True, text=True).stdout.strip()
            if not env[key] or '\n' in env[key]:
                raise ValueError('Missing unique isolated CF service: ' + service)
        run([sys.executable, DEMO / 'verification/verify_openshell.py'], timeout=int(env.get('DEMO_VERIFY_TIMEOUT', '1800')))
        return

    if env.get('DEMO_BOOTSTRAP', 'yes') != 'yes':
        raise ValueError('OpenShell NOA supports bootstrap=yes only; Envoy/SHADi onboarding is unchanged')
    if not demo_env.is_file() or not (cf / '.env').is_file():
        raise ValueError('Configure the CF and NOA .env files before OpenShell setup')
    overrides = ['-f', env['DEMO_COMPOSE_OVERRIDE']] if env.get('DEMO_COMPOSE_OVERRIDE') else []
    rendered = run(['docker', 'compose', '-p', CF_PROJECT, '--project-directory', cf,
        '--env-file', cf / '.env', '--env-file', demo_env, '-f', cf / 'docker-compose.yml',
        '-f', DEMO / 'compose/compose.openshell-platform.yaml', *overrides,
        '--profile', '*', 'config', '--format', 'json'],
        capture_output=True, text=True)
    rendered_platform = json.loads(rendered.stdout)
    validate_platform(rendered_platform, env)
    platform_config = isolate_platform(rendered_platform)
    if args.action in ('doctor', 'config'):
        print('Isolated NOA CF/OXP render ready; gateway and native sandboxes are not live-qualified.')
        return
    images = resolve_images(env)
    env.update(images)
    # CF's published images may require amd64. The Go/CLI tools are multiarch
    # and should build natively instead of inheriting that unrelated setting.
    tool_environment = {key: value for key, value in env.items() if key != 'DOCKER_DEFAULT_PLATFORM'}
    if env.get('DEMO_IMAGES') == 'pull':
        for image in images.values():
            run(['docker', 'pull', image])
    elif env.get('DEMO_BUILD', 'true') == 'true':
        if not env.get('GITHUB_TOKEN'):
            raise ValueError('Local builds need GITHUB_TOKEN; use images=pull or build=false with prepared images')
        if '@' in images['FRONTEND_IMAGE']:
            raise ValueError('Cannot build a digest image; use images=pull or build=false')
        for key, dockerfile, target in (
            ('MEDIATION_CORE_IMAGE', 'Dockerfile.ioc-mediation-core', ''),
            ('OPENSHELL_MIDDLEWARE_IMAGE', 'Dockerfile.ioc-openshell-middleware', ''),
            ('OPERATOR_DOCKER_IMAGE', 'Dockerfile.ioc-operator', 'docker-runtime')):
            if '@' in images[key]:
                raise ValueError('Cannot build a digest image; use images=pull or build=false')
            command = ['docker', 'build', '--secret', 'id=github_token,env=GITHUB_TOKEN', '-t', images[key],
                       '-f', ROOT / 'deployments/docker' / dockerfile]
            run([*command, *(['--target', target] if target else []), ROOT], env=tool_environment,
                timeout=int(env.get('DEMO_BUILD_TIMEOUT', '1800')))
        run(['docker', 'build', '-t', images['FRONTEND_IMAGE'],
             '-f', ROOT / 'deployments/docker/Dockerfile.enforcement-proxy-frontend', ROOT / 'frontend'], env=tool_environment,
             timeout=int(env.get('DEMO_BUILD_TIMEOUT', '1800')))
    else:
        for image in images.values():
            run(['docker', 'image', 'inspect', image], stdout=subprocess.DEVNULL)
    for image in (PINS['gateway'], PINS['supervisor'], PINS['sandbox'], 'postgres:17-alpine'):
        run(['docker', 'pull', image])
    if env.get('DEMO_BUILD', 'true') == 'true':
        run(['docker', 'build', '--platform', env.get('DEMO_PLATFORM') or 'linux/amd64', '--target', 'openshell', '--build-arg',
            'MAS_IMAGE=' + env.get('DEMO_MAS_IMAGE', 'ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest'),
            '-t', env.get('NOA_OPENSHELL_MAS_IMAGE', 'ioc-noa-mas-openshell:dev'), DEMO / 'runtime'])
        run(['docker', 'build', '-t', 'ioc-noa-demo-ui:dev', DEMO / 'ui'], env=tool_environment)
    fixture = Installation(state, env, images)
    fixture.prepare()
    settings = installation(installation_settings(env, state) | images, state, cf, demo_env)
    for key in ('DEMO_PLATFORM', 'NOA_UI_PORT', 'NOA_OPENSHELL_MAS_IMAGE', 'LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR',
                'AUDIT_JOURNAL_QUEUE_CAPACITY', 'AUDIT_JOURNAL_RPC_TIMEOUT', 'MAX_MEDIATED_BODY_BYTES',
                'AUDIT_CAPTURE_MAX_BYTES', 'AUDIT_REDACT_PATTERNS'):
        if key in env:
            settings[key] = env[key]
    if not settings['DB_PASSWORD']:
        raise ValueError('Set DEMO_AUDIT_DB_PASSWORD in the existing NOA .env')
    if any("'" in str(value) or '\n' in str(value) or '\r' in str(value) for value in settings.values()):
        raise ValueError('Installation values cannot contain single quotes or newlines')
    store(runtime_env, ''.join(f"{key}='{value}'\n" for key, value in settings.items()))
    # Compose process variables take precedence over --env-file, including stale plaintext flags.
    env.update(settings)
    store(state / 'cf.compose.json', json.dumps(platform_config))
    (state / 'ce').mkdir(exist_ok=True, mode=0o755)
    switch_from_legacy(env, run, cf)
    platform('up', '-d', '--no-build', '--wait', 'ioc-scale-db')
    platform('exec', '-T', 'ioc-scale-db', 'sh', '-ec',
        'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT 1 FROM pg_database WHERE datname=\'cfn_audit\'" | '
        'grep -q 1 || psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "CREATE DATABASE cfn_audit"')
    platform('up', '-d', '--no-build', '--wait', 'ioc-scale-cf-demo-ce', 'oxp-api', 'otel-collector')
    platform('run', '--rm', '-T', 'oxp-clickhouse-init')
    platform('exec', '-T', 'clickhouse-server', 'sh', '-ec',
        'clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --multiquery',
        input=(DEMO / 'config/telemetry/otel-logs-compat.sql').read_text(), text=True)
    mas = run([sys.executable, DEMO / 'bootstrap/bootstrap.py', 'ensure', '--config', DEMO / 'config/bootstrap.json',
        '--mgmt', env['DEMO_MGMT_URL'], '--cfn-name', env.get('CFN_NAME', '')], capture_output=True, text=True).stdout.strip()
    store(state / 'ce/mas-id', mas + '\n', mode=0o644)
    store(state / 'identities.yaml', json.dumps(identities(mas), indent=2) + '\n')
    platform('restart', 'ioc-scale-cfn-svc')
    platform('up', '-d', '--no-build', 'ioc-scale-cf-mgmt-plane-ui', 'norm', 'embedding', 'mce',
             'grouping', 'hierarchical-grouping', 'analysis', 'decision-block', 'stateful-eval')
    platform('up', '-d', '--no-build', 'oxp-rabbitmq-init')
    application('up', '-d', '--no-build', '--wait', 'mediation-core')
    application('up', '-d', '--no-build', '--wait', 'openshell-middleware', bootstrap=True)
    fixture.start_gateway()
    controller('up')
    application('up', '-d', '--no-build', '--no-deps', '--wait', 'frontend')
    application('up', '-d', '--no-build', '--no-deps', '--wait', 'demo-noa-ui')
    print('NOA OpenShell enrolled. UI: ' + env['NOA_DEMO_BASE_URL'])
    print('Startup is not real CF/OXP qualification. Run coordinated action=verify separately.')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, subprocess.CalledProcessError) as error:
        print(str(error) if isinstance(error, ValueError) else 'NOA OpenShell command failed; state retained.', file=sys.stderr)
        raise SystemExit(2)
    except subprocess.TimeoutExpired:
        print('NOA OpenShell command timed out; containers and all data volumes retained.', file=sys.stderr)
        raise SystemExit(2)
