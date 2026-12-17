# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Live verifier consumer contracts; fixture evidence stays confined to these tests."""

from copy import deepcopy
import json
from io import BytesIO
import importlib.util
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    "example_mas_verify_under_test",
    ROOT / "qualification/docker-compose/example-mas/scripts/verify.py",
)
verify = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify)


def identities():
    return {
        "mas_id": "owned-mas",
        "workloads": [
            {
                "workload_ref": f"compose:{verify.PROJECT}/service:coordinator",
                "agent_id": "owned-coordinator",
            },
            {
                "workload_ref": f"compose:{verify.PROJECT}/service:worker",
                "agent_id": "owned-worker",
            },
            {
                "workload_ref": f"compose:{verify.PROJECT}/service:mcp",
                "mcp_server_id": "owned-toolbox",
            },
        ],
    }


def records(disposition="ALLOW"):
    return [
        {
            "auditRecordId": "a2a-record",
            "masId": "owned-mas",
            "sourceAgentId": "owned-coordinator",
            "destinationAgentId": "owned-worker",
            "returnedDisposition": "DISPOSITION_ACTION_" + disposition,
        },
        {
            "auditRecordId": "mcp-record",
            "masId": "owned-mas",
            "sourceAgentId": "owned-worker",
            "destinationAgentId": "owned-toolbox",
            "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
        },
    ]


def counts(worker=7, mcp=11):
    return {
        "worker": {"instance_id": "worker-instance", "count": worker},
        "mcp": {"instance_id": "mcp-instance", "count": mcp},
    }


