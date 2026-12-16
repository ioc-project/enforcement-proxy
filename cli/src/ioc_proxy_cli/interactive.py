# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""TTY-only setup assistant; automation uses the same configuration through flags."""
import os
from pathlib import Path
import sys

from .errors import SetupError


def use_color(*, tty=None, environment=None):
    environment = os.environ if environment is None else environment
    return (sys.stdout.isatty() if tty is None else tty) and 'NO_COLOR' not in environment and environment.get('TERM') != 'dumb'


def _style():
    import questionary
    return questionary.Style([('qmark', 'fg:#5eead4 bold'), ('question', 'bold'),
                             ('pointer', 'fg:#5eead4 bold'), ('highlighted', 'fg:#5eead4 bold'),
                             ('answer', 'fg:#5eead4')]) if use_color() else questionary.Style([(key, '') for key in ('qmark', 'question', 'pointer', 'highlighted', 'answer', 'instruction', 'text', 'selected', 'separator')])


def choose(message, choices):
    import questionary
    result = questionary.select(message, choices=[questionary.Choice(label, value=value) for value, label in choices],
                                style=_style(), qmark='◇', pointer='❯').ask()
    if result is None:
        raise SetupError('setup cancelled; configuration was not written', 'cancelled')
    return result


def ask_name():
    import questionary
    result = questionary.text('Installation name', default='scaling', style=_style(), qmark='◇').ask()
    if result is None:
        raise SetupError('setup cancelled; configuration was not written', 'cancelled')
    return result


def ask_context():
    import questionary
    result = questionary.text('Explicit Kubernetes context / Minikube profile', style=_style(), qmark='◇').ask()
    if result is None:
        raise SetupError('setup cancelled; configuration was not written', 'cancelled')
    return result


def wizard(options):
    from .discovery import can_discover, candidates
    from .manifest_discovery import candidates as manifest_candidates
    value = dict(options)
    if not value.get('name'):
        value['name'] = ask_name()
    questions = (
        ('adapter', 'Which enforcement adapter?', [('envoy', 'Envoy'), ('openshell', 'OpenShell')]),
        ('infra', 'Where will it run?', [('docker-compose', 'Docker Compose'), ('kubernetes', 'Kubernetes (existing cluster or Minikube)')]),
        ('platform', 'CF / SCOPE platform', [('external', 'Use an existing platform'), ('managed', 'Deploy the platform')]),
        ('mas', 'Multi-agent system', [('existing', 'Use registered canonical identities'), ('register', 'Register a new MAS and its members')]),
        ('ce', 'Cognition Engine', [('none', 'Keep CE management external'), ('existing', 'Associate an existing CE'),
                                   ('managed', 'Deploy a CE image'), ('custom', 'Deploy a custom CE recipe')]),
    )
    for key, message, choices in questions:
        if key == 'mas' and not value.get('discover') and can_discover(value):
            if value['infra'] == 'kubernetes':
                if not value.get('mas') and manifest_candidates(Path.cwd()):
                    choices = [('discover', 'Inspect rendered Kubernetes manifests in this directory'), *choices]
            elif value.get('compose_files') or any(candidates(Path.cwd(), value['adapter'])[:2]):
                mode = choose('How should we configure the MAS?', [
                    ('discover', 'Inspect trusted Compose files and propose a new registration'),
                    ('manual', 'Configure manually or use existing identities')])
                if mode == 'discover':
                    value['mas'] = mode
        if not value.get(key):
            value[key] = choose(message, choices)
        if key == 'mas' and value[key] == 'discover':
            value.update(discover=True, mas='register')
        if key == 'infra' and value[key] == 'kubernetes':
            if not value.get('cluster_provider'):
                value['cluster_provider'] = choose('Kubernetes environment', [('existing', 'Existing cluster'), ('minikube', 'Local Minikube profile')])
            if not value.get('context'):
                value['context'] = ask_context()
    if value.get('discover') and value['platform'] == 'external' and not value.get('cf_address'):
        value['cf_address'] = ask_value('External CF enforcement address (host:port)')
    return value


