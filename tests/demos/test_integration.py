"""Integration contracts."""
import importlib.util
import sys
from pathlib import Path
import unittest
from unittest.mock import patch
import os
import subprocess
import tempfile
import json
import tomllib


ROOT = Path(__file__).resolve().parents[2]
VERIFICATION = ROOT / "demos/docker-compose/noa/verification"
sys.path.insert(0, str(VERIFICATION))


def load(name):
    spec = importlib.util.spec_from_file_location(name, VERIFICATION / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class DemoEvidenceTest(unittest.TestCase):
    def test_shadi_blocks_require_independent_ingress_and_a2a_evidence(self):
        enforcement = load("enforcement")
        snapshot = {"moderator": 1, "schedule-agent": 2, "itinerary-agent": 3,
                    "concierge-agent": 4}
        enforcement.assert_not_executed(snapshot, dict(snapshot))
        for changed in snapshot:
            with self.subTest(changed=changed):
                after = dict(snapshot, **{changed: snapshot[changed] + 1})
                with self.assertRaises(AssertionError):
                    enforcement.assert_not_executed(snapshot, after)
        with self.assertRaises(AssertionError):
            enforcement.assert_not_executed({k: v for k, v in snapshot.items() if k != "moderator"},
                                           {k: v for k, v in snapshot.items() if k != "moderator"})

    def test_a_blocked_request_may_run_the_moderator_but_never_a_specialist(self):
        enforcement = load("enforcement")
        before = {"moderator": 1, "schedule-agent": 2, "itinerary-agent": 3, "concierge-agent": 4}
        enforcement.assert_specialists_not_executed(before, dict(before, moderator=2))
        for role in ("schedule-agent", "itinerary-agent", "concierge-agent"):
            with self.subTest(role=role), self.assertRaises(AssertionError):
                enforcement.assert_specialists_not_executed(before, dict(before, **{role: before[role] + 1}))
        with self.assertRaises(AssertionError):
            enforcement.assert_specialists_not_executed({"moderator": 1}, {"moderator": 1})

    def test_positive_execution_needs_every_agent_to_have_run(self):
        audit = load("shadi_audit")
        before = {role: 1 for role in audit.COUNTERS}
        self.assertEqual(audit.validate_execution(before, {role: 2 for role in audit.COUNTERS}), {role: 1 for role in audit.COUNTERS})
        for role in audit.COUNTERS:
            with self.subTest(role=role), self.assertRaises(AssertionError):
                audit.validate_execution(before, dict({r: 2 for r in audit.COUNTERS}, **{role: 1}))

    def test_every_governed_route_needs_an_allow_authorization_and_a_linked_reply(self):
        audit = load("shadi_audit")

        def record(route, **fields):
            return {"sourceAgentId": route[0], "destinationAgentId": route[1],
                    "returnedDisposition": "DISPOSITION_ACTION_ALLOW", **fields}

        complete = []
        for route in audit.ROUTES:
            complete += [record(route, authorization={"x": 1}), record(route, responseObservation={"x": 1})]
        with patch.object(audit, "audit_records", return_value=complete):
            evidence = audit.qualify_shadi_audits(["a" * 32], {})
        self.assertEqual(evidence["pairs"], [list(route) for route in audit.ROUTES])
        for missing in audit.ROUTES:
            without_authorization = [r for r in complete if not (r.get("authorization") and
                                     (r["sourceAgentId"], r["destinationAgentId"]) == missing)]
            without_reply = [r for r in complete if not (r.get("responseObservation") and
                             (r["sourceAgentId"], r["destinationAgentId"]) == missing)]
            blocked = [dict(r, returnedDisposition="DISPOSITION_ACTION_BLOCK") if r.get("authorization") and
                       (r["sourceAgentId"], r["destinationAgentId"]) == missing else r for r in complete]
            for name, records in (("no authorization", without_authorization), ("no reply", without_reply), ("blocked", blocked)):
                with self.subTest(route=missing, case=name), patch.object(audit, "audit_records", return_value=records):
                    with self.assertRaises(AssertionError):
                        audit.qualify_shadi_audits(["a" * 32], {})


def load_e2e_module():
    script = Path(__file__).parents[2] / "scripts" / "integration" / "envoy_composition_e2e.py"
    spec = importlib.util.spec_from_file_location("envoy_composition_e2e", script)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class EnvoyCompositionE2ETest(unittest.TestCase):
    def test_each_generated_traceparent_is_valid_and_unique(self):
        e2e = load_e2e_module()
        first = e2e.new_traceparent()
        second = e2e.new_traceparent()

        self.assertRegex(first, e2e.TRACEPARENT)
        self.assertRegex(second, e2e.TRACEPARENT)
        self.assertNotEqual(first, second)

    def test_denied_path_must_not_increment_any_upstream_counter(self):
        e2e = load_e2e_module()
        before = {"/inbound-allow": 1}
        e2e.assert_upstream_delta(before, dict(before), "/block", False)
        for after in ({"/inbound-allow": 1, "/block": 1}, {"/inbound-allow": 2}):
            with self.assertRaisesRegex(AssertionError, "independent upstream"):
                e2e.assert_upstream_delta(before, after, "/block", False)

    def test_allow_requires_exactly_one_call_on_the_expected_path(self):
        e2e = load_e2e_module()
        e2e.assert_upstream_delta({}, {"/inbound-allow": 1}, "/inbound-allow", True)
        for after in ({}, {"/inbound-allow": 2}, {"/outbound-allow": 1}):
            with self.assertRaises(AssertionError):
                e2e.assert_upstream_delta({}, after, "/inbound-allow", True)

    def test_final_record_rejects_wrong_upstream_or_fabricated_cf_identity(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time", "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED"}
        expected = {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_NOT_CALLED", "returnedDisposition": "DISPOSITION_ACTION_UNSPECIFIED"}
        e2e.assert_final_record(record, expected)
        for bad in ({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                    {**record, "decidingCfIdentity": "invented"}):
            with self.assertRaises(AssertionError):
                e2e.assert_final_record(bad, expected)

    def test_attempted_transport_failure_cannot_be_reported_completed(self):
        e2e = load_e2e_module()
        record = {"auditRecordId": "id", "recordedAt": "time",
                  "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                  "appliedOutcome": "APPLIED_OUTCOME_ALLOWED",
                  "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_ATTEMPTED"}
        expected = {key: value for key, value in record.items()
                    if key not in ("auditRecordId", "recordedAt")}
        e2e.assert_final_record(record, expected)
        with self.assertRaisesRegex(AssertionError, "upstreamInvocation"):
            e2e.assert_final_record({**record, "upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"}, expected)

    def test_duplicate_records_fail_even_if_outcome_matches(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "records", return_value=[{}, {}]):
            with self.assertRaisesRegex(AssertionError, "duplicate"):
                e2e.wait_for_outcome("unused", e2e.new_traceparent(), "APPLIED_OUTCOME_BLOCKED")

    def test_missing_or_nonzero_journal_metrics_fail(self):
        e2e = load_e2e_module()
        zero = [{"name": "listener." + name, "value": 0} for name in e2e.JOURNAL_METRICS]
        with patch.object(e2e, "stats", return_value=zero):
            self.assertEqual(len(e2e.journal_metrics("unused")), 3)
        for bad in (zero[:-1], zero + [{"name": "other." + e2e.JOURNAL_METRICS[0], "value": 1}]):
            with patch.object(e2e, "stats", return_value=bad):
                with self.assertRaises(AssertionError):
                    e2e.journal_metrics("unused")

    def test_pagination_cannot_hide_extra_final_records(self):
        e2e = load_e2e_module()
        with patch.object(e2e, "read_json", return_value={"records": [], "nextPageToken": "more"}):
            with self.assertRaisesRegex(AssertionError, "more than one page"):
                e2e.records("http://unused")


class DemoHostnameTest(unittest.TestCase):
    def test_mcp_identity_is_stable_and_only_given_to_explicit_participants(self):
        source = Path(__file__).parents[2] / "demos/docker-compose/noa/shadi-credentials/setup.py"
        spec = importlib.util.spec_from_file_location("mcp_credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            mas = root / "mas-id"
            mas.write_text("fixture-mas")
            module.ROOT = root / "credentials"
            env = {"DEMO_HOSTS": '["noa-schedule-agent","noa-mcp","noa-caller"]',
                   "DEMO_ROUTES": '[["noa-caller","noa-schedule-agent"]]',
                   "DEMO_HOST_DNS_SUFFIX": "-host", "DEMO_MCP_TOOLS": '{"noa-schedule-agent":["calculate"]}'}
            with patch.dict(os.environ, env), patch.object(module, "Path", return_value=mas), \
                    patch.object(module.os, "chown"), patch.object(module.subprocess, "check_output", side_effect=lambda args, **kw: "did:key:"+args[2]):
                module.main()
                secret = (module.ROOT / "noa-mcp/mcp-secret").read_text()
                module.main()
            self.assertEqual((module.ROOT / "noa-mcp/mcp-secret").read_text(), secret)
            self.assertEqual((module.ROOT / "noa-schedule-agent/mcp-secret").read_text(), secret)
            self.assertFalse((module.ROOT / "noa-caller/mcp-secret").exists())
            config = json.loads((module.ROOT / "verifier/config.json").read_text())
            self.assertIn({"source":"noa-schedule-agent", "destination":"noa-mcp", "protocol":"mcp", "tools":["calculate"]}, config["routes"])

    def test_changing_host_dns_suffix_refreshes_certificate_but_keeps_did_seed(self):
        source = Path(__file__).parents[2] / "demos/docker-compose/noa/shadi-credentials/setup.py"
        spec = importlib.util.spec_from_file_location("demo_credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            mas = root / "mas-id"
            mas.write_text("fixture-mas")
            module.ROOT = root / "credentials"
            env = {"DEMO_HOSTS": '["noa-caller","noa-planner"]',
                   "DEMO_ROUTES": '[["noa-caller","noa-planner"]]', "DEMO_HOST_DNS_SUFFIX": ""}
            with patch.dict(os.environ, env), patch.object(module, "Path", return_value=mas), \
                    patch.object(module.os, "chown"), patch.object(module.subprocess, "check_output", return_value="did:fixture"):
                module.main()
                seed = (module.ROOT / "noa-caller/seed").read_text()
                os.environ["DEMO_HOST_DNS_SUFFIX"] = "-host"
                module.main()
                self.assertEqual((module.ROOT / "noa-caller/seed").read_text(), seed)
                config = json.loads((module.ROOT / "noa-caller/host.json").read_text())
                self.assertEqual(config["peers"]["noa-planner"]["endpoint"], "https://noa-planner-host:46357")
                self.assertEqual(config.get("preconnect", []), ["noa-planner"])
                receiver = json.loads((module.ROOT / "noa-planner/host.json").read_text())
                self.assertEqual(receiver.get("preconnect", []), [])
            result = subprocess.run(["openssl", "verify", "-CAfile", str(module.ROOT / "ca.crt"),
                "-verify_hostname", "noa-planner-host", str(module.ROOT / "noa-planner/client.crt")], capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)


@unittest.skipUnless(sys.platform == "linux" and os.geteuid() == 0,
                     "requires a Linux root container to reproduce runner ownership")
class CredentialCleanupTest(unittest.TestCase):
    def test_runner_can_remove_credentials_even_when_setup_fails(self):
        source = Path(__file__).parents[2] / "scripts/integration/credential_setup.py"
        spec = importlib.util.spec_from_file_location("credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        for fail in (False, True):
            with self.subTest(fail=fail), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                root.chmod(0o755)
                os.chown(root, 1001, 1001)
                credentials = root / "credentials"
                credentials.mkdir()
                os.chown(credentials, 1001, 1001)
                setup = root / "setup.py"
                setup.write_text(
                    "import os\nfrom pathlib import Path\n"
                    f"p = Path({str(credentials)!r}) / 'outage'\n"
                    "p.mkdir()\n(p / 'extensions.cnf').write_text('fixture')\n"
                    "key = p / 'client.key'\nkey.write_text('test-key')\n"
                    "key.chmod(0o600)\nos.chown(key, 65532, 65532)\n"
                    + ("raise RuntimeError('setup failed')\n" if fail else "")
                )
                if fail:
                    with self.assertRaisesRegex(RuntimeError, "setup failed"):
                        module.setup_credentials(setup, credentials, 1001, 1001)
                else:
                    module.setup_credentials(setup, credentials, 1001, 1001)
                key = credentials / "outage/client.key"
                self.assertEqual(key.stat().st_uid, 65532)
                self.assertEqual(key.stat().st_mode & 0o777, 0o600)
                result = subprocess.run(
                    [sys.executable, "-c",
                     "import os,shutil,sys; os.setgid(1001); os.setuid(1001); shutil.rmtree(sys.argv[1])",
                     str(credentials)], capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertFalse(credentials.exists())


class MCPDependencyTest(unittest.TestCase):
    def test_fork_revision_matches_the_lockfile_and_dependency_contract(self):
        crate = ROOT / "crates/ioc-slim-mcp-host"
        manifest = tomllib.loads((crate / "Cargo.toml").read_text())
        dependency = manifest["dependencies"]["agntcy-slim-mcp-transport"]
        self.assertEqual(dependency["git"], "https://github.com/copasseron/slim-mcp-rust.git")
        self.assertRegex(dependency["rev"], r"^[0-9a-f]{40}$")
        self.assertNotIn("branch", dependency)
        self.assertFalse(manifest["package"]["publish"])
        lock = tomllib.loads((crate / "Cargo.lock").read_text())
        transport = next(package for package in lock["package"]
                         if package["name"] == "agntcy-slim-mcp-transport")
        self.assertEqual(transport["source"],
                         f'git+{dependency["git"]}?rev={dependency["rev"]}#{dependency["rev"]}')
        contract = (crate / "README.md").read_text()
        self.assertIn(dependency["rev"], contract)
        self.assertIn("https://github.com/agntcy/slim-mcp-rust/pull/48", contract)
        self.assertIn("closed and unmerged", contract)
        self.assertIn("experimental fork", contract)
        self.assertIn("No upstream acceptance or release date is claimed", contract)
        self.assertIn("real CF/OXP", contract)


if __name__ == "__main__":
    unittest.main()
