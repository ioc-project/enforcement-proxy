"""Exercise the standalone Compose guard using the real Compose merger."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
RUNTIME = ROOT / 'deployments/compose/enforcement-proxy-runtime'


class RuntimeMcpGuardTest(unittest.TestCase):
    def fake_up(self, guard, existing, build=False, build_exit=0, action='up', missing_config=False):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            envfile = path / 'runtime.env'
            envfile.write_text((RUNTIME / 'integration.env.sample').read_text().replace('DB_PASSWORD=\n', 'DB_PASSWORD=fixture\n'))
            docker = path / 'docker'
            log = path / 'calls.jsonl'
            docker.write_text('#!' + sys.executable + '''
import json, os, sys
args=sys.argv[1:]
with open(os.environ['CALL_LOG'],'a') as out: out.write(json.dumps(args)+'\\n')
if 'ps' in args: print(os.environ['EXISTING'])
if 'build' in args: sys.exit(int(os.environ['BUILD_EXIT']))
''')
            docker.chmod(0o755)
            env = {**os.environ, 'PATH':str(path)+os.pathsep+os.environ['PATH'], 'CALL_LOG':str(log),
                   'EXISTING':existing, 'BUILD_EXIT':str(build_exit), 'RUNTIME_ENV':str(envfile),
                   'MCP_GUARD_ENABLED':str(guard).lower(), 'DEV_ADAPTER':'envoy', 'DEV_IMAGES':'local',
                   'DEV_BUILD':str(build).lower(), 'GITHUB_TOKEN':'fixture', 'RUNTIME_MCP_GUARD_DIR':directory,
                   'SIDECAR_SPEC':str(RUNTIME/'sidecar-spec.yaml.sample')}
            if missing_config:
                env['MCP_GUARD_ENVOY_CONFIG'] = str(path/'removed-bootstrap.yaml')
            result = subprocess.run(['bash',str(ROOT/'scripts/runtime/run-enforcement-proxy-runtime.sh'),action],env=env,text=True,capture_output=True)
            return result, [json.loads(row) for row in log.read_text().splitlines()] if log.exists() else []

    def test_cleanup_does_not_require_the_original_guard_bootstrap(self):
        result,calls = self.fake_up(True,'envoy\nmcp-network',action='down',missing_config=True)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertTrue(any('down' in call for call in calls))

    def test_guard_mode_changes_require_down_before_any_runtime_mutation(self):
        for requested, existing in ((True,'envoy\nupstream'),(False,'envoy\nupstream\nmcp-network\nmcp-ingress-guard')):
            with self.subTest(requested=requested):
                result, calls = self.fake_up(requested, existing)
                self.assertNotEqual(result.returncode,0)
                self.assertIn('down',result.stderr)
                self.assertFalse(any('up' in call or 'rm' in call for call in calls))

    def test_guarded_up_recreates_only_namespace_dependents_after_preparation(self):
        result,calls = self.fake_up(True,'envoy\nupstream\nmcp-network\nmcp-ingress-guard')
        self.assertEqual(result.returncode,0,result.stderr)
        removed = [call for call in calls if 'rm' in call]
        self.assertEqual(len(removed),1,calls)
        self.assertEqual(removed[0][-3:],['envoy','upstream','mcp-ingress-guard'])
        self.assertLess(calls.index(removed[0]), next(i for i,call in enumerate(calls) if 'up' in call))
        self.assertEqual(sum('up' in call for call in calls),1)

    def test_guard_build_failure_preserves_the_running_namespace_dependents(self):
        result,calls = self.fake_up(True,'envoy\nupstream\nmcp-network\nmcp-ingress-guard',build=True,build_exit=9)
        self.assertNotEqual(result.returncode,0)
        self.assertTrue(any('build' in call for call in calls))
        self.assertFalse(any('rm' in call or 'up' in call for call in calls))

    def config(self, directory, adapter='envoy', extra=None, success=True):
        envfile = Path(directory) / 'runtime.env'
        envfile.write_text((RUNTIME / 'integration.env.sample').read_text().replace('DB_PASSWORD=\n', 'DB_PASSWORD=qualification-only\n'))
        inherited = {key:value for key,value in os.environ.items() if key in
                     ('PATH','HOME','DOCKER_CONTEXT','DOCKER_HOST','DOCKER_CONFIG')}
        env = {**inherited, 'RUNTIME_ENV': str(envfile), 'DEV_ADAPTER': adapter,
               'MCP_GUARD_ENABLED': 'true', 'RUNTIME_MCP_GUARD_DIR': directory,
               'SIDECAR_SPEC': str(RUNTIME / 'sidecar-spec.yaml.sample'), **(extra or {})}
        result = subprocess.run(['bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'),
                                 'config', '--format', 'json'], env=env, text=True, capture_output=True)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        return json.loads(result.stdout) if success else result.stderr

    def test_guarded_namespace_has_no_direct_backend_and_no_dependency_cycle(self):
        with tempfile.TemporaryDirectory() as directory:
            model = self.config(directory)
            services = model['services']
            self.assertIn('mcp-network', services)
            self.assertEqual(services['mcp-ingress-guard']['network_mode'], 'service:mcp-network')
            self.assertEqual(set(services['mcp-ingress-guard']['cap_add']), {'NET_ADMIN', 'BPF'})
            self.assertTrue(services['mcp-ingress-guard']['read_only'])
            for name in ('envoy', 'upstream'):
                self.assertEqual(services[name]['network_mode'], 'service:mcp-network')
                self.assertEqual(services[name]['depends_on']['mcp-ingress-guard']['condition'], 'service_completed_successfully')
                self.assertNotIn('ports', services[name])
                self.assertNotIn('networks', services[name])
                self.assertEqual(services[name]['cap_drop'], ['ALL'])
            self.assertTrue(services['mcp-network']['ports'])
            bootstrap = Path(directory) / 'envoy.yaml'
            self.assertIn('address: 127.0.0.1, port_value: 8001', bootstrap.read_text())
            self.assertIn('listen 127.0.0.1:8001', (RUNTIME / 'upstream-mcp-guard-nginx.conf').read_text())

    def test_guard_is_rejected_on_the_external_host_verifier_profile(self):
        with tempfile.TemporaryDirectory() as directory:
            self.assertIn('MCP_GUARD_ENABLED', self.config(directory, 'shadi', success=False))

    def test_published_selection_also_selects_the_guard_image(self):
        with tempfile.TemporaryDirectory() as directory:
            model = self.config(directory, extra={'DEV_IMAGES': 'pull', 'CF_REGISTRY': 'registry.example.test/team',
                                                 'ENFORCEMENT_MCP_GUARD_TAG': 'release-test'})
            expected = 'registry.example.test/team/ioc-scaling-enforcement-proxy-mcp-ingress-guard:release-test'
            self.assertEqual(model['services']['mcp-ingress-guard']['image'], expected)
            self.assertEqual(model['services']['mcp-network']['image'], expected)
