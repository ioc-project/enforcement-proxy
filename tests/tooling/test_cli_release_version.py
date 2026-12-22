# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise the version gate without modifying the checkout or published tags."""
import os
from pathlib import Path
import subprocess
import unittest


SCRIPT = Path(__file__).resolve().parents[2] / 'scripts/ci/cli-release-version.sh'
PUBLISHED = 'c6cf8afb750107133219561c83a2566b7c19746d'
REPLACEMENT = '0aa02510b9effcf5d5541f663ce0a76706e1510b'
STUBS = """
semantic-release() {
    case "$4" in
        --print-last-released-tag) echo "$LAST_TAG" ;;
        --print) echo "$NEXT_VERSION" ;;
        *) return 2 ;;
    esac
}
git() {
    case "$1" in
        rev-parse) echo "$TAG_COMMIT" ;;
        show) echo "$PARENTS" ;;
        merge-base) return "$DIVERGED" ;;
        *) return 2 ;;
    esac
}
source "$0" "$@"
"""


class ReleaseVersionTest(unittest.TestCase):
    def resolve(self, expected='', **overrides):
        fixture = dict(LAST_TAG='ioc-proxy-cli-v0.9.0', TAG_COMMIT=PUBLISHED,
                       PARENTS=REPLACEMENT, DIVERGED='1', NEXT_VERSION='0.10.1')
        return subprocess.run(['bash', '-c', STUBS, str(SCRIPT), expected],
                              env=os.environ | fixture | overrides, text=True, capture_output=True)

    def test_amended_release_preserves_the_version_assertion(self):
        result = self.resolve('0.10.0')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), '0.10.0')
        self.assertNotEqual(self.resolve('0.9.1').returncode, 0)

    def test_other_divergent_histories_are_rejected(self):
        for changes in ({'TAG_COMMIT': '1' * 40}, {'PARENTS': '2' * 40},
                        {'PARENTS': REPLACEMENT + ' ' + PUBLISHED},
                        {'LAST_TAG': 'ioc-proxy-cli-v0.10.0'}):
            with self.subTest(changes=changes):
                result = self.resolve(**changes)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('different revision', result.stderr)
                self.assertEqual(result.stdout, '')

    def test_normal_releases_and_no_op_still_use_semantic_release(self):
        for version, expected in [('0.10.1', '0.10.1'), ('0.10.0', '')]:
            result = self.resolve(LAST_TAG='ioc-proxy-cli-v0.10.0', DIVERGED='0', NEXT_VERSION=version)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.strip(), expected)
