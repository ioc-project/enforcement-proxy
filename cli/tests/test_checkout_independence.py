# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise installed runtime resources without contacting a Docker daemon."""
import json
import os
from pathlib import Path
import shlex
import sys
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.resources import PROXY


FAKE_TOOL = r'''
import json
import os
from pathlib import Path
import sys

import yaml

tool, *args = sys.argv[1:]
tool = Path(tool).name
root = Path(os.environ['IOC_CHECKOUT_TEST_ROOT'])
record = {'tool': tool, 'args': args,
          'DEV_BUILD': os.environ.get('DEV_BUILD'),
          'DEV_INFRA': os.environ.get('DEV_INFRA')}

if tool == 'docker' and args[0] == 'compose' and 'config' in args:
    files = [Path(args[i + 1]) for i, arg in enumerate(args) if arg == '-f']
    services = {}
    for path in files:
        # Parse the actual installed recipe instead of inventing its service.
        services.update(yaml.safe_load(path.read_text())['services'])
    record['read_files'] = [str(path) for path in files]
    response = {'name': 'travel', 'services': services}
elif tool == 'docker' and args[0] == 'compose' and 'up' in args:
    record['intentional_stop'] = True
    response = None
elif tool == 'docker' and args[:2] == ['image', 'inspect']:
    response = {'Id': 'sha256:' + 'a' * 64,
                'Config': {'Labels': {'ioc.cisco.com/operator-platform': 'docker'}}}
elif tool == 'docker' and args[:2] == ['volume', 'create']:
    labels = dict(args[i + 1].split('=', 1) for i, arg in enumerate(args) if arg == '--label')
    volume = {'Name': args[-1], 'Driver': 'local', 'Options': {}, 'Labels': labels,
              'Mountpoint': '/var/lib/docker/volumes/' + args[-1] + '/_data'}
    (root / 'volume.json').write_text(json.dumps(volume))
    response = args[-1]
elif tool == 'docker' and args[:2] == ['volume', 'inspect']:
    response = json.loads((root / 'volume.json').read_text())
elif tool == 'docker' and args[:2] == ['volume', 'ls']:
    response = ''
elif tool == 'docker' and args[:2] == ['context', 'show']:
    response = 'test-engine'
elif tool == 'docker' and args[0] == 'info':
    response = 'test-engine-id'
elif tool == 'docker' and args[0] == 'ps':
    response = ''
elif (tool == 'docker' and args[0] == 'run' and '-c' in args
      and 'socket_gid' in args[args.index('-c') + 1]):
    # The real volume initializer is passed to Docker, never executed here.
    response = {'socket_gid': 1234}
elif tool == 'docker' and args[0] == 'pull':
    response = args[-1]
else:
    record['unexpected'] = True
    response = None

with (root / 'commands.jsonl').open('a') as output:
    output.write(json.dumps(record) + '\n')
if record.get('intentional_stop'):
    sys.exit(73)
if record.get('unexpected'):
    sys.exit(97)
print(json.dumps(response) if isinstance(response, dict) else response)
'''


