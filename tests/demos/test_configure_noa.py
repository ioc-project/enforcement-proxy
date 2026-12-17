# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Protected demo installation environment keeps owner secrets as literal data."""
import importlib.util
import json
import os
from pathlib import Path
import re
import stat
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("configure_noa_test", ROOT / "scripts/qualification/configure_noa.py")
configure = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(configure)


class ConfigureNoaTest(unittest.TestCase):
    def test_demo_uses_only_cfn_audit_configuration(self):
        with patch.dict(os.environ, {}, clear=True):
            context = configure.configure(self.owner, self.repo, self.cf, 'envoy', preview=True)
        self.assertFalse(any(key.startswith(('AUDIT_JOURNAL_', 'BFF_')) for key in context))
        self.assertNotIn('AUDIT_PERSISTENCE_MODE', context)

    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name).resolve()
        self.repo = self.root / "repo with ' quote"
        self.cf = self.root / "native fabric"
        self.demo = self.repo / "qualification/docker-compose/noa"
        (self.demo / "compose").mkdir(parents=True)
        self.cf.mkdir()
        (self.demo / "cf-contract.json").write_text(json.dumps({"project": "owned-noa-project"}))
        self.owner = self.demo / ".env"
        self.owner.write_text("# Owner installation policy\n")

    def run_configure(self, adapter="envoy", **options):
        with patch.dict(os.environ, {}, clear=True):
            configure.configure(self.owner, self.repo, self.cf, adapter, **options)

    def test_shared_owner_state_and_existing_native_override_are_preserved(self):
        override = self.root / "persistent-override.yaml"
        override.write_text("services: {}\n")
        shared = self.root / "shared-controller-state"
        native = os.pathsep.join(str(path) for path in (self.cf / "docker-compose.yml", self.demo / "compose/compose.yaml",
                                      self.demo / "compose/compose.envoy.yaml", override))
        self.owner.write_text("RUNTIME_ADAPTER=envoy\nRUNTIME_STATE_DIRECTORY='" + str(shared) + "'\nCOMPOSE_FILE='" + native.replace("'", "\\'") + "'\n")
        with patch.dict(os.environ, {}, clear=True):
            context = configure.configure(self.owner, self.repo, self.cf, "envoy", preview=True)
        self.assertEqual(context["RUNTIME_STATE_DIRECTORY"], str(shared))
        self.assertEqual(context["COMPOSE_FILE"].split(os.pathsep)[-1], str(override))
        self.assertFalse(shared.exists())

    def test_controller_uses_the_same_owner_prefix_as_demo_containers(self):
        self.owner.write_text("DEMO_CONTAINER_PREFIX=team-noa\n")
        with patch.dict(os.environ, {}, clear=True):
            context = configure.configure(self.owner, self.repo, self.cf, "envoy", preview=True)
        self.assertEqual(context["RUNTIME_CONTROLLER_NAME"], "team-noa-enforcement-operator")
        self.assertEqual(context["DEMO_CONTAINER_PREFIX"], "team-noa")

    def test_preview_computes_native_context_without_changing_owner_or_creating_state(self):
        original = self.owner.read_bytes()
        with patch.dict(os.environ, {}, clear=True):
            context = configure.configure(self.owner, self.repo, self.cf, "envoy", images="pull", preview=True)
        self.assertEqual(context["RUNTIME_ADAPTER"], "envoy")
        self.assertEqual(context["RUNTIME_IMAGES"], "pull")
        self.assertEqual(context["RUNTIME_CONTROLLER_NAME"], "ioc-noa-enforcement-operator")
        self.assertEqual(context["RUNTIME_CONTROLLER_PROJECT"], "owned-noa-project")
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertFalse((self.demo / ".local").exists())

    def test_compose_environment_uses_literal_owner_values_over_inherited_process_exports(self):
        self.owner.write_text("AI_GATEWAY_API_KEY='owner $KEY\nsecond line'\nAI_GATEWAY_BASE_URL='https://owner/v1'\n")
        (self.cf / ".env").write_text("CFN_NAME=cf-owner\nAI_GATEWAY_API_KEY=cf-secret\n")
        (self.demo / "compose/compose.envoy.yaml").write_text("services: {app: {image: '${DEMO_MAS_IMAGE}', environment: {MISSING: '${UNDECLARED_PROVIDER_KEY}'}}}\n")
        with patch.dict(os.environ, {}, clear=True):
            context = configure.configure(self.owner, self.repo, self.cf, "envoy", preview=True)
        actual = configure.execution_environment(self.owner, self.cf, context, {
            "PATH": "/trusted/tools", "AI_GATEWAY_API_KEY": "stale-export", "AI_GATEWAY_BASE_URL": "https://stale/v1",
            "UNDECLARED_PROVIDER_KEY": "hidden-export", "DEMO_CE_CONFIG_FILE": "/wrong/config", "SIDECAR_IMAGE": "qualified:owned"})
        self.assertEqual(actual["AI_GATEWAY_API_KEY"], "owner $KEY\nsecond line")
        self.assertEqual(actual["AI_GATEWAY_BASE_URL"], "https://owner/v1")
        self.assertEqual(actual["CFN_NAME"], "cf-owner")
        self.assertEqual(actual["DEMO_CE_CONFIG_FILE"], context["DEMO_CE_CONFIG_FILE"])
        self.assertEqual(actual["SIDECAR_IMAGE"], "qualified:owned")
        self.assertNotIn("UNDECLARED_PROVIDER_KEY", actual)
        self.assertEqual(actual["PATH"], "/trusted/tools")

    def test_ce_service_generation_tracks_live_inputs_and_preserves_unchanged_adapter_switches(self):
        def context(adapter="envoy"):
            with patch.dict(os.environ, {}, clear=True):
                return configure.configure(self.owner, self.repo, self.cf, adapter, preview=True)
        self.assertEqual(context()["DEMO_CE_INPUT_DIGEST"], "unconfigured")
        generated = self.demo / ".local/automatic"
        generated.mkdir(parents=True)
        policy, identity = generated / "ce-config.json", generated / "mas-id"
        policy.write_text('{"rules": []}\n')
        identity.write_text("first-mas\n")
        original = context()["DEMO_CE_INPUT_DIGEST"]
        # Atomic attach may replace the bind source inode even with identical bytes.
        replacement = generated / "replacement.json"
        replacement.write_bytes(policy.read_bytes())
        replacement.replace(policy)
        self.assertEqual(context("envoy")["DEMO_CE_INPUT_DIGEST"], original)
        policy.write_text('{"rules": [{"id": "changed"}]}\n')
        changed_policy = context()["DEMO_CE_INPUT_DIGEST"]
        self.assertNotEqual(changed_policy, original)
        identity.write_text("second-mas\n")
        changed_identity = context()["DEMO_CE_INPUT_DIGEST"]
        self.assertNotEqual(changed_identity, changed_policy)
        self.owner.write_text("DEMO_CE_INPUT_DIGEST=stale-export\n")
        self.assertEqual(context()["DEMO_CE_INPUT_DIGEST"], changed_identity)
        self.run_configure("envoy")
        persisted = configure.load([self.owner])
        self.assertEqual(persisted["DEMO_CE_INPUT_DIGEST"], changed_identity)
        (self.cf / ".env").write_text("")
        environment = configure.execution_environment(self.owner, self.cf, context("envoy"),
                                                        {"DEMO_CE_INPUT_DIGEST": "stale-process-export"})
        self.assertEqual(environment["DEMO_CE_INPUT_DIGEST"], changed_identity)
        compose = (ROOT / "qualification/docker-compose/noa/compose/compose.yaml").read_text()
        self.assertIn("ioc.cisco.com/demo-ce-input-digest: ${DEMO_CE_INPUT_DIGEST:-unconfigured}", compose)

    def test_literal_multiline_secrets_and_unrelated_owner_bytes_are_preserved(self):
        marker = self.root / "must-not-exist"
        original = ("# Keep comments and spacing exactly\n"
                    "AI_GATEWAY_API_KEY='literal $TOKEN `whoami` #value'\n"
                    "PRIVATE_KEY='first line\n$(touch " + str(marker) + ")\nlast line'\n"
                    "export CUSTOM_VALUE = ' escaped \\' quote ' # comment\n\n")
        self.owner.write_text(original + "RUNTIME_ADAPTER='old\nmultiline value'\n")
        self.run_configure()
        actual = self.owner.read_text()
        self.assertIn(original.rstrip("\n"), actual)
        values = configure.load([self.owner])
        self.assertEqual(values["AI_GATEWAY_API_KEY"], "literal $TOKEN `whoami` #value")
        self.assertEqual(values["PRIVATE_KEY"], "first line\n$(touch " + str(marker) + ")\nlast line")
        self.assertEqual(values["CUSTOM_VALUE"], " escaped ' quote ")
        self.assertFalse(marker.exists())
        self.assertNotIn("multiline value", actual)
        self.assertEqual(stat.S_IMODE(self.owner.stat().st_mode), 0o600)

    def test_existing_owner_line_endings_and_multiline_secret_bytes_are_preserved(self):
        original = b"# owner CRLF\r\nPRIVATE_KEY='first\r\nsecond $LITERAL\r\nthird'\r\n"
        self.owner.write_bytes(original + b"RUNTIME_ADAPTER='old'\r\n")
        self.run_configure()
        self.assertTrue(self.owner.read_bytes().startswith(original))

    def test_repeated_adapter_updates_preserve_one_authoritative_assignment(self):
        self.owner.write_text("# policy\nRUNTIME_IMAGES='pull'\nDEMO_MAS_IMAGE='registry.example/noa:owned'\n"
                              "OWNER_DATA_DIRECTORY='/owned/data'\nRUNTIME_ADAPTER='envoy'\nRUNTIME_ADAPTER='envoy'\n")
        self.run_configure("envoy")
        first = self.owner.read_bytes()
        self.run_configure("envoy")
        self.assertEqual(self.owner.read_bytes(), first)
        values = configure.load([self.owner])
        self.assertEqual(values["RUNTIME_ADAPTER"], "envoy")
        self.assertEqual(values["RUNTIME_IMAGES"], "pull")
        self.assertEqual(values["DEMO_MAS_IMAGE"], "registry.example/noa:owned")
        self.assertEqual(values["OWNER_DATA_DIRECTORY"], "/owned/data")
        self.assertEqual(len(re.findall(r"^RUNTIME_ADAPTER=", self.owner.read_text(), re.MULTILINE)), 1)
        self.run_configure("envoy", images="local")
        values = configure.load([self.owner])
        self.assertEqual(values["RUNTIME_ADAPTER"], "envoy")
        self.assertEqual(values["RUNTIME_IMAGES"], "local")
        self.assertEqual(values["DEMO_IDENTITY_DIRECTORY"], str(self.demo / ".local/automatic"))

    def test_native_context_and_explicit_owner_identity_keep_exact_paths(self):
        identity = self.root / "owner identity.yaml"
        identity.write_text("workspace: default\nmas_id: owned\nworkloads: []\n")
        override = self.root / "owner override.yaml"
        override.write_text("services: {}\n")
        with patch.dict(os.environ, {"DEMO_COMPOSE_OVERRIDE": str(override)}, clear=True):
            configure.configure(self.owner, self.repo, self.cf, "envoy", identity=identity)
        values = configure.load([self.owner])
        self.assertEqual(values["RUNTIME_IDENTITY_FILE"], str(identity))
        self.assertEqual(values["COMPOSE_PROJECT_NAME"], "owned-noa-project")
        self.assertEqual(values["COMPOSE_FILE"].split(os.pathsep), [str(self.cf / "docker-compose.yml"),
                         str(self.demo / "compose/compose.yaml"), str(self.demo / "compose/compose.envoy.yaml"), str(override)])
        self.assertEqual(values["COMPOSE_ENV_FILES"], str(self.cf / ".env"))
        self.assertEqual(values["DEMO_CE_CONFIG_FILE"], str(self.demo / ".local/external/ce-config.json"))
        self.assertEqual(values["RUNTIME_IDENTITY_RECEIPT"], "")
        self.assertEqual(values["DEMO_PROXY_ROOT"], str(self.repo))
        self.assertFalse((self.demo / ".local/automatic/setup.json").exists())
        self.assertFalse((self.demo / ".local/automatic/identities.json").exists())
        self.assertFalse((self.demo / ".local/automatic").exists())

    def test_owner_identity_is_retained_across_adapter_selection(self):
        identity = self.root / "existing owner.yaml"
        identity.write_text("workspace: default\nmas_id: owned\n")
        self.run_configure("envoy", identity=identity)
        for adapter in ("envoy", "envoy"):
            self.run_configure(adapter)
            values = configure.load([self.owner])
            self.assertEqual(values["RUNTIME_IDENTITY_FILE"], str(identity))
            self.assertEqual(values["DEMO_IDENTITY_DIRECTORY"], str(self.demo / ".local/external"))
            self.assertEqual(values["RUNTIME_IDENTITY_RECEIPT"], "")

    def test_invalid_policy_or_missing_identity_leaves_owner_unchanged(self):
        original = self.owner.read_bytes()
        for options in ({"adapter": "unknown"}, {"images": "invalid"}, {"identity": self.root / "missing.yaml"}):
            with self.subTest(options=options), self.assertRaises((ValueError, OSError)):
                self.run_configure(**options)
            self.assertEqual(self.owner.read_bytes(), original)


if __name__ == "__main__":
    unittest.main()
