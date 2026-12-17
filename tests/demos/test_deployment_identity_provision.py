# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Fresh demo provisioning, distinct from runtime identity reconciliation."""
import copy
import contextlib
import fcntl
import importlib.util
import io
import json
import stat
import tempfile
import unittest
import uuid
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from unittest import mock


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "qualification/docker-compose/noa/bootstrap/provision.py"
SPEC = importlib.util.spec_from_file_location("noa_identity_provision", SCRIPT)
provision = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(provision)
CONFIG = json.loads((ROOT / "qualification/docker-compose/noa/config/bootstrap.json").read_text())


class ManagementFixture:
    """The real helper calls run against exact management API request shapes."""
    base = "http://management.invalid:9000"

    def __init__(self):
        self.calls = []
        self.created = []
        self.detail = None
        self.fail_creation_response = False
        self.fail_detail = False
        self.fail_association = False
        self.rewrite_agent = False
        self.extra_mcp = False

    def call(self, path, method="GET", body=None, accept=()):
        self.calls.append((method, path, copy.deepcopy(body)))
        collection = "/api/workspaces/workspace-id/multi-agentic-systems"
        if (method, path) == ("GET", "/api/workspaces"):
            return {"workspaces": [{"id": "workspace-id", "name": "Default Workspace", "cfn_id": "cfn-id"}]}
        if (method, path) == ("GET", "/api/cognition-fabric-nodes"):
            return {"nodes": [{"id": "cfn-id", "name": "fixture", "status": "online"}]}
        if (method, path) == ("POST", collection):
            if set(body) != {"name", "description", "agents", "mcp_servers"}:
                raise AssertionError(f"wrong MAS create shape: {body}")
            if any(set(agent) != {"agent_id", "name"} for agent in body["agents"]):
                raise AssertionError("agent request must retain explicit canonical IDs")
            if len(body["mcp_servers"]) != 1 or set(body["mcp_servers"][0]) != {"name", "transport", "config"}:
                raise AssertionError("MCP record must be created without an invented ID")
            self.created.append(copy.deepcopy(body))
            self.detail = {"id": "fresh-mas-id", "name": body["name"], "agents": copy.deepcopy(body["agents"]),
                           "mcp_servers": [{"id": "server-generated-mcp-id", **copy.deepcopy(body["mcp_servers"][0])}]}
            if self.rewrite_agent:
                self.detail["agents"][0]["agent_id"] = "rewritten-agent-id"
            if self.extra_mcp:
                self.detail["mcp_servers"].append({"id": "unrequested-server", "name": "other"})
            if self.fail_creation_response:
                raise provision.bootstrap.Pending("server created MAS, response lost")
            return {"id": self.detail["id"], "name": self.detail["name"]}
        if (method, path) == ("GET", collection + "/fresh-mas-id"):
            if self.fail_detail:
                raise provision.bootstrap.Pending("detail temporarily unavailable")
            return copy.deepcopy(self.detail)
        if (method, path) == ("GET", "/api/cognition-engines"):
            return {"cognition_engines": [] if self.fail_association else [{"id": "ce-id", "ce_type": CONFIG["ce_type"],
                    "enforcing_url": CONFIG["ce_address"], "cfn_id": "cfn-id", "status": "online"}]}
        if (method, path) == ("POST", collection + "/fresh-mas-id/cognition-engines"):
            if body != {"ce_id": "ce-id"} or accept != (409,):
                raise AssertionError("wrong CE association")
            return {}
        raise AssertionError(f"unscoped or unexpected management call: {method} {path}")


