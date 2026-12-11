# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import hashlib
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.ci.cli_pypi_upload import prepare_upload


class CLIUploadTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.dist = root / 'dist'
        self.pending = root / 'pending'
        self.dist.mkdir()
        self.wheel = self.dist / 'ioc_proxy_cli-0.1.0-py3-none-any.whl'
        self.sdist = self.dist / 'ioc_proxy_cli-0.1.0.tar.gz'
        for path in (self.wheel, self.sdist):
            path.write_bytes(path.name.encode())

    def published(self, file, **changes):
        return {'filename': file.name, 'hashes': {'sha256': hashlib.sha256(file.read_bytes()).hexdigest()},
                'yanked': False} | changes

    def prepare(self, files):
        with patch('scripts.ci.cli_pypi_upload.index_files', return_value=files):
            return prepare_upload('0.1.0', self.dist, self.pending)

    def test_resume_partial_upload_with_missing_file_only(self):
        self.assertEqual(self.prepare([self.published(self.wheel)]), 1)
        self.assertEqual(list(self.pending.iterdir()), [self.pending / self.sdist.name])
        self.assertEqual((self.pending / self.sdist.name).read_bytes(), self.sdist.read_bytes())

    def test_complete_matching_upload_can_record_the_tag(self):
        self.assertEqual(self.prepare([self.published(self.wheel), self.published(self.sdist)]), 0)
        self.assertEqual(list(self.pending.iterdir()), [])

    def test_rejects_an_older_candidate_before_upload(self):
        newer = self.published(self.wheel, filename='ioc_proxy_cli-0.2.0-py3-none-any.whl')
        with self.assertRaisesRegex(ValueError, '0.2.0'):
            self.prepare([newer])
        self.assertFalse(self.pending.exists())

    def test_rejects_mismatched_or_yanked_published_files(self):
        for file in (self.published(self.wheel, hashes={'sha256': '0' * 64}),
                     self.published(self.wheel, yanked='')):
            with self.subTest(file=file), self.assertRaises(ValueError):
                self.prepare([file])
            self.assertFalse(self.pending.exists())

    def test_new_project_uploads_both_files(self):
        self.assertEqual(self.prepare([]), 2)
        self.assertEqual({path.name for path in self.pending.iterdir()}, {self.wheel.name, self.sdist.name})
