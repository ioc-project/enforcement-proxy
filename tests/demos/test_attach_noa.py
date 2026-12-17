# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Attach complete owner identities locally without CFN resource discovery."""
import copy
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("attach_noa_test", ROOT / "scripts/qualification/attach_noa.py")
attach = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(attach)


def owned_identity(adapter):
    roles = [("noa", "owned-caller"), ("noa-moderator", "owned-moderator"), ("noa-schedule-agent", "owned-schedule"),
             ("noa-itinerary-agent", "owned-itinerary"), ("noa-concierge-agent", "owned-concierge")]
    return {"workspace": "default", "mas_id": "owned-existing-mas",
            "workloads": [{"workload_ref": "compose:owned-project/service:" + service, "kind": "agent", "agent_id": member}
                          for service, member in roles] + [{"workload_ref": "compose:owned-project/service:noa-mcp",
                               "kind": "mcp_server", "mcp_server_id": "owned-real-mcp-server"}],
            "external_destinations": [{"setting": "AI_GATEWAY_BASE_URL", "agent_id": "owned-provider"}]}


class AttachNoaTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.source = self.root / "owner-identities.yaml"
        self.output = self.root / "generated"

    def test_owner_yaml_renders_exact_ce_ids_without_network_or_changing_owner_artifact(self):
        original_policy = json.loads((ROOT / "qualification/docker-compose/noa/config/config.json").read_text())
        output_rule, = [rule for rule in original_policy['content_rules'] if rule['evidence'] == 'a2a_response_output']
        self.assertEqual(output_rule['sources'], ['noa-moderator'])
        self.assertCountEqual(output_rule['destinations'], ['noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'])
        original_render = None
        for adapter in ("envoy", "openshell", "envoy"):
            with self.subTest(adapter=adapter):
                source = yaml.safe_dump(owned_identity(adapter)).encode()
                self.source.write_bytes(source)
                with patch("urllib.request.urlopen", side_effect=AssertionError("attach must not read or write CFN")):
                    attach.attach(adapter, self.source, "owned-project", self.output)
                rendered = (self.output / "ce-config.json").read_bytes()
                original_render = original_render or rendered
                self.assertEqual(rendered, original_render)
                policy = json.loads(rendered)
                self.assertEqual(self.source.read_bytes(), source)
                self.assertEqual((self.output / "mas-id").read_text(), "owned-existing-mas\n")
                self.assertFalse((self.output / "identities.json").exists())
                self.assertFalse((self.output / "provisioning-receipt.json").exists())
                by_rule = {rule["id"]: rule for rule in policy["rules"]}
                self.assertEqual(by_rule["NOA_APPROVED_DELEGATION"]["sources"], ["owned-moderator"])
                self.assertEqual(by_rule["NOA_APPROVED_DELEGATION"]["destinations"], ["owned-schedule", "owned-itinerary", "owned-concierge"])
                self.assertEqual(by_rule["NOA_APPROVED_TOOLS"]["destinations"], ["owned-real-mcp-server"])
                self.assertEqual(by_rule["NOA_APPROVED_MODEL"]["destinations"], ["owned-provider"])
                self.assertEqual(by_rule["NOA_INGRESS"]["sources"], ["owned-caller"])
                self.assertEqual(by_rule["NOA_INGRESS"]["destinations"], ["owned-moderator"])
                for before, after in zip(original_policy["content_rules"], policy["content_rules"], strict=True):
                    self.assertEqual(after["id"], before["id"])
                    self.assertEqual(after["pattern"], before["pattern"])
                    self.assertEqual(after["reason"], before["reason"])

    def test_retry_preserves_file_binds_when_ce_inputs_are_unchanged(self):
        self.source.write_text(json.dumps(owned_identity("envoy")))
        attach.attach("envoy", self.source, "owned-project", self.output)
        files = [self.output / name for name in ("ce-config.json", "mas-id")]
        before = [(path.stat().st_ino, path.read_bytes()) for path in files]

        attach.attach("envoy", self.source, "owned-project", self.output)

        self.assertEqual([(path.stat().st_ino, path.read_bytes()) for path in files], before)

    def test_missing_roles_conflicts_or_wrong_project_fail_before_artifact_writes(self):
        complete = owned_identity("envoy")
        missing = copy.deepcopy(complete); missing["workloads"].pop()
        conflict = copy.deepcopy(complete); conflict["external_destinations"][0]["agent_id"] = "owned-caller"
        for data, project in (({"mas_id": "owner-known-mas"}, "owned-project"), (missing, "owned-project"),
                              (conflict, "owned-project"), (complete, "another-project")):
            with self.subTest(data=data, project=project):
                self.source.write_text(json.dumps(data))
                with patch("urllib.request.urlopen", side_effect=AssertionError("no CFN inference")), self.assertRaises(ValueError):
                    attach.attach("envoy", self.source, project, self.output)
                self.assertFalse(self.output.exists())


if __name__ == "__main__":
    unittest.main()
