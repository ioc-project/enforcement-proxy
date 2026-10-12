"""Normal SHADi evidence must prove linked allow records and real execution."""
import copy
import hashlib
import importlib.util
from pathlib import Path
import unittest

PATH = Path(__file__).resolve().parents[1] / "demos/docker-compose/noa/verification/allow_qualification.py"


class AllowedShadiEvidenceTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location("noa_allow_qualification", PATH)
        cls.verify = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.verify)

    def fixture(self):
        trace, span = "1234567890abcdef1234567890abcdef", "0123456789abcdef"
        body = b'{"question": "Plan a trip", "thread_id": "unique-run"}'
        attrs = {"demo.trace_id": trace, "demo.mas_id": "noa-mas",
                 "demo.source_agent_id": "noa-caller", "demo.destination_agent_id": "noa-planner",
                 "demo.activity.phase": "proposed", "demo.activity.message": body.decode(),
                 "demo.activity.text": body.decode(), "demo.activity.sha256": hashlib.sha256(body).hexdigest()}
        proposal = {"TraceId": trace, "SpanId": span, "SpanName": "demo.activity.proposed",
                    "SpanAttributes": dict(attrs)}
        db = [{**proposal, "ParentSpanId": "", "ScopeName": "ioa.observe.tracer",
               "ResourceAttributes": {"service.name": "noa-trip-planner-mas"}}]
        api = [{"session_id": trace, "span_id": span, "span_attributes": dict(attrs)}]
        auth = {"auditRecordId": "14fa9d2f-102a-4d78-a107-262d7309ded1", "traceId": trace,
                "spanId": span, "masId": "noa-mas", "sourceAgentId": "noa-caller",
                "destinationAgentId": "noa-planner", "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                "authorization": {"evaluationId": "eval-1", "messageId": "message-1",
                                  "sendTraceId": trace, "sendSpanId": "fedcba9876543210"}}
        observation = {key: value for key, value in auth.items() if key not in ("authorization", "returnedDisposition")}
        observation["auditRecordId"] = "b1b7c78b-5cbd-4ba8-86cb-3bd7056ea102"
        observation["responseObservation"] = {"authorizationRecordId": auth["auditRecordId"],
                                                "authorization": dict(auth["authorization"])}
        return proposal, [auth, observation], api, db, body

    def validate(self, fixture):
        proposal, records, api, db, body = fixture
        return self.verify.validate_allowed_pair(proposal, records, api, db,
            "noa-caller", "noa-planner", body)

    def test_exact_proposal_has_stored_authorization_and_linked_response(self):
        result = self.validate(self.fixture())
        self.assertEqual(result["authorization_record_id"], "14fa9d2f-102a-4d78-a107-262d7309ded1")
        self.assertEqual(result["response_record_id"], "b1b7c78b-5cbd-4ba8-86cb-3bd7056ea102")
        self.assertEqual(result["trace_id"], "1234567890abcdef1234567890abcdef")

    def test_proposal_from_a_parallel_pipeline_is_rejected(self):
        for field, value in (("ScopeName", "ioc-noa-demo-proposal"), ("service.name", "noa-caller")):
            with self.subTest(field=field):
                fixture = copy.deepcopy(self.fixture())
                if field == "ScopeName":
                    fixture[3][0][field] = value
                else:
                    fixture[3][0]["ResourceAttributes"][field] = value
                with self.assertRaises(AssertionError):
                    self.validate(fixture)

    def test_missing_or_wrong_linked_record_is_rejected(self):
        for mutation in ("no authorization", "no response", "wrong authorization ID", "non UUID", "duplicate response"):
            with self.subTest(mutation=mutation):
                fixture = copy.deepcopy(self.fixture())
                records = fixture[1]
                if mutation == "no authorization": del records[0]
                elif mutation == "no response": del records[1]
                elif mutation == "wrong authorization ID": records[1]["responseObservation"]["authorizationRecordId"] = "bfcc1c40-998f-4723-b966-1d86901706a8"
                elif mutation == "non UUID": records[0]["auditRecordId"] = "invented"
                else: records.append(copy.deepcopy(records[1]))
                with self.assertRaises((AssertionError, ValueError)):
                    self.validate(fixture)

    def test_invented_execution_state_or_failed_response_is_rejected(self):
        for record_index, key, value in ((0, "upstreamInvocation", "UPSTREAM_INVOCATION_STATE_COMPLETED"),
                                        (0, "appliedOutcome", "APPLIED_OUTCOME_ALLOWED"),
                                        (1, "upstreamInvocation", "UPSTREAM_INVOCATION_STATE_COMPLETED"),
                                        (0, "returnedDisposition", "DISPOSITION_ACTION_BLOCK")):
            with self.subTest(index=record_index, key=key):
                fixture = copy.deepcopy(self.fixture())
                fixture[1][record_index][key] = value
                with self.assertRaises(AssertionError): self.validate(fixture)
        fixture = copy.deepcopy(self.fixture())
        fixture[1][1]["responseObservation"]["errorCode"] = "timeout"
        with self.assertRaises(AssertionError): self.validate(fixture)

    def test_mismatched_references_identity_bytes_or_send_context_are_rejected(self):
        for mutation in ("DB trace", "OXP session", "DB source", "OXP destination", "body bytes", "hash", "response source", "response trace", "evaluation", "same send span"):
            with self.subTest(mutation=mutation):
                fixture = copy.deepcopy(self.fixture())
                proposal, records, api, db, body = fixture
                if mutation == "DB trace": db[0]["TraceId"] = "f" * 32
                elif mutation == "OXP session": api[0]["session_id"] = "f" * 32
                elif mutation == "DB source": db[0]["SpanAttributes"]["demo.source_agent_id"] = "other"
                elif mutation == "OXP destination": api[0]["span_attributes"]["demo.destination_agent_id"] = "other"
                elif mutation == "body bytes": db[0]["SpanAttributes"]["demo.activity.message"] = '{}'
                elif mutation == "hash": api[0]["span_attributes"]["demo.activity.sha256"] = "0" * 64
                elif mutation == "response source": records[1]["sourceAgentId"] = "other"
                elif mutation == "response trace": records[1]["traceId"] = "f" * 32
                elif mutation == "evaluation": records[1]["responseObservation"]["authorization"]["evaluationId"] = "different"
                else: records[0]["authorization"]["sendSpanId"] = proposal["SpanId"]
                with self.assertRaises(AssertionError): self.validate(fixture)

    def test_all_four_destinations_need_a_pair(self):
        pairs = [{"source_agent_id": "noa-caller", "destination_agent_id": "noa-planner"},
                 *[{"source_agent_id": "noa-moderator", "destination_agent_id": dest} for dest in
                   ("noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")]]
        self.verify.validate_coverage(pairs)
        for missing in range(4):
            with self.subTest(missing=missing):
                with self.assertRaises(AssertionError): self.verify.validate_coverage(pairs[:missing] + pairs[missing + 1:])

    def test_execution_counts_must_increase_at_each_real_destination(self):
        before = {"moderator": 2, "schedule-agent": 3, "itinerary-agent": 5,
                  "concierge-agent": 8, "mcp": 13, "llm": 21}
        after = {"moderator": 3, "schedule-agent": 4, "itinerary-agent": 6,
                 "concierge-agent": 9, "mcp": 16, "llm": 25}
        self.assertEqual(self.verify.validate_execution(before, after)["mcp"], 3)
        for missing in before:
            with self.subTest(missing=missing):
                bad = dict(after, **{missing: before[missing]})
                with self.assertRaises(AssertionError): self.verify.validate_execution(before, bad)
        with self.assertRaises(AssertionError): self.verify.validate_execution({}, {})

    def test_ingress_is_found_by_exact_body_even_on_a_separate_sdk_trace(self):
        ingress, _, _, _, body = self.fixture()
        specialists = []
        for index, destination in enumerate(("noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")):
            row = copy.deepcopy(ingress)
            row.update(TraceId="f" * 32, SpanId=str(index + 1) * 16)
            row["SpanAttributes"].update({"demo.trace_id": "f" * 32,
                "demo.source_agent_id": "noa-moderator", "demo.destination_agent_id": destination})
            specialists.append(row)
        proposals = self.verify.select_proposals(body, [ingress], specialists)
        self.assertEqual(proposals[0]["TraceId"], "1234567890abcdef1234567890abcdef")
        self.assertEqual(len(proposals), 4)
        for wrong in ([], [ingress, copy.deepcopy(ingress)]):
            with self.assertRaises(AssertionError): self.verify.select_proposals(body, wrong, specialists)
        wrong = copy.deepcopy(ingress)
        wrong["SpanAttributes"]["demo.activity.message"] = '{}'
        with self.assertRaises(AssertionError): self.verify.select_proposals(body, [wrong], specialists)
        with self.assertRaises(AssertionError): self.verify.select_proposals(body, [ingress], specialists[:-1])

    def test_persistence_poll_waits_for_response_after_allow_authorization(self):
        proposal, records, api, db, body = self.fixture()
        calls = []
        def read_records(trace, span):
            self.assertEqual((trace, span), ("1234567890abcdef1234567890abcdef", "0123456789abcdef"))
            calls.append(None)
            return records[:1] if len(calls) == 1 else records
        evidence = {}
        pair = self.verify.wait_allowed_pair(proposal, body, evidence,
            read_records=read_records, read_oxp=lambda trace: api,
            read_activity=lambda trace, span: db, timeout=1, poll_seconds=0)
        self.assertEqual(len(calls), 2)
        self.assertEqual(pair["response_record_id"], "b1b7c78b-5cbd-4ba8-86cb-3bd7056ea102")
        self.assertEqual(len(evidence["records"]), 2)

    def test_missing_persisted_reply_fails_with_the_observed_records_retained(self):
        proposal, records, api, db, body = self.fixture()
        evidence = {}
        with self.assertRaisesRegex(AssertionError, "Missing/ambiguous persisted"):
            self.verify.wait_allowed_pair(proposal, body, evidence,
                read_records=lambda trace, span: records[:1], read_oxp=lambda trace: api,
                read_activity=lambda trace, span: db, timeout=0, poll_seconds=0)
        self.assertEqual(evidence["records"], records[:1])


if __name__ == "__main__":
    unittest.main()
