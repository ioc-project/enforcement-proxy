# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Independent example enrollment contracts; no live CFN, Docker daemon or stacks."""

from copy import deepcopy
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / "demos/docker-compose/example-mas"
SPEC = importlib.util.spec_from_file_location(
    "example_mas_setup_under_test",
    ROOT / "demos/docker-compose/example-mas/scripts/run.py",
)
setup = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(setup)


def canonical():
    return {
        "workspace": "default",
        "mas_id": "owned-existing-mas",
        "workloads": [
            {
                "workload_ref": f"compose:{setup.PROJECT}/service:coordinator",
                "kind": "agent",
                "agent_id": "owned-coordinator",
            },
            {
                "workload_ref": f"compose:{setup.PROJECT}/service:worker",
                "kind": "agent",
                "agent_id": "owned-worker",
            },
            {
                "workload_ref": f"compose:{setup.PROJECT}/service:mcp",
                "kind": "mcp_server",
                "mcp_server_id": "owned-toolbox",
            },
        ],
    }


class ExampleMasSetupTest(unittest.TestCase):
    def test_adapter_switch_releases_only_verified_example_ingress(self):
        labels = {
            'com.docker.compose.project': setup.PROJECT,
            'com.docker.compose.service': 'example-ingress',
            'com.docker.compose.project.config_files': str(DEMO / 'compose/compose.envoy.yaml'),
            'com.docker.compose.project.environment_file': str(self.owner),
        }
        values = {'RUNTIME_CONTROLLER_NAME': setup.PROJECT + '-enforcement-operator'}
        for altered in (None, 'com.docker.compose.project',
                        'com.docker.compose.project.config_files',
                        'com.docker.compose.project.environment_file'):
            with self.subTest(altered=altered):
                observed = dict(labels)
                if altered:
                    observed[altered] = 'foreign'
                commands = []
                def command(*args, **kwargs):
                    commands.append(args)
                    if args[:2] == ('docker', 'ps'):
                        return 'owned-ingress-id'
                    if args[:2] == ('docker', 'inspect'):
                        return json.dumps([{'Config': {'Labels': observed}, 'State': {'Running': True}}])
                    return ''
                with patch.object(setup, 'OWNER', self.owner), \
                     patch.object(setup, 'run', side_effect=command), \
                     patch.object(setup, 'pause_controller', side_effect=lambda _: commands.append(('pause',))):
                    if altered:
                        with self.assertRaisesRegex(ValueError, 'ownership'):
                            setup.retire_ingress(values)
                        self.assertFalse(any('stop' in call or 'pause' in call for call in commands))
                    else:
                        setup.retire_ingress(values)
                        self.assertEqual(commands[-2:], [('pause',), ('docker', 'stop', '--time', '15', 'owned-ingress-id')])

    def test_managed_openshell_uses_published_collector_outside_compose_dns(self):
        cf = self.root / 'cf'
        cf.mkdir()
        (cf / 'docker-compose.yml').write_text('services: {}\n')
        (cf / '.env').write_text('CFN_NAME=fixture\n')
        with self.owner.open('a') as owner:
            owner.write('\nEXAMPLE_PLATFORM=managed\n')
        with patch.dict(os.environ, {'DEMO_CFN_DEPLOYMENT_ROOT': str(cf)}):
            values, _ = setup.context(self.owner, 'openshell')
        self.assertEqual(values['EXAMPLE_OPENSHELL_OTLP_HTTP_ENDPOINT'],
                         'http://host.openshell.internal:4318')
        self.assertEqual(values['OTLP_HTTP_ENDPOINT'], 'http://otel-collector:4318')
        self.assertEqual(values['CF_ENFORCEMENT_ADDRESS'], 'ioc-scale-cfn-svc:9003')

    def test_legacy_host_endpoints_are_migrated_only_for_managed_platforms(self):
        cf = self.root / 'cf'
        cf.mkdir()
        (cf / 'docker-compose.yml').write_text('services: {}')
        (cf / '.env').touch()
        for mode, cfn, collector in (
            ('external', 'host.docker.internal:9003', 'http://host.docker.internal:4318'),
            ('managed', 'ioc-scale-cfn-svc:9003', 'http://otel-collector:4318'),
        ):
            with self.subTest(mode=mode):
                with self.owner.open('a') as owner:
                    owner.write(f'\nEXAMPLE_PLATFORM={mode}\nCF_ENFORCEMENT_ADDRESS=host.docker.internal:9003'
                                '\nOTLP_HTTP_ENDPOINT=http://host.docker.internal:4318\n')
                with patch.dict(os.environ, {'DEMO_CFN_DEPLOYMENT_ROOT': str(cf)}):
                    values, _ = setup.context(self.owner, 'envoy')
                self.assertEqual((values['CF_ENFORCEMENT_ADDRESS'], values['OTLP_HTTP_ENDPOINT']), (cfn, collector))

    def test_command_timeout_terminates_descendants_without_printing_arguments(self):
        with tempfile.TemporaryDirectory() as directory:
            ready, survived = Path(directory) / 'ready', Path(directory) / 'survived'
            child = ('import time; from pathlib import Path; '
                     f'Path({str(ready)!r}).touch(); time.sleep(1.2); Path({str(survived)!r}).touch()')
            parent = f'import subprocess,sys,time; subprocess.Popen([sys.executable,"-c",{child!r}]); time.sleep(30)'
            with self.assertRaises(Exception) as caught:
                setup.run(sys.executable, '-c', parent, 'private-argument', timeout=0.6)
            self.assertIsInstance(caught.exception, RuntimeError)
            self.assertIn('timed out', str(caught.exception))
            self.assertNotIn('private-argument', str(caught.exception))
            self.assertTrue(ready.exists(), 'The descendant must actually have started')
            time.sleep(1.4)
            self.assertFalse(survived.exists(), 'The timed-out command left a live descendant')

    def test_application_build_honors_its_separate_cold_build_timeout(self):
        values = {'DEMO_PLATFORM': 'linux/arm64', 'EXAMPLE_IMAGE': 'example:test', 'DEMO_BUILD_TIMEOUT': '1234'}
        with patch.object(setup, 'run') as command:
            setup.build(values)
        self.assertEqual(command.call_args.kwargs.get('timeout'), 1234)

    def test_openshell_build_false_reuses_runtime_images(self):
        with self.owner.open('a') as owner:
            owner.write('\nDEMO_PLATFORM=linux/arm64\n')
        status = json.dumps({'deployments': [{'project': setup.PROJECT, 'active': True,
                                             'installation_env_valid': True}]})
        with patch.object(setup, 'native_platform', return_value='linux/arm64'), \
             patch.object(setup, 'native_images', return_value=[]), \
             patch.object(setup, 'pause_controller'), patch.object(setup, 'ensure_network'), \
             patch.dict(os.environ, self.environment | {'DEMO_BUILD': 'false'}, clear=True), \
             patch.object(sys, 'argv', ['run.py', 'up', '--adapter', 'openshell']), \
             patch.object(setup, 'OWNER', self.owner), \
             patch.object(setup, 'native_installation', return_value=(Mock(), Mock())), \
             patch.object(setup, 'run', side_effect=lambda *args, **kwargs:
                          '' if args[:2] == ('docker', 'ps') else status) as commands:
            setup.main()
        bootstrap = next(call.args for call in commands.call_args_list if call.args[-1] == 'openshell-middleware')
        self.assertEqual(bootstrap[bootstrap.index('--pull') + 1], 'missing')
        self.assertFalse(any('build' in call.args for call in commands.call_args_list),
                         'build=false must reuse the acquired operator and middleware images')

    def test_invalid_build_timeout_does_not_echo_owner_value(self):
        with self.assertRaises(ValueError) as caught:
            setup.build_timeout({'DEMO_BUILD_TIMEOUT': 'private-owner-value'})
        self.assertIn('positive', str(caught.exception))
        self.assertNotIn('private-owner-value', str(caught.exception))

    def test_local_up_acquires_runtime_images_for_every_adapter(self):
        with self.owner.open('a') as owner:
            owner.write('\nDEMO_PLATFORM=linux/arm64\nRUNTIME_IMAGES=local\n')
        status = json.dumps({'deployments': [{'project': setup.PROJECT, 'active': True,
                                             'installation_env_valid': True}]})
        for adapter in ('envoy', 'openshell'):
            with self.subTest(adapter=adapter), \
                 patch.object(setup, 'native_platform', return_value='linux/arm64'), \
                 patch.object(setup, 'native_images', return_value=[]), \
                 patch.object(setup, 'pause_controller'), patch.object(setup, 'ensure_network'), \
                 patch.dict(os.environ, self.environment | {'DEMO_BUILD': 'true'}, clear=True), \
                 patch.object(sys, 'argv', ['run.py', 'up', '--adapter', adapter]), \
                 patch.object(setup, 'OWNER', self.owner), \
                 patch.object(setup, 'native_installation', return_value=(Mock(), Mock())), \
                 patch.object(setup, 'run', side_effect=lambda *args, **kwargs:
                              '' if args[:2] == ('docker', 'ps') else status) as commands:
                setup.main()
            runtime_builds = [call for call in commands.call_args_list
                              if 'build' in call.args and
                              ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh' in call.args]
            self.assertEqual(len(runtime_builds), 1, 'Installed CLI cannot build missing local runtime images')

    def test_unqualified_response_defaults_stay_off_and_explicit_opt_in_is_preserved(self):
        # Existing owner files also receive defaults; no dependency on a new template.
        original = self.owner.read_text()
        self.owner.write_text('\n'.join(line for line in original.splitlines()
                                       if not line.startswith(('A2A_RESPONSE_', 'BOUNDARY_'))))
        values, _ = setup.context(self.owner, 'envoy')
        self.assertEqual(values['A2A_RESPONSE_ENABLED'], 'false')
        with self.owner.open('a') as owner:
            owner.write('\nA2A_RESPONSE_ENABLED=true\n')
        values, _ = setup.context(self.owner, 'envoy')
        self.assertEqual(values['A2A_RESPONSE_ENABLED'], 'true')
        for adapter in ('openshell',):
            values, _ = setup.context(self.owner, adapter)
            self.assertEqual(values['A2A_RESPONSE_ENABLED'], 'false')

    def test_managed_monorepo_uses_deploy_compose_and_root_env(self):
        cf = self.root / 'cognition-fabric'
        (cf / 'deploy').mkdir(parents=True)
        (cf / 'deploy/docker-compose.yml').write_text('services: {}\n')
        (cf / '.env').write_text('CFN_NAME=fixture\n')
        with self.owner.open('a') as owner:
            owner.write('\nEXAMPLE_PLATFORM=managed\n')
        with patch.dict(os.environ, {'DEMO_CFN_DEPLOYMENT_ROOT': str(cf)}):
            values, _ = setup.context(self.owner, 'envoy')
        self.assertEqual(values['COMPOSE_PROJECT_DIRECTORY'], str(cf / 'deploy'))
        self.assertIn(str(cf / 'deploy/docker-compose.yml'), values['COMPOSE_FILE'])
        self.assertIn(str(cf / '.env'), values['COMPOSE_ENV_FILES'])

    def test_doctor_rejects_missing_platform_job_before_any_mutation(self):
        values = {'EXAMPLE_PLATFORM': 'managed', 'RUNTIME_ADAPTER': 'envoy'}
        original = self.owner.read_bytes()
        with patch.dict(os.environ, self.environment, clear=True), \
             patch.object(sys, 'argv', ['run.py', 'doctor']), \
             patch.object(setup, 'context', return_value=(values, None)), \
             patch.object(setup, 'environment', return_value={}), \
             patch.object(setup, 'compose', side_effect=['', 'ioc-scale-db\nioc-scale-cfn-svc\n']), \
             patch.object(setup, 'run') as run, patch.object(setup, 'persist') as persist:
            with self.assertRaisesRegex(ValueError, 'missing required platform services:.*scope-clickhouse-init'):
                setup.main()
        persist.assert_not_called()
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertEqual(len(run.call_args_list), 1)
        self.assertEqual(run.call_args.args[-1], 'check')

    def test_up_rejects_missing_platform_job_before_pause_or_owner_changes(self):
        values = {'EXAMPLE_PLATFORM': 'managed', 'RUNTIME_ADAPTER': 'openshell'}
        original = self.owner.read_bytes()
        with patch.dict(os.environ, self.environment, clear=True), \
             patch.object(sys, 'argv', ['run.py', 'up', '--adapter', 'openshell']), \
             patch.object(setup, 'context', return_value=(values, None)), \
             patch.object(setup, 'environment', return_value={}), \
             patch.object(setup, 'compose', return_value='ioc-scale-db\n'), \
             patch.object(setup, 'run'), patch.object(setup, 'persist') as persist, \
             patch.object(setup, 'pause_controller') as pause:
            with self.assertRaisesRegex(ValueError, 'missing required platform services'):
                setup.main()
        pause.assert_not_called()
        persist.assert_not_called()
        self.assertEqual(self.owner.read_bytes(), original)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.identity = self.root / "identities.yaml"
        self.identity.write_text(yaml.safe_dump(canonical()))
        self.owner = self.root / ".env"
        self.owner.write_text(
            (DEMO / ".env.example").read_text()
            + "\nEXAMPLE_PLATFORM=external\nRUNTIME_IDENTITY_FILE="
            + str(self.identity)
            + "\n"
        )
        self.environment = {
            "PATH": os.environ["PATH"],
            "PYTHON": sys.executable,
            "EXAMPLE_ENV_FILE": str(self.owner),
            "DEMO_BOOTSTRAP": "no",
        }

    def invoke(self, action, adapter=None, **exports):
        argv = ["run-example-mas.py", action]
        if adapter is not None:
            argv += ["--adapter", adapter]
        native = Mock()
        with patch.dict(
            os.environ, self.environment | exports, clear=True
        ), patch.object(sys, "argv", argv), patch.object(
            setup, "OWNER", self.owner
        ), patch.object(
            setup, "run", return_value=""
        ) as run, patch.object(
            setup, "native_installation", return_value=(Mock(PINS={}), native)
        ):
            setup.main()
        return run, native

    def test_complete_opaque_ids_are_accepted_without_registry_calls_or_source_rewrite(
        self,
    ):
        original = self.identity.read_bytes()
        with patch(
            "urllib.request.urlopen",
            side_effect=AssertionError("IDs must not query CFN"),
        ):
            ids = setup.identities(self.identity)
        self.assertEqual(ids, canonical())
        self.assertEqual(self.identity.read_bytes(), original)

    def test_invalid_ids_rejected_before_owner_or_runtime_mutation(self):
        original = canonical()
        invalid = []
        for key, value in (
            ("workspace", "foreign"),
            ("mas_id", ""),
            ("mas_id", " padded"),
            ("mas_id", 3),
            ("mas_id", "bad\u0085control"),
            ("workloads", []),
            ("external_destinations", [{"setting": "PROVIDER", "agent_id": "outside"}]),
        ):
            candidate = deepcopy(original)
            candidate[key] = value
            invalid.append(candidate)
        for reference in (
            "compose:foreign/service:worker",
            f"compose:{setup.PROJECT}/service:unknown",
        ):
            candidate = deepcopy(original)
            candidate["workloads"][1]["workload_ref"] = reference
            invalid.append(candidate)
        candidate = deepcopy(original)
        candidate["workloads"][1] = deepcopy(candidate["workloads"][0])
        invalid.append(candidate)
        candidate = deepcopy(original)
        candidate["workloads"][1]["agent_id"] = "bad\ncontrol"
        invalid.append(candidate)
        candidate = deepcopy(original)
        candidate["workloads"][2]["kind"] = "agent"
        invalid.append(candidate)
        candidate = deepcopy(original)
        candidate["workloads"][0]["mcp_server_id"] = "wrong-kind"
        invalid.append(candidate)
        candidate = deepcopy(original)
        candidate["registry_lookup"] = True
        invalid.append(candidate)
        owner = self.owner.read_bytes()
        for candidate in invalid:
            self.identity.write_text(yaml.safe_dump(candidate))
            for action in ("up", "attach", "build"):
                with self.subTest(action=action, candidate=candidate), patch.object(
                    setup, "persist"
                ) as persist, patch.object(setup, "run") as run, patch.object(
                    setup, "environment"
                ) as environment, patch.dict(
                    os.environ, self.environment, clear=True
                ), patch.object(
                    sys, "argv", ["run-example-mas.py", action]
                ):
                    with self.assertRaises((ValueError, yaml.YAMLError)):
                        setup.main()
                    persist.assert_not_called()
                    run.assert_not_called()
                    environment.assert_not_called()
                    self.assertEqual(self.owner.read_bytes(), owner)

    def test_distinct_agent_roles_cannot_share_one_canonical_agent_id(self):
        ids = canonical()
        ids["workloads"][1]["agent_id"] = ids["workloads"][0]["agent_id"]
        self.identity.write_text(yaml.safe_dump(ids))
        original = self.owner.read_bytes()
        with patch.object(setup, "persist") as persist, patch.object(
            setup, "run"
        ) as run:
            with self.assertRaises(ValueError):
                self.invoke("up", "envoy")
            persist.assert_not_called()
            run.assert_not_called()
        self.assertEqual(self.owner.read_bytes(), original)

    def test_cross_kind_opaque_ids_keep_explicit_resource_kind(self):
        ids = canonical()
        ids["workloads"][2]["mcp_server_id"] = ids["workloads"][0]["agent_id"]
        self.identity.write_text(yaml.safe_dump(ids))
        self.assertEqual(setup.identities(self.identity), ids)

    def test_duplicate_keys_multiple_documents_and_yaml_aliases_are_rejected(self):
        alias = yaml.safe_dump(canonical()).replace(
            "mas_id: owned-existing-mas", "mas_id: &owner owned-existing-mas"
        )
        alias = alias.replace("agent_id: owned-worker", "agent_id: *owner")
        for data in (
            "workspace: default\nworkspace: default\n",
            "---\nworkspace: default\n---\nworkspace: default\n",
            alias,
        ):
            with self.subTest(data=data):
                self.identity.write_text(data)
                with self.assertRaises((ValueError, yaml.YAMLError)):
                    setup.identities(self.identity)

    def test_identity_must_be_absolute_existing_and_bounded(self):
        for identity in (Path("identities.yaml"), self.root / "missing.yaml"):
            with self.subTest(identity=identity), self.assertRaises(ValueError):
                setup.identities(identity)
        self.identity.write_bytes(b" " * (1024 * 1024 + 1))
        with self.assertRaises(ValueError):
            setup.identities(self.identity)

    def test_invalid_image_override_fails_before_persist_or_commands(self):
        original = self.owner.read_bytes()
        with patch.object(setup, "persist") as persist, patch.object(
            setup, "run"
        ) as run:
            with self.assertRaises(ValueError):
                self.invoke("up", "envoy", DEMO_IMAGES="typo")
            persist.assert_not_called()
            run.assert_not_called()
        self.assertEqual(self.owner.read_bytes(), original)

    def test_concurrent_mutation_refuses_before_owner_changes(self):
        original = self.owner.read_bytes()
        with setup.operation_lock(setup.DEMO / '.local'):
            with self.assertRaisesRegex(RuntimeError, 'another demo operation'):
                self.invoke('up', 'envoy')
        self.assertEqual(self.owner.read_bytes(), original)

    def test_readonly_default_uses_recorded_adapter_and_public_runtime_owner(self):
        values, _ = setup.context(self.owner, "envoy")
        setup.persist(self.owner, values)
        original = self.owner.read_bytes()
        run, _ = self.invoke("status", RUNTIME_ENV="/foreign/noa/.env")
        self.assertEqual(self.owner.read_bytes(), original)
        runtime = [
            call
            for call in run.call_args_list
            if str(ROOT / "scripts/demos/docker_cli.py")
            in map(str, call.args) and "check" not in call.args
        ]
        self.assertEqual(len(runtime), 1)
        self.assertEqual(runtime[0].args[2], "status")
        self.assertEqual(runtime[0].args[-2:], ("--owner", str(self.owner)))
        env = runtime[0].kwargs["env"]
        self.assertEqual(env["RUNTIME_ENV"], str(self.owner))
        self.assertEqual(env["RUNTIME_ADAPTER"], "envoy")
        self.assertEqual(env["PYTHON"], sys.executable)

    def test_status_and_down_reuse_captured_scope_when_identity_is_missing(self):
        values, _ = setup.context(self.owner, "envoy")
        setup.persist(self.owner, values)
        self.identity.unlink()
        original = self.owner.read_bytes()
        for action in ("status", "down"):
            with self.subTest(action=action):
                run, _ = self.invoke(action, "envoy")
                runtime = [
                    call
                    for call in run.call_args_list
                    if str(ROOT / "scripts/demos/docker_cli.py")
                    in map(str, call.args) and "check" not in call.args
                ]
                self.assertEqual(len(runtime), 1)
                self.assertEqual(runtime[0].args[2], action)
                self.assertEqual(
                    runtime[0].kwargs["env"]["RUNTIME_ENV"], str(self.owner)
                )
                self.assertEqual(self.owner.read_bytes(), original)

    def test_both_profiles_keep_same_native_ids_and_independent_context(self):
        original = self.identity.read_bytes(), self.owner.read_bytes()
        for adapter in ("envoy", "openshell"):
            with self.subTest(adapter=adapter):
                values, ids = setup.context(self.owner, adapter)
                self.assertEqual(ids, canonical())
                self.assertEqual(values["RUNTIME_IDENTITY_FILE"], str(self.identity))
                self.assertEqual(values["RUNTIME_IDENTITY_RECEIPT"], "")
                self.assertEqual(json.loads(values["RUNTIME_IDENTITY_PROJECTION"]), {})
                self.assertEqual(values["COMPOSE_PROJECT_NAME"], setup.PROJECT)
                self.assertEqual(values["COMPOSE_ENV_FILES"], str(self.owner))
                self.assertEqual(values["COMPOSE_PROJECT_DIRECTORY"], str(DEMO))
                self.assertEqual(
                    values["COMPOSE_FILE"].split(os.pathsep),
                    [
                        str(DEMO / f"compose/compose.{adapter}.yaml"),
                    ],
                )
                self.assertNotIn("/noa/", json.dumps(values))
                self.assertFalse(
                    any(
                        key.startswith(
                            (
                                "AUDIT_JOURNAL_",
                                "AUDIT_PERSISTENCE_",
                                "BFF_GRPC_",
                                "JOURNAL_TLS_",
                            )
                        )
                        for key in values
                    )
                )
        self.assertEqual(
            (self.identity.read_bytes(), self.owner.read_bytes()), original
        )

    @unittest.skipUnless(
        shutil.which("docker"), "Docker Compose CLI required for offline rendering"
    )
    def test_both_profiles_render_without_fake_cfn_or_noa_services(self):
        for adapter in ("envoy", "openshell"):
            with self.subTest(adapter=adapter):
                values, ids = setup.context(self.owner, adapter)
                with patch.object(setup, "OWNER", self.owner):
                    env = setup.environment(values)
                env["DEMO_PLATFORM"] = "linux/arm64"
                env["DOCKER_DEFAULT_PLATFORM"] = "linux/amd64"
                command = [
                    "docker",
                    "compose",
                    "--project-directory",
                    str(DEMO),
                    "--env-file",
                    str(self.owner),
                    "-p",
                    setup.PROJECT,
                    "--profile",
                    adapter,
                ]
                for source in values["COMPOSE_FILE"].split(os.pathsep):
                    command += ["-f", source]
                command += ['-f', str(ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml')]
                command += ["config", "--format", "json"]
                result = subprocess.run(
                    command, env=env, capture_output=True, text=True
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                model = json.loads(result.stdout)
                self.assertEqual(model["name"], setup.PROJECT)
                for service, spec in model['services'].items():
                    if adapter == 'openshell' and service in setup.ROLES:
                        continue
                    self.assertRegex(spec.get('container_name', ''), r'^ioc-(?!scale-).+(?<!-1)$', service)
                dependencies = {
                    "envoy": (
                        "sidecar-installer",
                        "traceparent-wasm-installer",
                        "envoy",
                    ),
                    "openshell": ("openshell-middleware", "openshell-client"),
                }
                for service in dependencies[adapter]:
                    self.assertEqual(
                        model["services"][service]["platform"], "linux/arm64", service
                    )
                self.assertEqual(env["DOCKER_DEFAULT_PLATFORM"], "linux/amd64")
                self.assertTrue(set(setup.ROLES) <= model["services"].keys())
                self.assertFalse(
                    {
                        "ioc-scale-cfn-svc",
                        "ioc-analytics-api",
                        "mediation-core",
                        "postgres",
                        "frontend",
                    }
                    & model["services"].keys()
                )
                self.assertFalse(
                    any(name.startswith("noa") for name in model["services"])
                )
                self.assertEqual(
                    model["services"]["coordinator"]["environment"]["EXAMPLE_ROLE"],
                    "coordinator",
                )
                self.assertEqual(
                    model["services"]["worker"]["environment"]["MCP_SERVER_URL"],
                    "http://mcp:8000/mcp",
                )
                if adapter == "openshell":
                    allowed = {
                        "image",
                        "entrypoint",
                        "command",
                        "environment",
                        "healthcheck",
                        "scale",
                        "deploy",
                        "networks",
                        "depends_on",
                        "profiles",
                        "build",
                        "pull_policy",
                        "ports",
                        "platform",
                    }
                    for role in setup.ROLES:
                        self.assertFalse(
                            set(model["services"][role]) - allowed,
                            (role, set(model["services"][role]) - allowed),
                        )
                    self.assertEqual(
                        model["services"]["coordinator"]["environment"]["HTTP_CA_FILE"],
                        "/run/openshell-supervisor-ca/material/ca-bundle.crt",
                    )

    def test_automatic_identities_keep_receipt_binding_including_equivalent_paths(self):
        automatic = self.root / ".local/automatic/identities.json"
        automatic.parent.mkdir(parents=True)
        automatic.write_text(json.dumps(canonical()))
        automatic.with_name('provisioning-receipt.json').write_text('{}')
        for selected in (automatic, automatic.parent / "../automatic/identities.json"):
            with self.subTest(selected=selected), patch.object(
                setup, "DEMO", self.root
            ):
                values, ids = setup.context(self.owner, "envoy", str(selected))
            self.assertEqual(
                values["RUNTIME_IDENTITY_RECEIPT"],
                str(automatic.with_name("provisioning-receipt.json")),
            )
            self.assertEqual(values["RUNTIME_IDENTITY_FILE"], str(automatic))

    def test_openshell_architecture_mismatch_rejected_before_pause_or_persist(self):
        with self.owner.open("a") as stream:
            stream.write("DEMO_PLATFORM=linux/amd64\n")
        with patch.object(
            setup, "native_platform", return_value="linux/arm64"
        ), patch.object(setup, "pause_controller") as pause, patch.object(
            setup, "persist"
        ) as persist:
            with self.assertRaisesRegex(ValueError, "native.*platform"):
                self.invoke("up", "openshell", DEMO_BUILD="false")
        pause.assert_not_called()
        persist.assert_not_called()

    def test_cf_image_platform_is_not_inherited_by_native_controller(self):
        platform_env = {
            "DOCKER_DEFAULT_PLATFORM": "linux/amd64",
            "COMPOSE_ENV_FILES": "/private/cf.env",
            "COMPOSE_PROJECT_NAME": "foreign-project",
            "PYTHON": sys.executable,
        }
        status = json.dumps(
            {
                "deployments": [
                    {
                        "project": setup.PROJECT,
                        "active": True,
                        "installation_env_valid": True,
                    }
                ]
            }
        )
        native = Mock()
        with patch.dict(
            os.environ, self.environment | {"DEMO_BUILD": "false"}, clear=True
        ), patch.object(
            sys, "argv", ["run-example-mas.py", "up", "--adapter", "envoy"]
        ), patch.object(
            setup, "OWNER", self.owner
        ), patch.object(
            setup, "environment", return_value=platform_env
        ), patch.object(
            setup, "native_installation", return_value=(Mock(), native)
        ) as factory, patch.object(
            setup, "run", return_value=status
        ) as commands:
            setup.main()
        runtime_calls = [c for c in commands.call_args_list
                         if str(ROOT / "scripts/demos/docker_cli.py") in map(str, c.args)
                         and "check" not in c.args]
        self.assertTrue(runtime_calls)
        for call in runtime_calls:
            self.assertNotIn("DOCKER_DEFAULT_PLATFORM", call.kwargs["env"])
            self.assertFalse(
                any(key.startswith("COMPOSE_") for key in call.kwargs["env"])
            )
        self.assertNotIn("DOCKER_DEFAULT_PLATFORM", factory.call_args.args[1])
        self.assertEqual(platform_env["DOCKER_DEFAULT_PLATFORM"], "linux/amd64")

    def test_register_ce_does_not_pause_a_running_openshell_installation(self):
        with patch.object(setup, "pause_controller") as pause, patch.object(
            setup, "native_platform", return_value="linux/arm64"
        ):
            self.invoke("register-ce", "openshell")
        pause.assert_not_called()

    def test_native_images_select_only_the_exact_platform_from_pinned_index(self):
        native = Mock(
            PINS={
                "version": "0.1.6",
                "gateway": "registry/gateway:0.1.6@sha256:" + "a" * 64,
                "sandbox": "registry/sandbox:0.1.6@sha256:" + "b" * 64,
                "supervisor": "registry/supervisor:0.1.6@sha256:" + "c" * 64,
            }
        )
        index = {
            "manifests": [
                {
                    "platform": {"os": "linux", "architecture": "amd64"},
                    "digest": "sha256:" + "d" * 64,
                },
                {
                    "platform": {"os": "linux", "architecture": "arm64"},
                    "digest": "sha256:" + "e" * 64,
                },
            ]
        }
        with patch.object(setup, "run", return_value=json.dumps(index)) as command:
            images = setup.native_images(native, "linux/arm64", {})
        self.assertEqual(len(images), 3)
        self.assertTrue(all(image.endswith("@sha256:" + "e" * 64) for image in images))
        self.assertTrue(
            all(
                call.args[:5] == ("docker", "buildx", "imagetools", "inspect", "--raw")
                for call in command.call_args_list
            )
        )
        with patch.object(
            setup, "run", return_value=json.dumps({"manifests": index["manifests"][:1]})
        ):
            with self.assertRaisesRegex(ValueError, "native platform"):
                setup.native_images(native, "linux/arm64", {})

    def test_native_openshell_platform_comes_from_docker_engine_architecture(self):
        for architecture, expected in [
            ("aarch64", "linux/arm64"),
            ("arm64", "linux/arm64"),
            ("x86_64", "linux/amd64"),
            ("amd64", "linux/amd64"),
        ]:
            with self.subTest(architecture=architecture), patch.object(
                setup, "run", return_value=architecture
            ):
                self.assertEqual(setup.native_platform(), expected)
        with patch.object(setup, "run", return_value="unsupported"):
            with self.assertRaises(ValueError):
                setup.native_platform()

    def test_gateway_shares_project_and_cleanup_removes_only_its_service(self):
        native = setup.module(
            "example_gateway_project_test", DEMO / "openshell/setup.py"
        )
        state = self.root / "openshell"
        state.mkdir()
        (state / "gateway.compose.json").write_text("{}")
        installation = native.Installation(state, {}, {})
        with patch.object(installation, "run") as command:
            installation.down()
        args = list(map(str, command.call_args.args))
        self.assertEqual(args[args.index("-p") + 1], setup.PROJECT)
        self.assertEqual(args[-4:], ["rm", "--stop", "--force", "gateway"])
        self.assertNotIn("down", args)
        self.assertNotIn("--remove-orphans", args)

    def test_foreign_controller_is_not_stopped_for_gateway_bootstrap(self):
        values = {"RUNTIME_CONTROLLER_NAME": setup.PROJECT + "-enforcement-operator"}
        with patch.object(
            setup,
            "run",
            side_effect=[
                "foreign-id",
                json.dumps(
                    [
                        {
                            "Config": {
                                "Labels": {"com.docker.compose.project": "foreign"}
                            },
                            "State": {"Running": True},
                        }
                    ]
                ),
            ],
        ) as command:
            with self.assertRaises(ValueError):
                setup.pause_controller(values)
        self.assertFalse(any("stop" in call.args for call in command.call_args_list))

    def test_network_collision_is_rejected_without_creating_or_modifying_it(self):
        with patch.object(
            setup,
            "run",
            side_effect=[
                setup.PROJECT + "_default\n",
                json.dumps([{"Labels": {"com.docker.compose.project": "foreign"}}]),
            ],
        ) as run:
            with self.assertRaises(ValueError):
                setup.ensure_network({})
        self.assertEqual(run.call_count, 2)
        self.assertFalse(
            any(
                "create" in call.args or "rm" in call.args
                for call in run.call_args_list
            )
        )

    def test_public_dispatch_uses_selected_python_without_reading_noa_owner(self):
        recorder = self.root / "selected-python"
        output = self.root / "dispatch.json"
        recorder.write_text(
            "#!"
            + sys.executable
            + "\nimport json,sys\nfrom pathlib import Path\nPath("
            + repr(str(output))
            + ").write_text(json.dumps(sys.argv[1:]))\n"
        )
        recorder.chmod(0o755)
        result = subprocess.run(
            [
                "bash",
                str(ROOT / "scripts/demos/demo.sh"),
                "example-mas",
                "config",
                "envoy",
                "docker",
            ],
            env={
                "PATH": os.environ["PATH"],
                "PYTHON": str(recorder),
                "DEMO_ENV_FILE": "/missing/noa/.env",
            },
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        arguments = json.loads(output.read_text())
        self.assertEqual(
            arguments[:2],
            [str(ROOT / "demos/docker-compose/example-mas/scripts/run.py"), "config"],
        )
        self.assertEqual(
            dict(zip(arguments[2::2], arguments[3::2])),
            {"--adapter": "envoy", "--infra": "docker"},
        )

    @unittest.skipUnless(
        shutil.which("docker"), "Docker Compose CLI required for offline rendering"
    )
    def test_actual_script_and_make_doctor_render_without_image_override_or_mutation(
        self,
    ):
        original = self.owner.read_bytes(), self.identity.read_bytes()
        entrypoint = ROOT / "demos/docker-compose/example-mas/scripts/run.py"
        commands = (
            [sys.executable, str(entrypoint), "config", "--adapter", "envoy"],
            [
                "make",
                "demo",
                "name=example-mas",
                "adapter=envoy",
                "action=doctor",
                "PYTHON=" + sys.executable,
            ],
        )
        for command in commands:
            with self.subTest(command=command):
                result = subprocess.run(
                    command,
                    cwd=ROOT,
                    env=self.environment,
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("Validated envoy", result.stdout)
                self.assertEqual(
                    (self.owner.read_bytes(), self.identity.read_bytes()), original
                )

    def test_example_rejects_minikube_before_owner_access_or_commands(self):
        with patch.dict(
            os.environ,
            {"PATH": os.environ["PATH"], "EXAMPLE_ENV_FILE": "/missing/owner.env"},
            clear=True,
        ), patch.object(
            sys, "argv", ["run-example-mas.py", "up", "--infra", "mini-kube"]
        ), patch.object(
            setup, "run"
        ) as run:
            with self.assertRaisesRegex(ValueError, "Docker only"):
                setup.main()
            run.assert_not_called()
