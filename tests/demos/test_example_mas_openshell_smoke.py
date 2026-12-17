# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Native smoke evidence consumer contracts; all doubles stay in this test file."""
from copy import deepcopy
from datetime import datetime, timedelta, timezone
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    "example_openshell_smoke",
    ROOT / "qualification/docker-compose/example-mas/scripts/openshell_smoke.py",
)
smoke = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(smoke)


def identities():
    return {
        "mas_id": "canonical-mas",
        "workloads": [
            {
                "workload_ref": "compose:" + smoke.PROJECT + "/service:" + role,
                "mcp_server_id" if role == "mcp" else "agent_id": "canonical-" + role,
            }
            for role in smoke.ROLES
        ],
    }


def config():
    return {
        "gateway_id": "ioc-example-mas-openshell",
        "activation": {
            "path": "/etc/ioc/control/control.json",
            "epoch": "epoch",
            "generation": "generation",
        },
        "sandboxes": [
            {
                "sandbox_id": "native-" + role,
                "mas_id": "canonical-mas",
                "agent_id": "canonical-" + role,
                "workload_ref": "compose:" + smoke.PROJECT + "/service:" + role,
                "routes": [],
            }
            for role in smoke.ROLES
        ],
    }


def counts(worker=1, mcp=2):
    return {
        role: {"instance_id": role + "-instance", "count": value}
        for role, value in (("worker", worker), ("mcp", mcp))
    }


def records(trace="trace", blocked=False):
    result = []
    for source, target, protocol in [
        ("coordinator", "worker", "a2a"),
        ("worker", "mcp", "mcp"),
    ][: 1 if blocked else 2]:
        base = {
            "trace_id": trace,
            "span_id": source + "-span",
            "mas_id": "canonical-mas",
            "source_agent_id": "canonical-" + source,
            "destination_agent_id": "canonical-" + target,
        }
        result.extend(
            [
                dict(
                    base,
                    stage="cfn.response",
                    response={"action": "ACTION_BLOCK" if blocked else "ACTION_ALLOW"},
                ),
                dict(
                    base,
                    stage="enforcement.authorized",
                    protocol=protocol,
                    permitted=not blocked,
                    returned_disposition="block" if blocked else "allow",
                    degradation_reason="",
                    error_code="OK",
                ),
            ]
        )
    return result


class EvidenceTests(unittest.TestCase):
    def test_real_rpc_decisions_and_exact_destination_effects_are_required(self):
        smoke.assert_case(
            "allow", 200, records(), counts(), counts(2, 3), identities(), "trace"
        )
        smoke.assert_case(
            "block",
            403,
            records(blocked=True),
            counts(),
            counts(),
            identities(),
            "trace",
        )

    def test_refusal_without_remote_block_and_transport_failures_never_pass(self):
        for status, rows in [
            (403, []),
            (403, records()),
            (500, records(blocked=True)),
            (503, records(blocked=True)),
        ]:
            with self.subTest(status=status, rows=rows), self.assertRaises(
                AssertionError
            ):
                smoke.assert_case(
                    "block", status, rows, counts(), counts(), identities(), "trace"
                )

    def test_foreign_ids_old_traces_missing_or_duplicate_edges_fail(self):
        for field in ("trace_id", "mas_id", "source_agent_id", "destination_agent_id"):
            rows = records()
            rows[0][field] = "foreign"
            with self.subTest(field=field), self.assertRaises(AssertionError):
                smoke.assert_case(
                    "allow", 200, rows, counts(), counts(2, 3), identities(), "trace"
                )
        for rows in (records()[:2], records()[2:], records() + [records()[0]]):
            with self.subTest(rows=rows), self.assertRaises(AssertionError):
                smoke.assert_case(
                    "allow", 200, rows, counts(), counts(2, 3), identities(), "trace"
                )

    def test_degradation_failed_rpc_and_mismatched_authorization_fail(self):
        changes = [
            ("degradation_reason", "cf_timeout"),
            ("permitted", False),
            ("returned_disposition", "block"),
            ("error_code", "Unavailable"),
            ("span_id", "other-span"),
            ("protocol", "llm"),
        ]
        for key, value in changes:
            rows = records()
            rows[1][key] = value
            with self.subTest(key=key), self.assertRaises(AssertionError):
                smoke.assert_case(
                    "allow", 200, rows, counts(), counts(2, 3), identities(), "trace"
                )
        with self.assertRaises(AssertionError):
            smoke.assert_case(
                "allow",
                200,
                records() + [{"trace_id": "trace", "stage": "cfn.failed"}],
                counts(),
                counts(2, 3),
                identities(),
                "trace",
            )

    def test_structured_rpc_logs_are_selected_without_payload_or_foreign_trace(self):
        source = records() + records("foreign-trace")
        source[0]["request"] = {"must_not_save": "body"}
        source[0]["response"]["must_not_save"] = "extra"
        command = Mock(
            return_value="noise\n" + "\n".join(json.dumps(row) for row in source)
        )
        rows = smoke.decision_logs(
            {"middleware": "owned-container"}, "since-time", "trace", {}, command
        )
        self.assertEqual(len(rows), 4)
        self.assertNotIn("must_not_save", json.dumps(rows))
        args = command.call_args.args
        self.assertEqual(args[:2], ("sh", "-c"))
        self.assertEqual(args[-2:], ("owned-container", "since-time"))
        self.assertIn("2>&1", args[2])

    def test_counter_restart_extra_execution_or_missing_execution_fail(self):
        for after in (counts(), counts(2), counts(mcp=3), counts(3, 3)):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                smoke.assert_case(
                    "allow", 200, records(), counts(), after, identities(), "trace"
                )
        after = counts(2, 3)
        after["worker"]["instance_id"] = "replacement"
        with self.assertRaises(AssertionError):
            smoke.assert_case(
                "allow", 200, records(), counts(), after, identities(), "trace"
            )
        with self.assertRaises(AssertionError):
            smoke.assert_case(
                "block",
                403,
                records(blocked=True),
                counts(),
                counts(2, 3),
                identities(),
                "trace",
            )