def select_compose_files(root, files, reason):
    print('Compose directory ' + str(root))
    if reason:
        print(reason)
    else:
        print('  ' + ' → '.join(path.name for path in files))
        action = choose('Inspect these files in this order?', [
            ('use', 'Use detected files'), ('edit', 'Select files manually'), ('cancel', 'Cancel')])
        if action == 'use':
            return files
        if action == 'cancel':
            raise SetupError('setup cancelled; configuration was not written', 'cancelled')
    available = sorted(p for p in root.iterdir() if p.suffix in ('.yaml', '.yml') and p.is_file())
    if not available:
        raise SetupError('No YAML files found. Select inputs with --compose-file.', 'compose_discovery')
    selected = []
    while available:
        choices = [('done', 'Inspect selected files')] if selected else []
        choices.extend((path.name, path.name) for path in available)
        choices.append(('cancel', 'Cancel'))
        name = choose('Choose the next Compose file in merge order', choices)
        if name == 'cancel':
            raise SetupError('setup cancelled; configuration was not written', 'cancelled')
        if name == 'done':
            break
        selected.append(root / name)
        available.remove(root / name)
    return selected


def select_namespace(namespaces):
    # A namespace can itself be named "cancel".
    options = [(ns, ns) for ns in namespaces] + [(':cancel', 'Cancel')]
    selected = choose('Which Kubernetes namespace contains the MAS?', options)
    if selected == ':cancel':
        raise SetupError('setup cancelled; configuration was not written', 'cancelled')
    return selected


def show_discovery(preview):
    kube = 'namespace' in preview
    print('Kubernetes namespace ' + preview['namespace'] if kube else 'Compose project ' + preview['project'])
    for path in preview['manifest_files' if kube else 'compose_files']:
        print('  ' + path)
    for service, deployment in preview.get('services', {}).items():
        print('  Service ' + service + ' → Deployment ' + deployment)
    for agent, moderator in preview.get('ingress_agents', {}).items():
        print('  Ingress agent ' + agent + ' → moderator ' + moderator)
    if preview.get('unresolved_providers'):
        print('  Verify provider references: ' + ', '.join(preview['unresolved_providers']))
    for field, label in [('agents', 'Agents'), ('mcp_servers', 'MCP servers (streamable-http)'),
                         ('providers', 'Providers'), ('excluded', 'Excluded Deployments' if kube else 'Excluded services')]:
        if preview[field]:
            print('  ' + label + ': ' + ', '.join(preview[field]))
    for link in preview['connections']:
        print('  ' + link['source'] + ' → ' + link['destination'] + ' (' + link['protocol'].upper() + ')')


def confirm_discovery(preview):
    show_discovery(preview)
    if choose('Save this proposal locally?', [('save', 'Save setup and registration'), ('cancel', 'Cancel')]) != 'save':
        raise SetupError('setup cancelled; configuration was not written', 'cancelled')


def ask_value(message, *, default='', secret=False):
    import questionary
    question = questionary.password(message, style=_style(), qmark='◇') if secret else questionary.text(message, default=default, style=_style(), qmark='◇')
    result = question.ask()
    if result is None:
        raise SetupError('setup cancelled; configuration was not written', 'cancelled')
    if not result.strip():
        raise SetupError(message + ' is required')
    return result


def initialized(data):
    mark = '\033[32m◆\033[0m' if use_color() else '◆'
    print(mark + ' Configuration saved: ' + data['config'])
    if data.get('adapter'):
        print('  ' + data['adapter'] + ' · ' + data['infra'])
    if data.get('missing_inputs'):
        print('  Missing: ' + ', '.join(data['missing_inputs']))
    print('  ' + data['next'])


def banner():
    label = 'ioc-proxy-cli'
    print(('\033[1;36m' + label + '\033[0m') if use_color() else label)
    print('Configure your platform, MAS and enforcement adapter.\n')


def progress(step):
    label = step.get('operation', 'Run ' + step.get('argv', ['native operation'])[0])
    label = step.get('component', 'setup') + ': ' + label
    prefix = '\033[36m◇\033[0m ' if use_color(tty=sys.stderr.isatty()) else '◇ '
    print(prefix + label, file=sys.stderr, flush=True)