class ExampleMasVerifyTest(unittest.TestCase):
    def test_plain_http_error_can_be_correlated_with_failure_audit(self):
        error = verify.HTTPError('http://127.0.0.1/ask', 500, 'error', {}, BytesIO(b'Internal Server Error'))
        with patch.object(verify, 'urlopen', side_effect=error):
            self.assertEqual(verify.request('http://127.0.0.1/ask'), (500, {'body': 'Internal Server Error'}))

    def test_cf_failure_requires_classified_failure_and_no_destination_effects(self):
        failed = dict(records()[0], returnedDisposition="DISPOSITION_ACTION_UNSPECIFIED",
                      appliedOutcome="APPLIED_OUTCOME_DEGRADED",
                      upstreamInvocation="UPSTREAM_INVOCATION_STATE_NOT_CALLED",
                      degradationReason="posture=fail_closed trigger=cf_unreachable")
        verify.assert_case("cf-failure", 500, [failed], counts(), counts(), identities())
        for fields in ({"degradationReason": "inactive_runtime_grant"},
                       {"returnedDisposition": "DISPOSITION_ACTION_BLOCK"},
                       {"upstreamInvocation": "UPSTREAM_INVOCATION_STATE_COMPLETED"},
                       {"appliedOutcome": "APPLIED_OUTCOME_ALLOWED"}):
            with self.subTest(fields=fields), self.assertRaises(AssertionError):
                verify.assert_case("cf-failure", 500, [dict(failed, **fields)], counts(), counts(), identities())
        for status, after in ((200, counts()), (500, counts(worker=8))):
            with self.subTest(status=status, after=after), self.assertRaises(AssertionError):
                verify.assert_case("cf-failure", status, [failed], counts(), after, identities())

    def test_allow_and_recovery_reject_duplicate_destination_execution(self):
        for action in ("allow", "recovery"):
            with self.subTest(action=action), self.assertRaises(AssertionError):
                verify.assert_case(action, 200, records(), counts(), counts(worker=9, mcp=12), identities())

    def failure_command(self, *, project=verify.PROJECT):
        row = {"Id": "owned-cfn", "Image": "sha256:fixture", "State": {"Running": True},
               "Config": {"Labels": {"com.docker.compose.project": project,
                                     "com.docker.compose.service": "ioc-scale-cfn-svc"}}}
        return Mock(side_effect=["isolated-engine", "owned-cfn", json.dumps([row]), "",
                                 '{"Running":false}', "", '{"Running":true,"Health":{"Status":"healthy"}}'])

    def failure_values(self):
        return {"EXAMPLE_PLATFORM": "managed", "RUNTIME_ADAPTER": "envoy",
                "EXAMPLE_VERIFY_ENGINE_ID": "isolated-engine"}

    def test_cf_failure_restores_owned_cfn_even_when_request_fails(self):
        command = self.failure_command()
        with self.assertRaisesRegex(RuntimeError, "request failed"):
            with verify.cf_failure(self.failure_values(), {}, command) as evidence:
                raise RuntimeError("request failed")
        self.assertTrue(evidence["restored"])
        self.assertIn(("docker", "stop", "--time", "10", "owned-cfn"), [c.args for c in command.call_args_list])
        self.assertIn(("docker", "start", "owned-cfn"), [c.args for c in command.call_args_list])

    def test_cf_failure_rejects_foreign_engine_or_container_before_stop(self):
        for command in (Mock(return_value="foreign-engine"), self.failure_command(project="foreign-project")):
            with self.subTest(command=command), self.assertRaises(ValueError):
                with verify.cf_failure(self.failure_values(), {}, command):
                    self.fail("foreign failure target accepted")
            self.assertFalse(any("stop" in call.args or "start" in call.args for call in command.call_args_list))

    def test_cf_failure_requires_explicit_engine_and_managed_platform(self):
        for change in ({"EXAMPLE_VERIFY_ENGINE_ID": ""}, {"EXAMPLE_PLATFORM": "external"},
                       {"ENFORCEMENT_FAILURE_POSTURE": "fail_open"}):
            command = Mock()
            with self.subTest(change=change), self.assertRaises(ValueError):
                with verify.cf_failure(self.failure_values() | change, {}, command):
                    self.fail("invalid failure scope accepted")
            command.assert_not_called()

    def test_allow_requires_both_cfn_edges_and_independent_execution_deltas(self):
        verify.assert_case(
            "allow", 200, records(), counts(), counts(worker=8, mcp=12), identities()
        )

    def test_block_requires_cfn_denial_and_zero_destination_effects(self):
        verify.assert_case(
            "block", 403, records("BLOCK")[:1], counts(), counts(), identities()
        )

    def test_response_refusal_requires_execution_and_the_matching_admitted_request(self):
        rows = records()
        request = rows[0]
        request.update(direction="DIRECTION_REQUEST", traceId="trace", spanId="send")
        response = dict(request, auditRecordId="reply", direction="DIRECTION_RESPONSE",
                        returnedDisposition="DISPOSITION_ACTION_BLOCK",
                        boundaryEvidence={"request_audit_record_id": request["auditRecordId"],
                                          "request_upstream_invocation": "completed"})
        rows.append(response)
        before = counts()
        after = deepcopy(before)
        for counter in after.values():
            counter["count"] += 1
        verify.assert_case("response-block", 403, rows, before, after, identities())
        with self.assertRaises(AssertionError):
            verify.assert_case("response-block", 403, rows, before, before, identities())
        response["boundaryEvidence"]["request_audit_record_id"] = "unrelated"
        with self.assertRaises(AssertionError):
            verify.assert_case("response-block", 403, rows, before, after, identities())

    def test_http_refusal_without_cfn_block_is_rejected(self):
        for evidence in ([], records(), records("ALLOW")[:1]):
            with self.subTest(evidence=evidence), self.assertRaises(AssertionError):
                verify.assert_case(
                    "block", 403, evidence, counts(), counts(), identities()
                )

    def test_transport_failures_never_count_as_policy_denial(self):
        for status in (500, 502, 503, 504):
            with self.subTest(status=status), self.assertRaises(AssertionError):
                verify.assert_case(
                    "block",
                    status,
                    records("BLOCK")[:1],
                    counts(),
                    counts(),
                    identities(),
                )

    def test_allow_rejects_failed_http_workflow_even_with_cfn_allow(self):
        for status in (403, 500, 503):
            with self.subTest(status=status), self.assertRaises(AssertionError):
                verify.assert_case(
                    "allow",
                    status,
                    records(),
                    counts(),
                    counts(worker=8, mcp=12),
                    identities(),
                )

    def test_foreign_or_missing_mas_evidence_is_rejected(self):
        for action, status, after in (
            ("allow", 200, counts(worker=8, mcp=12)),
            ("block", 403, counts()),
        ):
            for mas in ("another-mas", None):
                evidence = records("ALLOW" if action == "allow" else "BLOCK")
                evidence[0]["masId"] = mas
                with self.subTest(action=action, mas=mas), self.assertRaises(
                    AssertionError
                ):
                    verify.assert_case(
                        action, status, evidence, counts(), after, identities()
                    )

    def test_allow_rejects_either_missing_governed_edge(self):
        for evidence in (records()[:1], records()[1:]):
            with self.subTest(evidence=evidence), self.assertRaises(AssertionError):
                verify.assert_case(
                    "allow",
                    200,
                    evidence,
                    counts(),
                    counts(worker=8, mcp=12),
                    identities(),
                )

    def test_allow_requires_allow_disposition_on_each_exact_edge(self):
        for index in (0, 1):
            evidence = records()
            evidence[index]["returnedDisposition"] = "DISPOSITION_ACTION_BLOCK"
            with self.subTest(edge=index), self.assertRaises(AssertionError):
                verify.assert_case(
                    "allow",
                    200,
                    evidence,
                    counts(),
                    counts(worker=8, mcp=12),
                    identities(),
                )

    def test_changed_application_instance_invalidates_evidence(self):
        for action, status in (("allow", 200), ("block", 403)):
            for role in ("worker", "mcp"):
                after = counts(worker=8, mcp=12) if action == "allow" else counts()
                after[role]["instance_id"] = "replacement-instance"
                with self.subTest(action=action, role=role), self.assertRaises(
                    AssertionError
                ):
                    verify.assert_case(
                        action,
                        status,
                        records("ALLOW" if action == "allow" else "BLOCK"),
                        counts(),
                        after,
                        identities(),
                    )

    def test_any_destination_effect_on_block_is_rejected(self):
        for after in (counts(worker=8), counts(mcp=12), counts(worker=8, mcp=12)):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                verify.assert_case(
                    "block", 403, records("BLOCK")[:1], counts(), after, identities()
                )

    def test_missing_execution_effect_on_allow_is_rejected(self):
        for after in (counts(), counts(worker=8), counts(mcp=12)):
            with self.subTest(after=after), self.assertRaises(AssertionError):
                verify.assert_case(
                    "allow", 200, records(), counts(), after, identities()
                )

    def test_duplicate_cfn_record_cannot_supply_independent_evidence(self):
        evidence = records()
        evidence.append(deepcopy(evidence[0]))
        with self.assertRaises(AssertionError):
            verify.assert_case(
                "allow", 200, evidence, counts(), counts(worker=8, mcp=12), identities()
            )

    def test_native_verification_requires_committed_audit_endpoint_before_commands(
        self,
    ):
        command = Mock()
        with patch.object(verify, "request") as http, patch.object(
            verify, "counter"
        ) as counter, patch.object(verify, "audit_records") as audit:
            with self.assertRaisesRegex(ValueError, "CFN_AUDIT_HTTP_URL"):
                verify.verify(
                    {"RUNTIME_ADAPTER": "openshell", "EXAMPLE_BLOCKED_TEXT": "blocked"},
                    identities(),
                    {},
                    command,
                )
            http.assert_not_called()
            counter.assert_not_called()
            audit.assert_not_called()
            command.assert_not_called()