class NativeCommands:
    def __init__(self):
        self.config = config()
        self.phase = "Ready"
        self.physical = {
            "id": "physical",
            "image": "sha256:app",
            "running": True,
            "user": "65532:65532",
            "network_mode": "none",
            "privileged": False,
            "cap_add": None,
            "mounts": [],
        }
        self.lease = {
            "epoch": "epoch",
            "generation": "generation",
            "revoked": False,
            "expires_at": (
                datetime.now(timezone.utc) + timedelta(minutes=2)
            ).isoformat(),
        }
        self.calls = []

    def __call__(self, *args, env=None):
        self.calls.append(args)
        if args[:2] == ("docker", "ps"):
            service = next(
                (
                    x.split("=", 2)[2]
                    for x in args
                    if x.startswith("label=com.docker.compose.service=")
                ),
                None,
            )
            return service + "-container\n" if service else "physical\n"
        if args[:2] == ("docker", "inspect"):
            return json.dumps(self.physical)
        if "cat" in args:
            return json.dumps(
                self.config if args[-1] == "/run/openshell/config.json" else self.lease
            )
        if "list" in args:
            return json.dumps(
                {
                    "sandboxes": [
                        {
                            "id": "native-" + r,
                            "name": "generated-" + r,
                            "phase": self.phase,
                            "workspace": "default",
                        }
                        for r in smoke.ROLES
                    ]
                }
            )
        if "exec" in args and "/usr/local/bin/python" in args:
            return json.dumps({"instance_id": "native-counter", "count": 1})
        raise AssertionError("Unexpected command shape: " + str(args[:3]))


