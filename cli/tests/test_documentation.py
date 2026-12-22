# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The CLI site includes the maintained onboarding contract and parser help."""
import importlib.util
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch


class DocumentationTest(unittest.TestCase):
    def test_generated_mas_guide_includes_compatibility_and_command_reference(self):
        root = Path(__file__).resolve().parents[1]
        spec = importlib.util.spec_from_file_location('cli_docs_content', root / 'scripts/docs_content.py')
        generator = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(generator)
        with tempfile.TemporaryDirectory() as directory:
            package = Path(directory)
            shutil.copy(root / 'README.md', package / 'README.md')
            with patch.object(generator, 'ROOT', package):
                generator.generate()
            pages = package / 'docs/guide'
            installation = (pages / 'installation.md').read_text()
            self.assertLess(installation.index('ioc-proxy-cli up -f ioc.yaml'),
                            installation.index('ioc-proxy-cli init'))
            self.assertIn('](platform-and-ce.md#migrating-an-older-installation)', installation)
            self.assertIn('](platform-and-ce.md#external-cf-and-scope)', installation)
            quickstart = (pages / 'python-quickstart.md').read_text()
            self.assertIn('](python-examples.md#python-examples)', quickstart)
            openshell = (pages / 'openshell.md').read_text()
            self.assertIn('](infrastructure.md#docker-compose-proxy)', openshell)
            for target in ('compose', 'kubernetes'):
                self.assertIn(f'cli/examples/openshell-{target}.yaml', openshell)
            examples = (pages / 'python-examples.md').read_text()
            for heading in ('Plain Python', 'LangChain', 'LangGraph',
                            'Multiple agents in one process', 'Docker Compose', 'Kubernetes'):
                self.assertIn(f'### {heading}', examples)
            self.assertIn('](mas-setup.md#containerized-python-workloads)', examples)
            advanced = (pages / 'python-advanced.md').read_text()
            self.assertIn('](python-quickstart.md#diagnose-a-problem)', advanced)
            self.assertIn('](mas-setup.md#authorize-selected-internal-python-calls)', advanced)
            guide = (pages / 'mas-setup.md').read_text()
            self.assertIn('## Check application compatibility', guide)
            self.assertIn('needs-verification', guide)
            self.assertIn('--input-file', guide)
            reference = (package / 'docs/reference/cli.md').read_text()
            self.assertIn('## compatibility', reference)
            lifecycle = (package / 'docs/guide/lifecycle.md').read_text()
            self.assertIn('## Application-owned setup sequencing', lifecycle)
            self.assertIn('native_invocation_directory', lifecycle)


if __name__ == '__main__':
    unittest.main()