def native_records(action="allow"):
    rows = records("ALLOW" if action == "allow" else "BLOCK")[
        : 2 if action == "allow" else 1
    ]
    for index, row in enumerate(rows):
        protocol = "a2a" if index == 0 else "mcp"
        context = {
            "gatewayId": "native-gateway",
            "sandboxId": "coordinator-native" if index == 0 else "worker-native",
            "evaluationId": "evaluation-" + str(index),
            "requestId": "request-" + str(index),
            "method": "POST",
            "host": "owned-peer",
            "path": "/message:send" if index == 0 else "/mcp",
        }
        row.update(
            protocol=protocol,
            traceId="a" * 32,
            spanId=str(index + 1) * 16,
            middlewareAuthorization={"context": context},
        )
    if action == "allow":
        for row in list(rows):
            response = {
                key: deepcopy(value)
                for key, value in row.items()
                if key != "middlewareAuthorization"
            }
            response["auditRecordId"] += "-response"
            response["middlewareResponseObservation"] = {
                "authorizationRecordId": row["auditRecordId"],
                "context": deepcopy(row["middlewareAuthorization"]["context"]),
            }
            rows.append(response)
    return rows


def native_binding():
    members = {
        "coordinator": "owned-coordinator",
        "worker": "owned-worker",
        "mcp": "owned-toolbox",
    }
    return {
        "sandboxes": {
            role: {"id": role + "-native", "canonical_id": member}
            for role, member in members.items()
        }
    }


