"""Enforcement acquisition at the Docker boundary, without a running cluster."""
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('minikube_image_driver', ROOT / 'demos/mini-kube/noa/runtime/run.py')
driver = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(driver)


class MinikubeImagePreparationTest(unittest.TestCase):
    def test_published_guard_is_pulled_without_local_guard_build_for_both_adapters(self):
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter), patch.object(driver, 'IMAGE_MODE', 'pull'), patch.object(driver, 'ADAPTER', adapter), \
                 patch.object(driver, 'ENV', {'DEMO_BUILD': 'false'}), patch.object(driver, 'command', return_value='') as command:
                driver.prepare_images(Path('/tmp/unused'))
                command.assert_any_call('docker', 'pull', driver.IMAGE_SOURCES['mcp-guard'])
                self.assertFalse(any(call.args[:2] == ('docker', 'build') for call in command.call_args_list))

    def test_shadi_migration_pulls_selected_operator(self):
        with patch.object(driver, 'ADAPTER', 'shadi'), patch.object(driver, 'IMAGE_MODE', 'pull'), \
             patch.object(driver, 'command', return_value='') as command:
            driver.prepare_migration_operator(Path('/tmp/unused'))
        command.assert_called_once_with('docker', 'pull', driver.IMAGE_SOURCES['operator'])

    def test_up_prepares_migration_operator_only_for_existing_envoy_installation(self):
        for existing in ('', '{"spec":{"template":{"spec":{"containers":[{"name":"operator"}]}}}}'):
            cluster = Mock(context='ioc-istio-qualification')
            cluster.kubectl.return_value = existing
            with self.subTest(existing=bool(existing)), patch.object(driver, 'ADAPTER', 'shadi'), \
                 patch.object(driver, 'prepare_migration_operator') as prepare, \
                 patch.object(driver, 'command', return_value=''), \
                 patch.object(driver, 'registry', side_effect=RuntimeError('stop before deployment')):
                with self.assertRaisesRegex(RuntimeError, 'stop before deployment'):
                    driver.up(cluster, Path('/tmp/unused'))
                self.assertEqual(prepare.call_count, bool(existing))

    def test_local_shadi_wrapper_targets_published_mas_architecture(self):
        sources = driver.IMAGE_SOURCES | {'shadi-mas': 'ioc-noa-mas-shadi:dev'}
        with patch.object(driver, 'ADAPTER', 'shadi'), patch.object(driver, 'IMAGE_SOURCES', sources), \
             patch.object(driver, 'build_binaries'), patch.object(driver, 'build_apps'), \
             patch.object(driver.shutil, 'copy2'), patch.object(driver, 'command', return_value='') as command:
            driver.build_local(Path('/tmp/unused'))
        wrapper = next(call.args for call in command.call_args_list if 'ioc-noa-mas-shadi:dev' in call.args)
        self.assertIn('--platform', wrapper)
        self.assertEqual(wrapper[wrapper.index('--platform') + 1], 'linux/amd64')
        self.assertIn('--pull', wrapper)

    def test_inactive_enforcement_images_are_not_loaded(self):
        with patch.object(driver, 'ADAPTER', 'envoy'):
            keys = driver.deployment_image_keys()
        self.assertNotIn('shadi-host', keys)
        self.assertNotIn('slim-mcp-host', keys)
        with patch.object(driver, 'ADAPTER', 'shadi'):
            keys = driver.deployment_image_keys()
        self.assertNotIn('plugin', keys)
        self.assertNotIn('operator', keys)

    def test_pull_with_build_false_acquires_only_selected_enforcement_images(self):
        calls = []
        def command(*args, **kwargs):
            calls.append(args)
            return ''
        with patch.object(driver, 'IMAGE_MODE', 'pull', create=True), patch.object(driver, 'ADAPTER', 'shadi'), \
             patch.object(driver, 'ENV', {'DEMO_BUILD': 'false'}), patch.object(driver, 'command', command):
            driver.prepare_images(Path('/tmp/unused'))
        images = {call[2] for call in calls if call[:2] == ('docker', 'pull')}
        self.assertEqual(images, {driver.IMAGE_SOURCES[key] for key in
                                  ('mediation-core', 'explorer', 'mcp-guard', 'shadi-verifier', 'shadi-host', 'slim-mcp-host')})
        self.assertTrue(all(call[:2] == ('docker', 'pull') for call in calls))

    def test_failed_pull_stops_before_helpers_build_or_cluster_changes(self):
        calls = []
        def command(*args, **kwargs):
            calls.append(args)
            raise RuntimeError('registry unavailable')
        with patch.object(driver, 'IMAGE_MODE', 'pull', create=True), patch.object(driver, 'ADAPTER', 'envoy'), \
             patch.object(driver, 'ENV', {'DEMO_BUILD': 'true'}), patch.object(driver, 'command', command):
            with self.assertRaisesRegex(RuntimeError, 'registry unavailable'):
                driver.prepare_images(Path('/tmp/unused'))
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][:2], ('docker', 'pull'))