class InventoryTests(unittest.TestCase):
    def values(self):
        return {
            "RUNTIME_ADAPTER": "openshell",
            "LOG_FORMAT": "json",
            "OPENSHELL_GATEWAY": "example-mas",
            "OPENSHELL_GATEWAY_ID": "ioc-example-mas-openshell",
        }

    def test_exact_native_inventory_and_counters_use_real_cli_names(self):
        command = NativeCommands()
        bound = smoke.inventory(self.values(), identities(), {}, command)
        self.assertEqual(set(bound["sandboxes"]), set(smoke.ROLES))
        smoke.counters(bound, self.values(), {}, command)
        calls = [c for c in command.calls if "/usr/local/bin/python" in c]
        self.assertEqual(len(calls), 2)
        self.assertTrue(all("--no-login-shell" in c for c in calls))
        self.assertEqual(
            {c[c.index("--name") + 1] for c in calls},
            {"generated-worker", "generated-mcp"},
        )
        self.assertTrue(
            any(
                "label=com.docker.compose.project=" + smoke.PROJECT in c
                for c in command.calls
            )
        )

    def test_foreign_or_duplicate_binding_and_unready_native_sandbox_fail(self):
        for alteration in ("mas", "identity", "reference", "duplicate", "phase"):
            command = NativeCommands()
            if alteration == "mas":
                command.config["sandboxes"][0]["mas_id"] = "other"
            if alteration == "identity":
                command.config["sandboxes"][0]["agent_id"] = "other"
            if alteration == "reference":
                command.config["sandboxes"][0][
                    "workload_ref"
                ] = "compose:other/service:coordinator"
            if alteration == "duplicate":
                command.config["sandboxes"].append(
                    deepcopy(command.config["sandboxes"][0])
                )
            if alteration == "phase":
                command.phase = "Provisioning"
            with self.subTest(alteration=alteration), self.assertRaises(AssertionError):
                smoke.inventory(self.values(), identities(), {}, command)

    def test_unsafe_physical_isolation_and_inactive_lease_fail(self):
        for key, value in [
            ("user", "0:0"),
            ("privileged", True),
            ("network_mode", "bridge"),
            ("cap_add", ["SYS_ADMIN"]),
            ("running", False),
            ("mounts", [{"Destination": "/var/run/docker.sock"}]),
        ]:
            command = NativeCommands()
            command.physical[key] = value
            with self.subTest(key=key), self.assertRaises(AssertionError):
                smoke.inventory(self.values(), identities(), {}, command)
        for key, value in [
            ("revoked", True),
            ("generation", "foreign"),
            ("expires_at", "2000-01-01T00:00:00Z"),
        ]:
            command = NativeCommands()
            command.lease[key] = value
            with self.subTest(key=key), self.assertRaises(AssertionError):
                smoke.inventory(self.values(), identities(), {}, command)


class SmokeTests(unittest.TestCase):
    def test_unknown_mode_or_nonjson_logs_fail_before_any_commands(self):
        command = Mock()
        for values in (
            {"RUNTIME_ADAPTER": "shadi"},
            {"RUNTIME_ADAPTER": "openshell", "LOG_FORMAT": "console"},
        ):
            with self.assertRaises(ValueError):
                smoke.smoke(values, identities(), {}, command)
        command.assert_not_called()

    def test_two_fresh_traces_and_explicitly_unqualified_audit_evidence(self):
        values = {
            "RUNTIME_ADAPTER": "openshell",
            "LOG_FORMAT": "json",
            "EXAMPLE_BLOCKED_TEXT": "blocked",
            "EXAMPLE_HTTP_PORT": "18100",
        }
        bound = {
            "client": "client",
            "middleware": "middleware",
            "epoch": "epoch",
            "generation": "generation",
            "sandboxes": {},
        }
        traces = []

        def request(url, body, headers):
            traces.append(headers["traceparent"].split("-")[1])
            return (
                (200, {"response": "ok", "session_id": "session"})
                if len(traces) == 1
                else (403, {"detail": "blocked"})
            )

        def logs(*args):
            return records(traces[-1], blocked=len(traces) == 2)

        with tempfile.TemporaryDirectory() as folder, patch.object(
            smoke, "ROOT", Path(folder)
        ), patch.object(smoke, "inventory", return_value=bound), patch.object(
            smoke,
            "counters",
            side_effect=[counts(), counts(2, 3), counts(2, 3), counts(2, 3)],
        ), patch.object(
            smoke, "request", side_effect=request
        ), patch.object(
            smoke, "decision_logs", side_effect=logs
        ):
            smoke.smoke(values, identities(), {}, Mock())
            files = list(Path(folder).rglob("evidence.json"))
            self.assertEqual(len(files), 1)
            evidence = json.loads(files[0].read_text())
            self.assertTrue(evidence["passed"])
            self.assertFalse(evidence["audit_qualified"])
            self.assertEqual(len(set(traces)), 2)
            self.assertEqual(len(evidence["cases"]), 2)

    def test_failure_still_writes_unqualified_evidence(self):
        values = {
            "RUNTIME_ADAPTER": "openshell",
            "LOG_FORMAT": "json",
            "EXAMPLE_BLOCKED_TEXT": "blocked",
            "EXAMPLE_HTTP_PORT": "18100",
        }
        with tempfile.TemporaryDirectory() as folder, patch.object(
            smoke, "ROOT", Path(folder)
        ), patch.object(smoke, "inventory", side_effect=AssertionError("not ready")):
            with self.assertRaises(AssertionError):
                smoke.smoke(values, identities(), {}, Mock())
            evidence = json.loads(next(Path(folder).rglob("evidence.json")).read_text())
            self.assertFalse(evidence["passed"])
            self.assertFalse(evidence["audit_qualified"])


if __name__ == "__main__":
    unittest.main()