class NativeCommittedVerificationTest(unittest.TestCase):
    def test_native_audits_require_exact_gateway_sandbox_and_response_links(self):
        bound = native_binding()
        verify.assert_native_case("allow", native_records(), bound, "native-gateway")
        verify.assert_native_case(
            "block", native_records("block"), bound, "native-gateway"
        )
        for change in ("gateway", "sandbox", "response", "method", "degraded"):
            rows = native_records()
            if change == "gateway":
                rows[0]["middlewareAuthorization"]["context"]["gatewayId"] = "foreign"
            elif change == "sandbox":
                rows[0]["middlewareAuthorization"]["context"]["sandboxId"] = "foreign"
            elif change == "response":
                rows[2]["middlewareResponseObservation"][
                    "authorizationRecordId"
                ] = "foreign"
            elif change == "method":
                rows[0]["middlewareAuthorization"]["context"]["method"] = "GET"
            else:
                rows[0]["degradationReason"] = "CF_TIMEOUT"
            with self.subTest(change=change), self.assertRaises(AssertionError):
                verify.assert_native_case("allow", rows, bound, "native-gateway")

    def test_native_runner_uses_physical_counters_and_committed_records(self):
        values = {
            "RUNTIME_ADAPTER": "openshell",
            "EXAMPLE_BLOCKED_TEXT": "blocked",
            "EXAMPLE_HTTP_PORT": "18100",
            "CFN_AUDIT_HTTP_URL": "http://cfn.invalid:9002",
            "OPENSHELL_GATEWAY_ID": "native-gateway",
        }
        native = Mock()
        native.inventory.return_value = native_binding()
        native.counters.side_effect = [
            counts(),
            counts(8, 12),
            counts(8, 12),
            counts(8, 12),
        ]
        with tempfile.TemporaryDirectory() as directory, patch.object(
            verify, "ROOT", Path(directory)
        ), patch.object(verify, "native_backend", return_value=native), patch.object(
            verify, "request", side_effect=[(200, {}), (403, {})]
        ), patch.object(
            verify,
            "audit_records",
            side_effect=[native_records(), native_records("block")],
        ) as audit, patch.object(
            verify, "counter"
        ) as ordinary:
            verify.verify(values, identities(), {}, Mock())
        ordinary.assert_not_called()
        self.assertEqual(native.counters.call_count, 4)
        self.assertEqual(audit.call_count, 2)


if __name__ == "__main__":
    unittest.main()
