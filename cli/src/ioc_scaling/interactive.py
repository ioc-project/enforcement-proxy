# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""TTY-only setup assistant; automation uses the same configuration through flags."""
import os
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
    value = dict(options)
    if not value.get('name'):
        value['name'] = ask_name()
    questions = (
        ('adapter', 'Which enforcement adapter?', [('envoy', 'Envoy'), ('shadi', 'SHADi'), ('openshell', 'OpenShell')]),
        ('infra', 'Where will it run?', [('docker-compose', 'Docker Compose'), ('kubernetes', 'Kubernetes (existing cluster or Minikube)')]),
        ('platform', 'CF / SCOPE platform', [('external', 'Use an existing platform'), ('managed', 'Deploy the platform')]),
        ('mas', 'Multi-agent system', [('existing', 'Use registered canonical identities'), ('register', 'Register a new MAS and its members')]),
        ('ce', 'Cognition Engine', [('none', 'Keep CE management external'), ('existing', 'Associate an existing CE'),
                                   ('managed', 'Deploy a CE image'), ('custom', 'Deploy a custom CE recipe')]),
    )
    for key, message, choices in questions:
        if not value.get(key):
            value[key] = choose(message, choices)
        if key == 'infra' and value[key] == 'kubernetes':
            if not value.get('cluster_provider'):
                value['cluster_provider'] = choose('Kubernetes environment', [('existing', 'Existing cluster'), ('minikube', 'Local Minikube profile')])
            if not value.get('context'):
                value['context'] = ask_context()
    return value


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
    label = 'IoC Scaling'
    print(('\033[1;36m' + label + '\033[0m') if use_color() else label)
    print('Configure your platform, MAS and enforcement adapter.\n')


def progress(step):
    label = step.get('operation', 'Run ' + step.get('argv', ['native operation'])[0])
    label = step.get('component', 'setup') + ': ' + label
    prefix = '\033[36m◇\033[0m ' if use_color(tty=sys.stderr.isatty()) else '◇ '
    print(prefix + label, file=sys.stderr, flush=True)