class CheckoutIndependenceTest(unittest.TestCase):
    def test_packaged_envoy_passes_response_settings_from_the_owner(self):
        recipe = PROXY / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'
        env = yaml.safe_load(recipe.read_text())['services']['envoy']['environment']
        for name, default in (('A2A_RESPONSE_ENABLED', 'false'),
                              ('A2A_RESPONSE_HOLD_TIMEOUT', '5s'),
                              ('A2A_RESPONSE_MAX_CONCURRENT', '32')):
            with self.subTest(name=name):
                self.assertEqual(env[name], '${' + name + ':-' + default + '}')

    def test_generic_up_uses_installed_resources_and_prebuilt_images(self):
        recipe = PROXY / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'
        self.assertTrue(recipe.is_file())
        for mode in ('local', 'pull'):
            with self.subTest(images=mode), tempfile.TemporaryDirectory() as directory:
                root = Path(directory).resolve()
                owner = root / 'owner'
                owner.mkdir()
                tools = root / 'tools'
                tools.mkdir()
                driver = tools / 'fake_tool.py'
                driver.write_text(FAKE_TOOL)
                wrapper = ('#!/bin/sh\nexec ' + shlex.quote(sys.executable) + ' '
                           + shlex.quote(str(driver)) + ' "$0" "$@"\n')
                for tool in ('docker', 'git', 'go', 'cargo'):
                    executable = tools / tool
                    executable.write_text(wrapper)
                    executable.chmod(0o700)
                (owner / 'compose.yaml').write_text(yaml.safe_dump({
                    'services': {'planner': {'image': 'registry.invalid/planner:qualified',
                                             'build': './owner-only-sources'}}}))
                (owner / 'runtime.env').write_text(
                    'CF_ENFORCEMENT_ALLOW_PLAINTEXT=false\n'
                    'MAX_MEDIATED_BODY_BYTES=1048576\n'
                    'AUDIT_CAPTURE_MAX_BYTES=65536\n'
                    'AUDIT_REDACT_PATTERNS=[]\n')
                (owner / 'identity.yaml').write_text(yaml.safe_dump({
                    'workspace': 'default', 'mas_id': 'mas-existing', 'workloads': [
                        {'workload_ref': 'compose:travel/service:planner',
                         'kind': 'agent', 'agent_id': 'agent-existing'}]}))
                config = Config(owner / 'setup.yaml', {
                    'schema_version': 1, 'name': 'travel', 'infra': 'docker-compose',
                    'adapter': 'envoy', 'platform': {'mode': 'external', 'cf_address': 'cfn:9003'},
                    'mas': {'mode': 'existing', 'identity_file': 'identity.yaml'},
                    'ce': {'mode': 'none'}, 'proxy': {'env_file': 'runtime.env',
                        'compose_files': ['compose.yaml'], 'project': 'travel', 'images': mode}})
                environment = {key: value for key, value in os.environ.items()
                               if not key.startswith(('DOCKER_', 'COMPOSE_', 'RUNTIME_'))
                               and key not in ('PYTHONPATH', 'GITHUB_TOKEN')}
                environment.update(PATH=str(tools) + os.pathsep + os.environ.get('PATH', os.defpath),
                                   IOC_CHECKOUT_TEST_ROOT=str(root),
                                   DEV_BUILD='true', DEV_INFRA='invalid')
                # This calls the real public lifecycle, shell launcher, capture,
                # image policy and native storage code. Only external tools are faked.
                with patch.dict(os.environ, environment, clear=True):
                    with self.assertRaises(SetupError) as failure:
                        Setup(config).up()
                self.assertEqual(failure.exception.code, 'native_command')
                commands = [json.loads(line) for line in (root / 'commands.jsonl').read_text().splitlines()]
                self.assertFalse(any(command.get('unexpected') for command in commands), commands)
                self.assertEqual({command['tool'] for command in commands}, {'docker'})
                self.assertFalse(any(command['args'][0] == 'build' for command in commands))
                self.assertEqual(commands[0]['args'], ['info', '--format', '{{.ID}}'])
                self.assertTrue(all(command['DEV_BUILD'] == 'false' and command['DEV_INFRA'] == 'docker'
                                    for command in commands[1:]))
                up = commands[-1]
                self.assertTrue(up.get('intentional_stop'), commands)
                self.assertEqual(up['args'][0], 'compose')
                self.assertIn('--no-build', up['args'])
                self.assertEqual(up['args'][up['args'].index('--pull') + 1], 'never')
                generated_path = config.state / 'runtime/controller/native-compose.json'
                self.assertEqual(Path(up['args'][up['args'].index('-f') + 1]), generated_path)
                service = json.loads(generated_path.read_text())['services']['operator']
                self.assertNotIn('build', service)
                resource_mounts = [mount for mount in service['volumes']
                                   if mount['type'] == 'bind'
                                   and recipe.is_relative_to(Path(mount['source']))]
                self.assertTrue(resource_mounts)
                self.assertTrue(all(mount['read_only'] and mount['source'] == mount['target']
                                    for mount in resource_mounts))
                rendered = [command['read_files'] for command in commands if 'read_files' in command]
                self.assertIn([str(owner / 'compose.yaml'), str(recipe)], rendered)
                self.assertIn([str(recipe)], rendered)
                pulls = [command for command in commands if command['args'][0] == 'pull']
                self.assertEqual(bool(pulls), mode == 'pull')


if __name__ == '__main__':
    unittest.main()
