# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Release promotion must not rebuild or silently accept incomplete artifacts."""
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import shlex
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
SHA = 'a' * 40


def archive(path, arch='amd64', revision=SHA, attestations=True):
    blobs = {}
    def blob(value):
        data = json.dumps(value).encode()
        digest = 'sha256:' + hashlib.sha256(data).hexdigest()
        blobs['blobs/sha256/' + digest[7:]] = data
        return {'digest': digest, 'size': len(data)}
    config = blob({'architecture': arch, 'os': 'linux', 'config': {'Labels': {'org.opencontainers.image.revision': revision}}})
    image = blob({'config': config, 'layers': []})
    image['platform'] = {'os': 'linux', 'architecture': arch}
    manifests = [image]
    if attestations:
        layers = [blob({'predicateType': kind}) for kind in ('https://spdx.dev/Document', 'https://slsa.dev/provenance/v0.2')]
        attestation = blob({'layers': layers})
        attestation['annotations'] = {'vnd.docker.reference.digest': image['digest'], 'vnd.docker.reference.type': 'attestation-manifest'}
        attestation['platform'] = {'os': 'unknown', 'architecture': 'unknown'}
        manifests.append(attestation)
    index = blob({'manifests': manifests})
    blobs['index.json'] = json.dumps({'manifests': [index]}).encode()
    with tarfile.open(path, 'w') as tar:
        for name, data in blobs.items():
            entry = tarfile.TarInfo(name)
            entry.size = len(data)
            tar.addfile(entry, io.BytesIO(data))


class NativePublicationTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location('native_publish', ROOT / 'scripts/ci/publish-native-image.py')
        cls.module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.module)

    def test_each_native_archive_publishes_to_its_own_canonical_repository(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
        action = yaml.safe_load((ROOT / '.github/actions/ci/publish/action.yml').read_text())
        destinations = []
        for step in action['runs']['steps']:
            args = shlex.split(step.get('run', ''))
            if 'scripts/ci/publish-native-image.py' not in args or '--check' in args:
                continue
            name = args[args.index('--name') + 1]
            image = args[args.index('--image') + 1]
            self.assertRegex(image, r'^\$\{[A-Z_]+_IMAGE\}$')
            destinations.append((name, workflow['env'][image[2:-1]]))
        self.assertCountEqual(destinations, [
            (name, f'ghcr.io/ioc-project/ioc-{name}') for name in self.module.IMAGES
        ])

    def test_missing_architecture_fails_before_registry_writes(self):
        with tempfile.TemporaryDirectory() as temp, patch.object(self.module.subprocess, 'run') as run:
            root = Path(temp)
            archive(root / 'operator-amd64.tar')
            with self.assertRaises((ValueError, FileNotFoundError)):
                self.module.publish(root, 'operator', 'registry/operator', 'release', SHA)
            run.assert_not_called()

    def test_wrong_revision_platform_and_missing_attestations_are_rejected(self):
        for options in ({'revision': 'b'*40}, {'arch': 'arm64'}, {'attestations': False}):
            with self.subTest(options=options), tempfile.TemporaryDirectory() as temp:
                path = Path(temp) / 'image.tar'
                archive(path, **options)
                with self.assertRaises(ValueError):
                    self.module.validate_archive(path, 'amd64', SHA)

    def test_copy_failure_does_not_publish_release_tags(self):
        import subprocess
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for arch in ('amd64', 'arm64'):
                archive(root / f'operator-{arch}.tar', arch=arch)
            with patch.object(self.module.subprocess, 'run', side_effect=subprocess.CalledProcessError(1, 'skopeo')) as run:
                with self.assertRaises(subprocess.CalledProcessError):
                    self.module.publish(root, 'operator', 'registry/operator', 'release', SHA)
            self.assertEqual(run.call_count, 1)
            self.assertEqual(run.call_args.args[0][0], 'skopeo')

    def test_preflight_requires_all_current_revision_archives(self):
        import os
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for name in self.module.IMAGES:
                for arch in self.module.ARCHES:
                    archive(root / f'{name}-{arch}.tar', arch=arch)
            with patch.dict(os.environ, GITHUB_SHA=SHA), patch('sys.argv', ['publish', '--directory', temp, '--check']):
                self.module.main()
                (root / 'operator-docker-arm64.tar').unlink()
                with self.assertRaises(FileNotFoundError):
                    self.module.main()

    def test_openshell_requires_both_qualified_architectures(self):
        self.assertIn('openshell-middleware', self.module.IMAGES)
        with tempfile.TemporaryDirectory() as temp, patch.object(self.module.subprocess, 'run') as run:
            root = Path(temp)
            archive(root / 'openshell-middleware-amd64.tar')
            with self.assertRaises(FileNotFoundError):
                self.module.publish(root, 'openshell-middleware', 'registry/openshell', 'release', SHA)
            run.assert_not_called()

    def test_preview_does_not_update_latest_and_main_can_opt_in(self):
        for update_latest in (False, True):
            with self.subTest(update_latest=update_latest), tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                for arch in self.module.ARCHES:
                    archive(root / f'operator-{arch}.tar', arch=arch)
                calls = []
                def run(args, **kwargs):
                    calls.append(args)
                    if args[0] == 'skopeo':
                        Path(args[args.index('--digestfile') + 1]).write_text('sha256:' + 'b' * 64)
                    else:
                        Path(args[args.index('--metadata-file') + 1]).write_text(json.dumps({'containerimage.descriptor': {'digest': 'sha256:' + 'c' * 64}}))
                with patch.object(self.module.subprocess, 'run', side_effect=run), patch.object(self.module, 'current_main', return_value=True):
                    self.module.publish(root, 'operator', 'registry/operator', '2026-11-24-aaaaaaa', SHA,
                                        update_latest=update_latest)
                self.assertEqual('registry/operator:latest' in calls[-1], update_latest)
                self.assertIn('registry/operator:sha-' + SHA, calls[-1])
                self.assertIn('registry/operator:2026-11-24-aaaaaaa', calls[-1])

    def test_promotion_copies_all_attestations_and_combines_immutable_digests(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for arch in ('amd64', 'arm64'):
                archive(root / f'operator-{arch}.tar', arch=arch)
            calls = []
            def run(args, **kwargs):
                calls.append(args)
                if args[0] == 'skopeo':
                    Path(args[args.index('--digestfile')+1]).write_text('sha256:'+'b'*64)
                else:
                    Path(args[args.index('--metadata-file')+1]).write_text(json.dumps({'containerimage.descriptor': {'digest': 'sha256:'+'c'*64}}))
            with patch.object(self.module.subprocess, 'run', side_effect=run), patch.object(self.module, 'current_main', return_value=True):
                digest = self.module.publish(root, 'operator', 'registry/operator', 'release', SHA, update_latest=True)
            self.assertEqual(digest, 'sha256:'+'c'*64)
            self.assertEqual(len(calls), 3)
            for call in calls[:2]:
                self.assertIn('--all', call)
                self.assertIn('--preserve-digests', call)
            self.assertEqual(calls[2][:4], ['docker', 'buildx', 'imagetools', 'create'])
            self.assertEqual(calls[2][-2:], ['registry/operator@sha256:'+'b'*64]*2)
            for tag in ('registry/operator:release', 'registry/operator:sha-'+SHA, 'registry/operator:latest'):
                self.assertIn(tag, calls[2])