class ProvisionHTTPTest(unittest.TestCase):
    def test_real_http_client_preserves_api_create_and_exact_detail_response_shapes(self):
        fixture = ManagementFixture()
        class Handler(BaseHTTPRequestHandler):
            def handle_api(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"]))) if self.command == "POST" else None
                result = fixture.call(self.path, self.command, body, (409,) if self.path.endswith("/cognition-engines") else ())
                raw = json.dumps(result).encode()
                self.send_response(201 if self.command == "POST" else 200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)
            do_GET = do_POST = handle_api
            def log_message(self, *args):
                pass
        server = HTTPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": .01}, daemon=True)
        thread.start()
        try:
            with tempfile.TemporaryDirectory() as directory:
                api = provision.bootstrap.Management(f"http://127.0.0.1:{server.server_port}")
                self.assertEqual(provision.provision(api, CONFIG, "wire-test", directory, timeout=0), "fresh-mas-id")
                identities = json.loads((Path(directory) / "identities.json").read_text())
                self.assertEqual(identities["workloads"][-1]["mcp_server_id"], "server-generated-mcp-id")
                self.assertEqual(len(fixture.created), 1)
        finally:
            server.shutdown()
            server.server_close()
            thread.join()


class DeploymentArtifactTest(unittest.TestCase):
    def test_complete_owned_artifact_uses_exact_references_and_keeps_mcp_kind(self):
        sys.path.insert(0, str(ROOT / "qualification/docker-compose/noa/verification"))
        import deployment_identity
        with tempfile.TemporaryDirectory() as directory:
            api = ManagementFixture()
            provision.provision(api, CONFIG, "fresh-noa", directory, timeout=0)
            identity = deployment_identity.load_deployment_identity("envoy", Path(directory) / "identities.json", project="fresh-noa")
            self.assertEqual(identity.mas_id, "fresh-mas-id")
            self.assertEqual(identity.route("noa-schedule-agent", "noa-mcp")[1], "server-generated-mcp-id")
            self.assertTrue(identity.matches({"masId": "fresh-mas-id", "sourceAgentId": identity.route("noa-schedule-agent", "noa-mcp")[0],
                                             "destinationAgentId": "server-generated-mcp-id"}, "noa-schedule-agent", "noa-mcp"))
            with self.assertRaises(ValueError):
                deployment_identity.load_deployment_identity("envoy", Path(directory) / "identities.json", project="another")

    def test_canonical_yaml_is_accepted_but_duplicate_fields_are_rejected(self):
        sys.path.insert(0, str(ROOT / "qualification/docker-compose/noa/verification"))
        import deployment_identity
        import yaml
        with tempfile.TemporaryDirectory() as directory:
            provision.provision(ManagementFixture(), CONFIG, "fresh-noa", directory, timeout=0)
            path = Path(directory) / "owner-identities.yaml"
            original = json.loads((Path(directory) / "identities.json").read_text())
            path.write_text(yaml.safe_dump(original))
            self.assertEqual(deployment_identity.load_deployment_identity("envoy", path, project="fresh-noa").mas_id, "fresh-mas-id")
            aliased = yaml.safe_dump(original).replace('mas_id: fresh-mas-id', 'mas_id: &canonical fresh-mas-id')
            aliased = aliased.replace('agent_id: ' + original['workloads'][0]['agent_id'],
                                      'agent_id: *canonical', 1)
            for text in ("mas_id: first\nmas_id: second\nworkloads: []\n", "---\nmas_id: one\n---\nmas_id: two\n", aliased):
                path.write_text(text)
                with self.assertRaises(ValueError):
                    deployment_identity.load_deployment_identity("envoy", path, project="fresh-noa")

    def test_incomplete_malformed_or_conflicting_artifact_is_never_inferred(self):
        sys.path.insert(0, str(ROOT / "qualification/docker-compose/noa/verification"))
        import deployment_identity
        with tempfile.TemporaryDirectory() as directory:
            provision.provision(ManagementFixture(), CONFIG, "fresh-noa", directory, timeout=0)
            path = Path(directory) / "identities.json"
            original = json.loads(path.read_text())
            mutations = []
            incomplete = copy.deepcopy(original); incomplete["workloads"].pop(); mutations.append(incomplete)
            duplicate = copy.deepcopy(original); duplicate["workloads"].append(duplicate["workloads"][0]); mutations.append(duplicate)
            extra = copy.deepcopy(original); extra["workloads"].append({"workload_ref": "compose:fresh-noa/service:shadow", "kind": "agent", "agent_id": "shadow"}); mutations.append(extra)
            wrong = copy.deepcopy(original); wrong["workloads"][0]["mcp_server_id"] = "wrong"; mutations.append(wrong)
            provider = copy.deepcopy(original); provider["external_destinations"][0]["agent_id"] = provider["workloads"][0]["agent_id"]; mutations.append(provider)
            unknown = copy.deepcopy(original); unknown["registry_lookup"] = True; mutations.append(unknown)
            for value in mutations:
                path.write_text(json.dumps(value))
                with self.subTest(value=value), self.assertRaises(ValueError):
                    deployment_identity.load_deployment_identity("envoy", path, project="fresh-noa")


class DeploymentIdentityProvisionTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.output = Path(self.directory.name) / "provisioned"
        self.management = ManagementFixture()

    def run_provision(self, **options):
        return provision.provision(self.management, CONFIG, "fresh-noa", self.output, timeout=0, **options)

    def read(self, name):
        return json.loads((self.output / name).read_text())

    def test_adapter_switch_reuses_one_mas_and_byte_identical_canonical_artifacts(self):
        import deployment_identity
        canonical = None
        policy_inode = None
        for adapter in ("envoy", "openshell", "envoy"):
            self.assertEqual(self.run_provision(adapter=adapter), "fresh-mas-id")
            current = {name: (self.output / name).read_bytes() for name in ("identities.json", "mas-id", "ce-config.json")}
            canonical = canonical or current
            self.assertEqual(current, canonical)
            policy_inode = policy_inode or (self.output / "ce-config.json").stat().st_ino
            self.assertEqual((self.output / "ce-config.json").stat().st_ino, policy_inode)
            receipt = self.read("provisioning-receipt.json")
            self.assertEqual(receipt["version"], 2)
            self.assertNotIn("adapter", receipt)
            self.assertEqual(set(receipt["artifact_hashes"]), {"identities.json", "mas-id"})
            expected = deployment_identity.load_deployment_identity(adapter, self.output / "identities.json", project="fresh-noa")
            self.assertEqual(expected.route("noa-planner", "noa-moderator")[0], expected.route("noa-planner", "noa-moderator")[1])
            self.assertNotEqual(expected.route("noa-caller", "noa-moderator")[0], expected.route("noa-caller", "noa-moderator")[1])
            rules = {rule["id"]: rule for rule in self.read("ce-config.json")["rules"]}
            self.assertEqual(rules["NOA_INGRESS"]["sources"], [receipt["identity_map"]["noa-caller"]])
        self.assertEqual(len(self.management.created), 1)

    def test_adapter_switch_rejects_tampered_identity_without_recreating_mas(self):
        self.run_provision(adapter="envoy")
        (self.output / "identities.json").write_text("{}")
        with self.assertRaisesRegex(provision.ProvisioningError, "authoritative identity"):
            self.run_provision(adapter="envoy")
        self.assertEqual(len(self.management.created), 1)

    def test_old_adapter_scoped_receipt_is_rejected_without_creation_or_adoption(self):
        self.run_provision()
        receipt = self.read("provisioning-receipt.json")
        receipt["version"] = 1
        (self.output / "provisioning-receipt.json").write_text(json.dumps(receipt))
        self.management.calls.clear()
        with self.assertRaisesRegex(provision.ProvisioningError, "receipt is invalid"):
            self.run_provision(adapter="envoy")
        self.assertEqual(self.management.calls, [])
        self.assertEqual(len(self.management.created), 1)

    def test_ambiguous_creation_can_recover_exact_id_after_adapter_selection_changes(self):
        self.management.fail_creation_response = True
        with self.assertRaisesRegex(provision.ProvisioningError, "unknown"):
            self.run_provision(adapter="envoy")
        with self.assertRaisesRegex(provision.ProvisioningError, "recover-mas-id"):
            self.run_provision(adapter="envoy")
        self.management.fail_creation_response = False
        self.assertEqual(self.run_provision(adapter="envoy", recover_mas_id="fresh-mas-id"), "fresh-mas-id")
        self.assertEqual(len(self.management.created), 1)
        self.assertEqual(len(self.read("identities.json")["workloads"]), 6)

    def test_deferred_association_cannot_overwrite_existing_tampered_identity(self):
        self.run_provision(defer_ce_association=True)
        (self.output / "identities.json").write_text("{}")
        with self.assertRaisesRegex(provision.ProvisioningError, "authoritative identity"):
            self.run_provision(adapter="envoy")
        self.assertEqual((self.output / "identities.json").read_text(), "{}")
        self.assertEqual(len(self.management.created), 1)

    def test_duplicate_current_ce_is_ambiguous_without_association(self):
        original = self.management.call
        def duplicate(path, *args, **kwargs):
            result = original(path, *args, **kwargs)
            if path == "/api/cognition-engines":
                result["cognition_engines"].append({**result["cognition_engines"][0], "id": "other-ce"})
            return result
        self.management.call = duplicate
        with self.assertRaises(provision.ProvisioningError):
            self.run_provision()
        self.assertFalse(any(path.endswith("/cognition-engines") and method == "POST" for method, path, _ in self.management.calls))

    def test_stable_platform_origin_survives_new_port_forward_without_recreation(self):
        origin = "kubernetes:owned-context/namespace:travel/service:ioc-scale-cf-mgmt-svc:9000"
        self.run_provision(management_origin=origin)
        self.management.base = "http://127.0.0.1:43210"
        self.assertEqual(self.run_provision(management_origin=origin), "fresh-mas-id")
        self.assertEqual(len(self.management.created), 1)
        self.management.calls.clear()
        with self.assertRaises(provision.ProvisioningError):
            self.run_provision(management_origin=origin.replace("owned-context", "different-context"))
        self.assertEqual(self.management.calls, [])

    def test_platform_supplied_ce_template_is_rendered_and_bound_to_receipt(self):
        template = Path(self.directory.name) / "kubernetes-policy.json"
        template.write_text(json.dumps({"rules": [{"sources": ["noa-moderator"], "destinations": ["noa-mcp"], "reason": "keep noa-mcp"}]}))
        self.run_provision(ce_template_path=template)
        receipt = self.read("provisioning-receipt.json")
        rule = self.read("ce-config.json")["rules"][0]
        self.assertEqual(rule, {"sources": [receipt["identity_map"]["noa-moderator"]],
                                "destinations": ["server-generated-mcp-id"], "reason": "keep noa-mcp"})
        template.write_text(json.dumps({"rules": []}))
        self.management.calls.clear()
        with self.assertRaises(provision.ProvisioningError):
            self.run_provision(ce_template_path=template)
        self.assertEqual(self.management.calls, [])

    def test_kubernetes_emits_exact_namespace_and_deployment_owners(self):
        provision.provision(self.management, CONFIG, None, self.output, timeout=0,
                            platform="kubernetes", namespace="travel", adapter="envoy")
        identity = self.read("identities.json")
        self.assertEqual({w["workload_ref"] for w in identity["workloads"]}, {
            "kubernetes:travel/Deployment:noa",
            "kubernetes:travel/Deployment:noa-schedule-agent", "kubernetes:travel/Deployment:noa-itinerary-agent",
            "kubernetes:travel/Deployment:noa-concierge-agent", "kubernetes:travel/Deployment:noa-mcp"})
        moderator = next(w for w in identity["workloads"] if w["workload_ref"] == "kubernetes:travel/Deployment:noa")
        receipt = self.read("provisioning-receipt.json")
        self.assertEqual(moderator["agent_id"], receipt["identity_map"]["noa-moderator"])
        self.assertNotIn("noa-caller", receipt["identity_map"])

    def test_explicit_exact_id_recovery_never_reposts_lost_creation(self):
        self.management.fail_creation_response = True
        with self.assertRaisesRegex(provision.ProvisioningError, "unknown"):
            self.run_provision()
        self.management.fail_creation_response = False
        self.assertEqual(self.run_provision(recover_mas_id="fresh-mas-id"), "fresh-mas-id")
        self.assertEqual(len(self.management.created), 1)
        self.assertEqual(self.read("provisioning-receipt.json")["state"], "complete")

    def test_workspace_is_fixed_default_without_display_name_lookup(self):
        self.run_provision()
        self.assertEqual(self.read("identities.json")["workspace"], "default")

    def test_envoy_provisions_distinct_canonical_caller_and_moderator(self):
        self.assertEqual(self.run_provision(adapter="envoy"), "fresh-mas-id")
        receipt = self.read("provisioning-receipt.json")
        identity = self.read("identities.json")
        by_service = {item["workload_ref"].split("/service:")[1]: item for item in identity["workloads"]}
        self.assertEqual(by_service["noa"]["agent_id"], receipt["identity_map"]["noa-caller"])
        self.assertEqual(by_service["noa-moderator"]["agent_id"], receipt["identity_map"]["noa-moderator"])
        self.assertNotEqual(by_service["noa"]["agent_id"], by_service["noa-moderator"]["agent_id"])
        self.assertNotIn("noa-planner", receipt["identity_map"])
        self.assertNotIn("noa-planner", json.dumps(self.read("ce-config.json")))
        self.assertEqual(len(self.management.created[0]["agents"]), 6)
        self.run_provision(adapter="envoy")
        self.assertEqual(len(self.management.created), 1)

    def test_creates_fresh_agent_and_real_mcp_records_and_atomic_identity_artifacts(self):
        self.assertEqual(self.run_provision(), "fresh-mas-id")
        request = self.management.created[0]
        self.assertTrue(request["name"].startswith(CONFIG["mas_name"] + "-"))
        uuid.UUID(request["name"][len(CONFIG["mas_name"]) + 1:])
        self.assertEqual(len(request["agents"]), 6)
        ids = [agent["agent_id"] for agent in request["agents"]]
        self.assertEqual(len(set(ids)), 6)
        for agent_id in ids:
            self.assertEqual(uuid.UUID(agent_id).version, 4)
        self.assertEqual(request["mcp_servers"][0]["transport"], "streamable-http")
        self.assertEqual(request["mcp_servers"][0]["config"], {"url": "http://noa-mcp:8001/mcp"})
        identity = self.read("identities.json")
        self.assertEqual(identity["workspace"], "default")
        self.assertEqual(identity["mas_id"], "fresh-mas-id")
        self.assertEqual({w["workload_ref"] for w in identity["workloads"]}, {
            "compose:fresh-noa/service:noa", "compose:fresh-noa/service:noa-moderator", "compose:fresh-noa/service:noa-schedule-agent",
            "compose:fresh-noa/service:noa-itinerary-agent", "compose:fresh-noa/service:noa-concierge-agent",
            "compose:fresh-noa/service:noa-mcp"})
        mcp = next(w for w in identity["workloads"] if w["kind"] == "mcp_server")
        self.assertEqual(mcp, {"workload_ref": "compose:fresh-noa/service:noa-mcp", "kind": "mcp_server",
                               "mcp_server_id": "server-generated-mcp-id"})
        self.assertEqual(identity["external_destinations"], [{"setting": "AI_GATEWAY_BASE_URL", "agent_id": ids[5]}])
        self.assertEqual((self.output / "mas-id").read_text(), "fresh-mas-id\n")
        receipt = self.read("provisioning-receipt.json")
        self.assertEqual(receipt["state"], "complete")
        self.assertEqual(receipt["mas_id"], "fresh-mas-id")
        self.assertEqual(receipt["workspace_id"], "workspace-id")
        self.assertEqual(receipt["identity_map"]["noa-mcp"], "server-generated-mcp-id")
        self.assertEqual(sum(method == "GET" and path.endswith("/fresh-mas-id") for method, path, _ in self.management.calls), 1)
        for name in ("identities.json", "ce-config.json", "mas-id", "provisioning-receipt.json"):
            self.assertEqual(stat.S_IMODE((self.output / name).stat().st_mode), 0o644,
                             "nonsecret artifacts must be readable by mounted demo processes")

    def test_ce_rewrites_exact_identity_values_and_keeps_other_rule_semantics(self):
        self.run_provision()
        old = json.loads((ROOT / "qualification/docker-compose/noa/config/config.json").read_text())
        new = self.read("ce-config.json")
        mapping = self.read("provisioning-receipt.json")["identity_map"]
        mapping["noa-planner"] = mapping["noa-moderator"]
        self.assertIn("NOA_INGRESS", {rule["id"] for rule in new["rules"]})
        for group in ("rules", "content_rules"):
            previous_by_id = {rule["id"]: rule for rule in old[group]}
            for rewritten in new[group]:
                previous = previous_by_id[rewritten["id"]]
                for key, value in previous.items():
                    if key in ("sources", "destinations"):
                        self.assertEqual(rewritten[key], [mapping[item] for item in value])
                    else:
                        self.assertEqual(rewritten[key], value)
        sentinel = {"sources": ["noa-mcp"], "destinations": ["prefix-noa-mcp"], "reason": "noa-mcp", "pattern": "noa-mcp"}
        self.assertEqual(provision.render_ce(sentinel, {"noa-mcp": "canonical"}),
                         {"sources": ["canonical"], "destinations": ["prefix-noa-mcp"], "reason": "noa-mcp", "pattern": "noa-mcp"})

    def test_remaining_unmapped_demo_policy_role_is_rejected(self):
        with self.assertRaises(provision.ProvisioningError):
            provision.render_demo_ce({"rules": [{"id": "unexpected", "sources": ["noa-caller"], "destinations": ["noa-mcp"]}]},
                                     {"noa-mcp": "owned-mcp"}, "envoy")

    def test_completed_run_reuses_recorded_id_and_verifies_it_without_name_lookup(self):
        self.run_provision()
        originals = {path.name: path.read_bytes() for path in self.output.iterdir() if path.is_file()}
        self.management.calls.clear()
        self.assertEqual(self.run_provision(), "fresh-mas-id")
        self.assertEqual(len(self.management.created), 1)
        for name, raw in originals.items():
            self.assertEqual((self.output / name).read_bytes(), raw)
        self.assertEqual(sum(method == "GET" and path.endswith("/fresh-mas-id") for method, path, _ in self.management.calls), 1)

    def test_detail_or_association_failure_keeps_exact_created_id_for_retry(self):
        for failure in ("fail_detail", "fail_association"):
            with self.subTest(failure=failure):
                self.output = Path(self.directory.name) / failure
                self.management = ManagementFixture()
                setattr(self.management, failure, True)
                with self.assertRaises(provision.ProvisioningError):
                    self.run_provision()
                self.assertEqual(self.read("provisioning-receipt.json")["mas_id"], "fresh-mas-id")
                setattr(self.management, failure, False)
                self.assertEqual(self.run_provision(), "fresh-mas-id")
                self.assertEqual(len(self.management.created), 1)

    def test_explicit_deferred_association_writes_verified_files_then_resumes(self):
        self.management.fail_association = True
        self.assertEqual(self.run_provision(defer_ce_association=True), "fresh-mas-id")
        self.assertEqual(self.read("provisioning-receipt.json")["state"], "created")
        self.assertEqual(self.read("identities.json")["mas_id"], "fresh-mas-id")
        self.assertFalse(any(path == "/api/cognition-engines" for _, path, _ in self.management.calls))
        self.management.fail_association = False
        self.assertEqual(self.run_provision(), "fresh-mas-id")
        self.assertEqual(self.read("provisioning-receipt.json")["state"], "complete")
        self.assertEqual(len(self.management.created), 1)

    def test_lost_create_response_never_reposts_or_resolves_by_name(self):
        self.management.fail_creation_response = True
        with self.assertRaisesRegex(provision.ProvisioningError, "unknown"):
            self.run_provision()
        receipt = self.read("provisioning-receipt.json")
        self.assertEqual(receipt["state"], "creation_pending")
        self.assertTrue(receipt["request"]["agents"])
        self.management.fail_creation_response = False
        with self.assertRaisesRegex(provision.ProvisioningError, "unknown"):
            self.run_provision()
        self.assertEqual(len(self.management.created), 1)

    def test_rewritten_agent_or_extra_mcp_is_rejected_without_usable_identity_output(self):
        for failure in ("rewrite_agent", "extra_mcp"):
            with self.subTest(failure=failure):
                self.output = Path(self.directory.name) / failure
                self.management = ManagementFixture()
                setattr(self.management, failure, True)
                with self.assertRaises(provision.ProvisioningError):
                    self.run_provision()
                self.assertFalse((self.output / "identities.json").exists())
                self.assertEqual(self.read("provisioning-receipt.json")["mas_id"], "fresh-mas-id")

    def test_existing_record_drift_and_output_corruption_are_not_silently_adopted(self):
        self.run_provision()
        self.management.detail["agents"][0]["agent_id"] = "unexpected"
        with self.assertRaises(provision.ProvisioningError):
            self.run_provision()
        self.management.detail["agents"][0]["agent_id"] = self.management.created[0]["agents"][0]["agent_id"]
        (self.output / "identities.json").write_text("{}")
        with self.assertRaises(provision.ProvisioningError):
            self.run_provision()
        self.assertEqual(len(self.management.created), 1)

    def test_invalid_scope_and_unowned_existing_output_fail_before_remote_calls(self):
        for project in ("", "another*", "other/project"):
            with self.subTest(project=project), self.assertRaises(provision.ProvisioningError):
                provision.provision(self.management, CONFIG, project, self.output, timeout=0)
        self.output.mkdir()
        (self.output / "mas-id").write_text("already-created\n")
        with self.assertRaises(provision.ProvisioningError):
            self.run_provision()
        self.assertEqual(self.management.calls, [])

    def test_partial_file_write_resumes_same_created_mas(self):
        atomic_write = provision._atomic_write

        def fail_ce_write(path, raw):
            if path.name == "ce-config.json":
                raise OSError("simulated disk failure")
            atomic_write(path, raw)

        with mock.patch.object(provision, "_atomic_write", side_effect=fail_ce_write):
            with self.assertRaises(OSError):
                self.run_provision()
        self.assertEqual(self.read("provisioning-receipt.json")["mas_id"], "fresh-mas-id")
        self.assertEqual(self.read("provisioning-receipt.json")["state"], "created")
        self.assertEqual(self.run_provision(), "fresh-mas-id")
        self.assertEqual(len(self.management.created), 1)

    def test_live_output_lock_prevents_concurrent_creation(self):
        self.output.mkdir()
        with (self.output / ".provision.lock").open("a+b") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            with self.assertRaisesRegex(provision.ProvisioningError, "another provisioner"):
                self.run_provision()
        self.assertEqual(self.management.calls, [])

    def test_cli_uses_supplied_config_project_and_output(self):
        config_file = Path(self.directory.name) / "bootstrap.json"
        config_file.write_text(json.dumps(CONFIG))
        stdout = io.StringIO()
        with mock.patch.object(provision.bootstrap, "Management", return_value=self.management), \
                mock.patch.dict("os.environ", {"CFN_NAME": "incorrect-inherited-node"}), contextlib.redirect_stdout(stdout):
            result = provision.main(["--mgmt", self.management.base, "--config", str(config_file),
                                     "--project", "fresh-noa", "--cfn-name", "fixture", "--output", str(self.output), "--timeout", "0"])
        self.assertEqual(result, 0)
        self.assertEqual(stdout.getvalue(), "fresh-mas-id\n")
        self.assertEqual(self.read("identities.json")["mas_id"], "fresh-mas-id")


if __name__ == "__main__":
    unittest.main()
