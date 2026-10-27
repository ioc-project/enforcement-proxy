"""Local operator overlay selects a local build without changing base defaults."""
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1]


class LocalOperatorValuesTest(unittest.TestCase):
    def test_optional_overlay_selects_local_operator_and_explicit_scope(self):
        chart = ROOT / 'deployments/helm/ioc-enforcement-proxy'
        result = subprocess.run(['helm', 'template', 'local', str(chart),
            '-f', str(ROOT / 'deployments/local/minikube/values.yaml'),
            '-f', str(ROOT / 'deployments/local/minikube/operator.values.yaml'),
            '--set', 'runtime.enabled=false'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        import yaml
        objects = [row for row in yaml.safe_load_all(result.stdout) if row]
        deployments = [row for row in objects if row['kind'] == 'Deployment']
        self.assertEqual(len(deployments), 1)
        operator = deployments[0]['spec']['template']['spec']['containers'][0]
        self.assertEqual(operator['image'], 'ioc-operator:dev')
        self.assertEqual(operator['imagePullPolicy'], 'Never')
        env = {row['name']: row.get('value') for row in operator['env']}
        self.assertEqual(env['WORKLOAD_NAMESPACES'], 'ioc-enforcement')
        runtime = next(row['data'] for row in objects if row['kind'] == 'ConfigMap'
                       and row['metadata']['name'] == 'local-ioc-operator-runtime')
        self.assertEqual(runtime['AUDIT_JOURNAL_TLS_SERVER_NAME'], 'journal.internal')
