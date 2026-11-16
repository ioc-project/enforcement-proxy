# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public command-line interface; stdout is one JSON envelope in JSON mode."""
import argparse
import json
import sys

from . import __version__
from .config import ADAPTERS, INFRASTRUCTURES, Config, initialize
from .errors import SetupError


class Parser(argparse.ArgumentParser):
    def error(self, message):
        raise SetupError(message, 'arguments')


def parser():
    common = argparse.ArgumentParser(add_help=False)
    common.add_argument('--config', default=argparse.SUPPRESS, help='Installation YAML (default: setup.yaml)')
    common.add_argument('--json', action='store_true', default=argparse.SUPPRESS, help='Emit a JSON success/error envelope')
    common.add_argument('--non-interactive', action='store_true', default=argparse.SUPPRESS, help='Never prompt; require explicit choices')
    common.add_argument('--no-color', action='store_true', default=argparse.SUPPRESS, help='Disable terminal colors')
    result = Parser(prog='ioc-scaling', parents=[common], description='Install IoC Scaling components around a MAS.')
    result.add_argument('--version', action='version', version=__version__)
    commands = result.add_subparsers(dest='command', required=True, parser_class=Parser)
    init = commands.add_parser('init', parents=[common], help='Write starter installation configuration')
    init.add_argument('--profile', help='Use a ready application integration or generic inputs')
    init.add_argument('--source', help='Repository containing the native application recipes')
    init.add_argument('--env-file', help='Import native application environment without modifying it')
    init.add_argument('--platform-env', help='Import existing CF/OXP environment')
    init.add_argument('--identity-file', help='Use existing complete canonical identities')
    init.add_argument('--images', choices=('local', 'pull'), default='pull')
    init.add_argument('--no-build', dest='build', action='store_false', help='Reuse already built application images')
    init.add_argument('--adapter', choices=ADAPTERS)
    init.add_argument('--infra', choices=INFRASTRUCTURES)
    init.add_argument('--name')
    init.add_argument('--platform', choices=('external', 'managed'))
    init.add_argument('--mas', choices=('existing', 'register'))
    init.add_argument('--ce', choices=('none', 'existing', 'demo', 'custom'))
    init.add_argument('--cluster-provider', choices=('existing', 'minikube'), default=argparse.SUPPRESS)
    init.add_argument('--context', default=argparse.SUPPRESS, help='Explicit Kubernetes context or Minikube profile')
    for command, help_text in {
        'build': 'Acquire selected images and build native application integration',
        'verify': 'Run the selected application enforcement campaign',
        'config': 'Validate and describe the selected installation',
        'doctor': 'Check local prerequisites and required inputs',
        'plan': 'Preview native operations without changes or API calls',
        'up': 'Deploy selected managed dependencies and install the proxy',
        'down': 'Retire this proxy and managed CE; retain platform and data',
        'register': 'Register canonical MAS members once, with recovery receipt',
        'bind-workspace': 'Bind an unbound default workspace to the explicitly selected CFN',
        'associate-ce': 'Associate the selected online CE with the exact MAS',
        'ce-up': 'Start only the configured managed CE',
        'platform-up': 'Start only the configured managed platform',
        'platform-stop': 'Stop only the configured managed platform',
        'status': 'Inspect this installation', 'logs': 'Read bounded component logs',
        'images': 'List explicit proxy image selections',
        'port-forward': 'Forward an explicit Kubernetes service to loopback',
        'request': 'Read a management API path using configured authentication',
    }.items():
        sub = commands.add_parser(command, parents=[common], help=help_text)
        sub.add_argument('--dry-run', action='store_true', help='Preview without writes, API calls or image acquisition')
        if command == 'plan':
            sub.add_argument('--action', dest='plan_action', default='up', choices=('up', 'down', 'register', 'bind-workspace', 'associate-ce', 'ce-up', 'platform-up', 'platform-stop', 'build', 'verify'))
        if command in ('register', 'up'):
            sub.add_argument('--recover-mas-id', help='Exact MAS ID from an ambiguous owned creation')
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
        config_path = options.pop('config', 'setup.yaml')
        options.pop('json', None)
        non_interactive = options.pop('non_interactive', False)
        no_color = options.pop('no_color', False)
        command = options.pop('command')
        if command == 'init':
            if sys.stdin.isatty() and sys.stdout.isatty() and not json_mode and not non_interactive:
                from .interactive import banner, wizard
                import os
                if no_color:
                    os.environ['NO_COLOR'] = '1'
                banner()
                options = wizard(options)
            else:
                if not options.get('adapter') or not options.get('infra'):
                    raise SetupError('--adapter and --infra are required without an interactive terminal', 'arguments')
                defaults = {'name': 'noa', 'platform': 'managed', 'mas': 'existing' if options.get('identity_file') else 'register', 'ce': 'demo'} if options.get('profile') == 'noa' else {'name': 'scaling', 'platform': 'external', 'mas': 'existing', 'ce': 'none'}
                if options.get('profile') not in (None, 'generic', 'noa'):
                    defaults = {}
                for key, default in defaults.items():
                    if not options.get(key):
                        options[key] = default
            if options.get('profile') == 'noa':
                from .profiles import initialize_profile
                data = initialize_profile(config_path, **options)
            elif options.get('profile') not in (None, 'generic'):
                from .application_profile import initialize_application
                data = initialize_application(config_path, **options)
            else:
                for key in ('profile', 'source', 'env_file', 'platform_env', 'identity_file', 'images', 'build'):
                    if key in ('source', 'env_file', 'platform_env', 'identity_file') and options.get(key):
                        raise SetupError('--' + key.replace('_', '-') + ' requires an application profile', 'arguments')
                    options.pop(key, None)
                data = initialize(config_path, **options)
        else:
            config = Config.load(config_path)
            if command == 'config':
                data = {'config': str(config.path), 'name': config.data['name'],
                        'adapter': config.data['adapter'], 'infra': config.data['infra'],
                        'platform': config.data['platform']['mode'], 'mas': config.data['mas']['mode'],
                        'ce': config.data['ce']['mode']}
            else:
                from .api import Setup
                from .interactive import progress
                if no_color:
                    import os
                    os.environ['NO_COLOR'] = '1'
                engine = Setup
                if config.data.get('application'):
                    from .profiles import ProfileSetup
                    engine = ProfileSetup
                data = engine(config, progress=progress if sys.stderr.isatty() and not json_mode else None).run(command, **options)
        if json_mode:
            print(json.dumps({'ok': True, 'data': data}, sort_keys=True))
        elif command == 'init':
            from .interactive import initialized
            initialized(data)
        elif isinstance(data, str):
            print(data)
        else:
            print(json.dumps(data, indent=2, sort_keys=True))
        return 0
    except SetupError as error:
        if json_mode:
            print(json.dumps({'ok': False, 'error': {'code': error.code, 'message': str(error)}}))
        else:
            print('ioc-scaling: ' + str(error), file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        return 130
    except (OSError, ValueError, KeyError, TypeError) as error:
        # YAML and subprocess contents can include secrets; expose only the category.
        if json_mode:
            print(json.dumps({'ok': False, 'error': {'code': 'operation_failed', 'message': type(error).__name__ + ': operation failed; inspect configuration and component health'}}))
        else:
            print('ioc-scaling: operation failed; inspect configuration and component health', file=sys.stderr)
        return 1
