# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public command-line interface; stdout is one JSON envelope in JSON mode."""
import argparse
import json
import sys
from pathlib import Path

from . import __version__
from .config import ADAPTERS, INFRASTRUCTURES, Config, initialize
from .errors import SetupError
from .api import PLAN_ACTIONS


class Parser(argparse.ArgumentParser):
    def error(self, message):
        raise SetupError(message, 'arguments')


def parser():
    common = argparse.ArgumentParser(add_help=False)
    common.add_argument('--config', '-f', default=argparse.SUPPRESS, help='Installation YAML (default: setup.yaml, or ioc.yaml when setup.yaml is absent)')
    common.add_argument('--json', action='store_true', default=argparse.SUPPRESS, help='Emit a JSON success/error envelope')
    common.add_argument('--non-interactive', action='store_true', default=argparse.SUPPRESS, help='Never prompt; require explicit choices')
    common.add_argument('--no-color', action='store_true', default=argparse.SUPPRESS, help='Disable terminal colors')
    result = Parser(prog='ioc-proxy-cli', parents=[common], description='Set up a MAS with IoC Enforcement Proxy.')
    result.add_argument('--version', action='version', version=__version__)
    commands = result.add_subparsers(dest='command', required=True, parser_class=Parser)
    app = commands.add_parser('app', parents=[common], help='Run a named operation of an installed application launcher')
    app.add_argument('operation', help='Application operation, for example verify')
    init = commands.add_parser('init', parents=[common], help='Write starter installation configuration')
    init.add_argument('--profile', help='Optional declarative file selecting the MAS native deployment inputs')
    init.add_argument('--env-file', help='Import native application environment without modifying it')
    init.add_argument('--platform-env', help='Import existing CF/SCOPE environment')
    init.add_argument('--identity-file', help='Use existing complete canonical identities')
    init.add_argument('--registration-file', help='Canonical MAS/member registration input')
    inputs = init.add_mutually_exclusive_group()
    inputs.add_argument('--compose-file', dest='compose_files', action='append', help='Native MAS Compose file (repeatable)')
    inputs.add_argument('--compose-dir', help='Discover a new MAS from Compose files in this directory (implies --discover)')
    inputs.add_argument('--manifest-file', dest='manifest_files', action='append',
                         help='Rendered Kubernetes YAML or JSON file (repeatable, implies --discover)')
    inputs.add_argument('--manifest-dir', help='Discover Kubernetes manifests in this directory (implies --discover)')
    init.add_argument('--namespace', help='Select the workload namespace for Kubernetes discovery')
    init.add_argument('--agent-deployment', dest='agent_deployments', action='append',
                      help='Include an additional Kubernetes agent Deployment by name (repeatable)')
    init.add_argument('--discover', action='store_true', help='Infer a new MAS registration from Compose or rendered Kubernetes inputs')
    init.add_argument('--cf-address', help='External CF enforcement host:port for the proxy')
    init.add_argument('--project', help='Exact native Compose project')
    init.add_argument('--values-file', help='Native proxy installation values for Kubernetes')
    init.add_argument('--images', choices=('local', 'pull'))
    init.add_argument('--adapter', choices=ADAPTERS)
    init.add_argument('--infra', choices=INFRASTRUCTURES)
    init.add_argument('--name')
    init.add_argument('--platform', choices=('external', 'managed'))
    init.add_argument('--mas', choices=('existing', 'register'))
    init.add_argument('--ce', choices=('none', 'existing', 'managed', 'custom'))
    init.add_argument('--cluster-provider', choices=('existing', 'minikube'), default=argparse.SUPPRESS)
    init.add_argument('--context', default=argparse.SUPPRESS, help='Explicit Kubernetes context or Minikube profile')
    for command, help_text in {
        'config': 'Validate and describe the selected installation',
        'doctor': 'Check local prerequisites and required inputs',
        'compatibility': 'Inspect MAS integration without starting services or contacting CF or a cluster',
        'qualification': 'Snapshot, record or inspect local live-campaign evidence; never runs a campaign',
        'plan': 'Preview native operations without changes or API calls',
        'run': 'Launch the configured Python application against an active local gateway',
        'up': 'Deploy selected managed dependencies and install the proxy',
        'enroll': 'Install Kubernetes proxy bindings before owner-managed application activation',
        'retire': 'Request Kubernetes binding retirement before owner-managed workload drain',
        'apply-platform': 'Apply an owner-supplied Kubernetes chart before owner-managed readiness checks',
        'down': 'Retire this proxy and managed CE; retain platform and data',
        'proxy-up': 'Enroll only the proxy using existing canonical identities',
        'proxy-down': 'Retire only the selected proxy installation',
        'register': 'Register canonical MAS members once, with recovery receipt',
        'bind-workspace': 'Bind an unbound default workspace to the explicitly selected CFN',
        'associate-ce': 'Associate the selected online CE with the exact MAS',
        'ce-up': 'Start only the configured managed CE',
        'platform-up': 'Start only the configured managed platform',
        'platform-stop': 'Stop only the configured managed platform',
        'platform-restart': 'Restart only explicitly selected owned Compose platform services',
        'status': 'Inspect this installation', 'logs': 'Read bounded component logs',
        'images': 'List explicit proxy image selections',
        'port-forward': 'Forward an explicit Kubernetes service to loopback',
        'request': 'Read a management API path using configured authentication',
    }.items():
        sub = commands.add_parser(command, parents=[common], help=help_text)
        if command == 'doctor':
            sub.add_argument('--live', action='store_true',
                             help='Check identities, listeners and TCP connectivity from installed Python gateways')
        if command == 'qualification':
            sub.add_argument('qualification_action', nargs='?', default='status', choices=('status', 'snapshot', 'record'))
            sub.add_argument('--scope-file', help='Explicit campaign scope, versions and additional input files')
            sub.add_argument('--evidence-file', help='Completed campaign report referencing a prior local snapshot')
        if command == 'compatibility':
            sub.add_argument('--input-file', dest='input_files', action='append', help='Rendered Compose JSON or Kubernetes YAML (repeatable for Kubernetes)')
        if command == 'plan' or command in PLAN_ACTIONS:
            sub.add_argument('--dry-run', action='store_true', help='Preview without writes, API calls or image acquisition')
        if command == 'plan':
            sub.add_argument('--action', dest='plan_action', default='up', choices=PLAN_ACTIONS)
        if command in ('register', 'up'):
            sub.add_argument('--recover-mas-id', help='Exact MAS ID from an ambiguous owned creation')
        if command in ('retire', 'down', 'proxy-down'):
            sub.add_argument('--expected-source-file', help='Exact previously observed Kubernetes identity ConfigMap JSON')
        if command in ('logs', 'port-forward'):
            sub.add_argument('--component', choices=('proxy', 'ce', 'platform'), default='proxy')
            sub.add_argument('--service', help='Exact service/deployment in the selected scope')
        if command == 'logs':
            sub.add_argument('--tail', type=int, default=100)
        if command == 'port-forward':
            sub.add_argument('--local-port', type=int)
            sub.add_argument('--remote-port', type=int)
        if command == 'request':
            sub.add_argument('path', help='Absolute management API path, starting /api/')
    return result


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    json_mode = '--json' in argv
    try:
        args = parser().parse_args(argv)
        options = vars(args)
        config_path = options.pop('config', None)
        if config_path is None:
            config_path = 'setup.yaml'
            if options['command'] != 'init' and not Path(config_path).exists() and Path('ioc.yaml').is_file():
                config_path = 'ioc.yaml'
        options.pop('json', None)
        non_interactive = options.pop('non_interactive', False)
        no_color = options.pop('no_color', False)
        command = options.pop('command')
        if command == 'init':
            interactive = sys.stdin.isatty() and sys.stdout.isatty() and not json_mode and not non_interactive
            if options['manifest_dir'] is not None or options['manifest_files']:
                if options.get('infra') == 'docker-compose':
                    raise SetupError('manifest inputs require Kubernetes', 'arguments')
                options.update(infra='kubernetes', discover=True)
            if (options['namespace'] is not None or options['agent_deployments']) and not (
                    options['discover'] and options.get('infra') == 'kubernetes'):
                raise SetupError('--namespace and --agent-deployment require Kubernetes discovery', 'arguments')
            if options['compose_dir'] is not None:
                options['discover'] = True
            if options['discover']:
                from .discovery import can_discover
                if not can_discover(options):
                    raise SetupError('--discover requires a new registration with matching native inputs and no profile or explicit mappings', 'arguments')
                options.update(infra=options.get('infra') or 'docker-compose', mas='register')
            if options['cf_address'] and options['profile']:
                raise SetupError('set the CF address in the application profile', 'arguments')
            if interactive:
                from .interactive import banner, wizard
                import os
                if no_color:
                    os.environ['NO_COLOR'] = '1'
                banner()
                options = wizard(options)
            else:
                if options['discover'] and not options.get('adapter'):
                    raise SetupError('--adapter is required for non-interactive discovery', 'arguments')
                if not options.get('adapter') or not options.get('infra'):
                    raise SetupError('--adapter and --infra are required without an interactive terminal', 'arguments')
            profile = options.pop('profile', None)
            if profile:
                from .application_profile import initialize_application
                data = initialize_application(config_path, profile=profile, **options)
            else:
                defaults = {'name': 'scaling', 'platform': 'external',
                            'mas': 'register' if options.get('registration_file') else 'existing',
                            'ce': 'none', 'images': 'pull'}
                for key, default in defaults.items():
                    if not options.get(key):
                        options[key] = default
                if interactive and options.get('discover'):
                    from .interactive import confirm_discovery, select_compose_files, select_namespace
                    options['confirm'] = confirm_discovery
                    if options['infra'] == 'docker-compose':
                        options['select_files'] = select_compose_files
                    else:
                        options['select_namespace'] = select_namespace
                data = initialize(config_path, **options)
        else:
            config = Config.load(config_path)
            if command == 'app' and not config.launcher:
                raise SetupError('app requires runtime.lifecycle: application', 'arguments')
            if command == 'config' and config.launcher:
                from .application import describe
                data = {'config': str(config.path), **describe(config)}
            elif command == 'config':
                data = {'config': str(config.path), 'name': config.data['name'],
                        'adapter': config.data['adapter'],
                        'infra': config.data['proxy'].get('target', {}).get('type', config.data['infra'])
                        if config.data['infra'] == 'python' else config.data['infra'],
                        'platform': config.data['platform']['mode'], 'mas': config.data['mas']['mode'],
                        'ce': config.data['ce']['mode']}
            else:
                from .api import Setup
                from .interactive import progress
                if no_color:
                    import os
                    os.environ['NO_COLOR'] = '1'
                if command == 'run' and json_mode:
                    raise SetupError('run inherits application output and requires non-JSON mode', 'arguments')
                data = Setup(config, progress=progress if sys.stderr.isatty() and not json_mode else None).run(command, **options)
        if command == 'run':
            return data
        if json_mode:
            print(json.dumps({'ok': True, 'data': data}, sort_keys=True))
        elif command == 'init':
            from .interactive import initialized, show_discovery
            if not interactive and 'discovery' in data:
                show_discovery(data['discovery'])
            initialized(data)
        elif isinstance(data, str):
            print(data)
        else:
            print(json.dumps(data, indent=2, sort_keys=True))
        if command == 'doctor' and options.get('live') and not data['ready']:
            return 2
        return 2 if command == 'compatibility' and data['status'] == 'blocked' else 0
    except SetupError as error:
        if json_mode:
            print(json.dumps({'ok': False, 'error': {'code': error.code, 'message': str(error)}}))
        else:
            print('ioc-proxy-cli: ' + str(error), file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        return 130
    except (OSError, ValueError, KeyError, TypeError) as error:
        # YAML and subprocess contents can include secrets; expose only the category.
        if json_mode:
            print(json.dumps({'ok': False, 'error': {'code': 'operation_failed', 'message': type(error).__name__ + ': operation failed; inspect configuration and component health'}}))
        else:
            print('ioc-proxy-cli: operation failed; inspect configuration and component health', file=sys.stderr)
        return 1
