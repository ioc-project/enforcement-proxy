from pathlib import Path
import os
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]


class PredecisionRunnerTest(unittest.TestCase):
    def test_help_does_not_require_docker_or_start_services(self):
        result = subprocess.run(
            [sys.executable, '-m', 'scripts.run_oxp_predecision', '--help'],
            cwd=ROOT, text=True, capture_output=True, env={**os.environ, 'PATH': ''},
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('isolated', result.stdout)

    def test_required_result_rejects_skips_and_failures(self):
        from scripts.run_oxp_predecision import validate_results
        name = 'TestOXPVisibleBeforeDecision'
        validate_results([{'Test': name, 'Action': 'pass'}])
        for action in ('skip', 'fail', 'run'):
            with self.subTest(action=action), self.assertRaises(RuntimeError):
                validate_results([{'Test': name, 'Action': action}])
        with self.assertRaises(RuntimeError):
            validate_results([{'Test': name, 'Action': 'pass'},
                              {'Test': name + '/child', 'Action': 'fail'}])

    def test_only_loopback_published_ports_are_accepted(self):
        from scripts.run_oxp_predecision import loopback_url
        self.assertEqual(loopback_url('127.0.0.1:49152\n'), 'http://127.0.0.1:49152')
        for value in ('0.0.0.0:49152', '127.0.0.1:0', '', '127.0.0.1:49152\n0.0.0.0:49152'):
            with self.subTest(value=value), self.assertRaises(ValueError):
                loopback_url(value)


if __name__ == '__main__':
    unittest.main()
