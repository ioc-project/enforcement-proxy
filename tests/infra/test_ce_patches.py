# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError


class CEPatchesTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.metadata = {'name': 'ce-config', 'namespace': 'apps', 'uid': 'original', 'resourceVersion': '7',
            'annotations': {'meta.helm.sh/release-name': 'demo', 'meta.helm.sh/release-namespace': 'apps'},
            'labels': {'app.kubernetes.io/managed-by': 'Helm'}}
        self.edits = [{'op': 'test', 'path': '/metadata/uid', 'value': 'original'},
            {'op': 'test', 'path': '/metadata/resourceVersion', 'value': '7'},
            {'op': 'add', 'path': '/data/config.json', 'value': '{"mas":"selected"}'}]
        (self.root / 'patch.json').write_text(json.dumps(self.edits))
        self.create = {'apiVersion': 'v1', 'kind': 'ConfigMap',
            'metadata': {key: value for key, value in self.metadata.items() if key not in ('uid', 'resourceVersion')},
            'data': {'config.json': '{"mas":"selected"}'}}
        (self.root / 'create.json').write_text(json.dumps(self.create))
        self.config = Config(self.root / 'setup.json', {'name': 'demo', 'infra': 'kubernetes',
            'kubernetes': {'context': 'selected', 'namespace': 'apps'},
            'ce': {'mode': 'custom', 'namespace': 'apps', 'release': 'demo',
                'workloads': ['deployment/ce'], 'patches': [{'resource': 'configmap/ce-config',
                    'file': 'patch.json', 'create_file': 'create.json'}]}})

    def test_existing_config_uses_conditional_patch_and_never_replaces_shared_data(self):
        from qualification.infra.ce_patches import apply
        with patch('qualification.infra.operations.execute', side_effect=[json.dumps({'metadata': self.metadata}), '{}']) as execute:
            apply(self.config)
        command = execute.call_args.args[0]
        self.assertIn('patch', command)
        self.assertEqual(json.loads(command[command.index('-p') + 1]), self.edits)

    def test_missing_config_uses_create_without_adopting_a_concurrent_resource(self):
        from qualification.infra.ce_patches import apply
        (self.root / 'patch.json').write_text('[]')
        with patch('qualification.infra.operations.execute', side_effect=['', SetupError('AlreadyExists')]) as execute:
            with self.assertRaises(SetupError):
                apply(self.config)
        command = execute.call_args.args[0]
        self.assertIn('create', command)
        self.assertNotIn('apply', command)
        self.assertEqual(json.loads(Path(command[-1]).read_text()), self.create)

    def test_foreign_second_resource_prevents_all_mutation(self):
        from qualification.infra.ce_patches import apply
        self.config.data['ce']['patches'].append({'resource': 'configmap/other', 'file': 'patch.json'})
        foreign = dict(self.metadata, name='other', annotations={})
        with patch('qualification.infra.operations.execute', side_effect=[json.dumps({'metadata': self.metadata}), json.dumps({'metadata': foreign})]) as execute:
            with self.assertRaises(SetupError):
                apply(self.config)
        self.assertTrue(all('get' in call.args[0] for call in execute.call_args_list))

    def test_patch_cannot_change_owner_or_workload_replicas_or_skip_cas(self):
        from qualification.infra.ce_patches import inputs
        for edits in (self.edits[2:], self.edits[:2] + [{'op': 'add', 'path': '/metadata/labels', 'value': {}}],
                      self.edits[:2] + [{'op': 'replace', 'path': '/spec/replicas', 'value': 0}]):
            (self.root / 'patch.json').write_text(json.dumps(edits))
            with self.assertRaises(SetupError):
                inputs(self.config)

    def test_patched_callback_workload_rolls_out_without_changing_replica_count(self):
        from qualification.infra.ce_patches import apply
        edits = self.edits[:2] + [{'op': 'add', 'path': '/spec/template/metadata/annotations/checksum~1demo-config', 'value': 'new'}]
        (self.root / 'patch.json').write_text(json.dumps(edits))
        self.config.data['ce']['patches'] = [{'resource': 'deployment/exporter', 'file': 'patch.json'}]
        metadata = dict(self.metadata, name='exporter')
        with patch('qualification.infra.operations.execute', side_effect=[json.dumps({'metadata': metadata}), '{}', 'ready']) as execute:
            apply(self.config)
        commands = [call.args[0] for call in execute.call_args_list]
        self.assertEqual(len(commands), 3)
        self.assertIn('rollout', commands[-1])
        self.assertIn('deployment/exporter', commands[-1])
        self.assertFalse(any('scale' in command for command in commands))
