"""Correlate real normal-run SHADi authorizations, replies and execution."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from urllib.parse import urlencode
from urllib.request import urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / "demos/shared/verification/lib"))
from evidence import db_activity

AUDIT = os.getenv("DEMO_AUDIT_BASE_URL", "http://127.0.0.1:18082")
OXP = os.getenv("OXP_API_BASE_URL", "http://127.0.0.1:8081")

DESTINATIONS = ("noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")
# SHADi governs ingress/A2A only. MCP and LLM stay native direct clients and
# are evidenced in the real flow via Observe, not invented counter endpoints.
COUNTERS = ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")


def _uuid(value):
    assert isinstance(value, str) and str(uuid.UUID(value)) == value, "Missing/noncanonical stored audit UUID"


def _unspecified(record):
    assert record.get("appliedOutcome", "APPLIED_OUTCOME_UNSPECIFIED") == "APPLIED_OUTCOME_UNSPECIFIED", "SHADi must not invent an applied outcome"
    assert record.get("upstreamInvocation", "UPSTREAM_INVOCATION_STATE_UNSPECIFIED") == "UPSTREAM_INVOCATION_STATE_UNSPECIFIED", "SHADi must not invent upstream execution"


def validate_allowed_pair(proposal, records, oxp_spans, db_rows, source, destination, body):
    """Require one persisted authorization and response for the exact proposal."""
    trace, span = proposal["TraceId"], proposal["SpanId"]
    assert re.fullmatch(r"[0-9a-f]{32}", trace) and trace != "0" * 32
    assert re.fullmatch(r"[0-9a-f]{16}", span) and span != "0" * 16
    assert proposal["SpanName"] == "demo.activity.proposed"
    assert isinstance(json.loads(body), dict), "Proposal must contain a JSON object"
    auths = [record for record in records if record.get("authorization")]
    replies = [record for record in records if record.get("responseObservation")]
    assert len(auths) == len(replies) == 1 and len(records) == 2, "Missing/ambiguous persisted authorization-response pair"
    auth, reply = auths[0], replies[0]
    _uuid(auth["auditRecordId"])
    _uuid(reply["auditRecordId"])
    assert auth["auditRecordId"] != reply["auditRecordId"]
    assert not auth.get("responseObservation") and not reply.get("authorization")
    assert auth["returnedDisposition"] == "DISPOSITION_ACTION_ALLOW", "Normal dispatch was not allowed"
    assert not auth.get("degradationReason"), "Allowed authorization degraded"
    mas = proposal["SpanAttributes"]["demo.mas_id"]
    assert mas, "Missing proposal MAS identity"
    for record in (auth, reply):
        assert (record["traceId"], record["spanId"]) == (trace, span), "Audit reference mismatch"
        assert (record["masId"], record["sourceAgentId"], record["destinationAgentId"]) == (mas, source, destination), "Audit identity mismatch"
        assert not record.get("submittedForm", {}).get("body"), "SHADi authorization remains metadata-only"
        _unspecified(record)
    context = auth["authorization"]
    assert context["sendTraceId"] == trace
    assert re.fullmatch(r"[0-9a-f]{16}", context["sendSpanId"]) and context["sendSpanId"] not in (span, "0" * 16)
    assert context.get("evaluationId") and context.get("messageId")
    observation = reply["responseObservation"]
    assert observation["authorizationRecordId"] == auth["auditRecordId"], "Response links to a different authorization UUID"
    for key in ("evaluationId", "messageId", "sendTraceId", "sendSpanId"):
        assert observation["authorization"][key] == context[key], f"Response authorization mismatch: {key}"
    assert not observation.get("errorCode"), "Allowed dispatch reported a transport/remote error"
    assert reply.get("returnedDisposition", "DISPOSITION_ACTION_UNSPECIFIED") == "DISPOSITION_ACTION_UNSPECIFIED"
    api = [row for row in oxp_spans if row["span_id"] == span]
    db = [row for row in db_rows if row["TraceId"] == trace and row["SpanId"] == span]
    assert len(api) == len(db) == 1, "Missing/ambiguous OXP/ClickHouse proposal pair"
    assert api[0]["session_id"] == trace
    expected = {"demo.trace_id": trace, "demo.mas_id": mas, "demo.source_agent_id": source,
                "demo.destination_agent_id": destination, "demo.activity.phase": "proposed",
                "demo.activity.text": body.decode(), "demo.activity.message": body.decode(),
                "demo.activity.sha256": hashlib.sha256(body).hexdigest()}
    for attrs in (proposal["SpanAttributes"], api[0]["span_attributes"], db[0]["SpanAttributes"]):
        for key, value in expected.items():
            assert attrs.get(key) == value, f"Proposal evidence mismatch: {key}"
    resource = db[0]["ResourceAttributes"]
    assert db[0]["ScopeName"] == "ioa.observe.tracer", "Proposal bypassed Observe"
    assert resource.get("service.name") == "noa-trip-planner-mas"
    return {"trace_id": trace, "span_id": span, "mas_id": mas,
            "source_agent_id": source, "destination_agent_id": destination,
            "body": body.decode(), "sha256": expected["demo.activity.sha256"],
            "authorization_record_id": auth["auditRecordId"], "response_record_id": reply["auditRecordId"],
            "authorization": auth, "response_observation": reply,
            "oxp_activity": api[0], "clickhouse_activity": db[0]}


def validate_coverage(pairs):
    expected = {("noa-caller", "noa-planner"), *[("noa-moderator", dest) for dest in DESTINATIONS]}
    actual = {(pair["source_agent_id"], pair["destination_agent_id"]) for pair in pairs}
    assert actual == expected, f"Missing/unexpected SHADi allow routes: {expected - actual}; {actual - expected}"


def validate_execution(before, after):
    assert set(before) == set(after) == set(COUNTERS), "Incomplete independent SHADi runtime execution counters"
    for role in COUNTERS:
        assert type(before[role]) is int and type(after[role]) is int and before[role] >= 0
        assert after[role] > before[role], f"Allowed normal request did not execute at {role}"
    return {role: after[role] - before[role] for role in COUNTERS}


def select_proposals(body, ingress_rows, sdk_spans):
    """Ingress can precede the SDK session and have a different trace identity."""
    assert len(ingress_rows) == 1, "Missing/ambiguous ingress proposal for exact normal request bytes"
    ingress = ingress_rows[0]
    attrs = ingress["SpanAttributes"]
    assert ingress["SpanName"] == "demo.activity.proposed"
    assert (attrs["demo.source_agent_id"], attrs["demo.destination_agent_id"]) == ("noa-caller", "noa-planner")
    assert attrs["demo.activity.message"].encode() == body
    assert attrs["demo.activity.sha256"] == hashlib.sha256(body).hexdigest()
    specialists = [row for row in sdk_spans if row["SpanName"] == "demo.activity.proposed"
                   and row.get("SpanAttributes", {}).get("demo.source_agent_id") == "noa-moderator"
                   and row["SpanAttributes"].get("demo.destination_agent_id") in DESTINATIONS]
    proposals = [ingress, *specialists]
    validate_coverage([{"source_agent_id": row["SpanAttributes"]["demo.source_agent_id"],
                        "destination_agent_id": row["SpanAttributes"]["demo.destination_agent_id"]}
                       for row in proposals])
    references = [(row["TraceId"], row["SpanId"]) for row in proposals]
    assert len(set(references)) == len(references), "Duplicate normal-run activity reference"
    return proposals


def _get(url):
    with urlopen(url, timeout=10) as response:
        return json.load(response)


def _records(trace, span):
    return _get(AUDIT + "/v1/audit-records?" + urlencode({
        "trace_id": trace, "span_id": span, "page_size": 100}))["records"]


def _oxp(trace):
    return _get(OXP + "/api/v1/sessions/" + trace + "/spans?limit=500")["spans"]


def ingress_activity(body):
    """Use the unique request's exact bytes hash, never infer its SDK trace."""
    digest = hashlib.sha256(body).hexdigest()
    query = ("SELECT TraceId, SpanId, ParentSpanId, SpanName, SpanAttributes, ResourceAttributes "
             "FROM default.otel_traces WHERE SpanName='demo.activity.proposed' "
             "AND SpanAttributes['demo.source_agent_id']='noa-caller' "
             "AND SpanAttributes['demo.destination_agent_id']='noa-planner' "
             f"AND SpanAttributes['demo.activity.sha256']='{digest}' FORMAT JSONEachRow")
    output = subprocess.check_output(["docker", "exec", os.getenv("OXP_CLICKHOUSE_CONTAINER", "ioc-scale-oxp-clickhouse"),
        "clickhouse-client", "--query", query], text=True)
    return [json.loads(line) for line in output.splitlines() if line]


def wait_allowed_pair(proposal, body, evidence, *, read_records=_records, read_oxp=_oxp,
                      read_activity=db_activity, timeout=30, poll_seconds=.25):
    """A delivery ACK is insufficient; both independently persisted rows must exist."""
    trace, span = proposal["TraceId"], proposal["SpanId"]
    deadline = time.monotonic() + timeout
    while True:
        records = read_records(trace, span)
        api, db = read_oxp(trace), read_activity(trace, span)
        evidence.update(proposal=proposal, records=records, oxp_spans=api, clickhouse_rows=db)
        complete = (any(record.get("authorization") for record in records)
                    and any(record.get("responseObservation") for record in records)
                    and any(row["span_id"] == span for row in api)
                    and any(row["TraceId"] == trace and row["SpanId"] == span for row in db))
        if complete or time.monotonic() >= deadline:
            attrs = proposal["SpanAttributes"]
            return validate_allowed_pair(proposal, records, api, db,
                attrs["demo.source_agent_id"], attrs["demo.destination_agent_id"], body)
        time.sleep(poll_seconds)


def qualify_shadi_allow(body, sdk_spans, report):
    """Populate reviewable evidence for every normal ingress/specialist send."""
    report.update(passed=False, pairs=[], activities=[])
    proposals = select_proposals(body, ingress_activity(body), sdk_spans)
    for proposal in proposals:
        activity = {}
        report["activities"].append(activity)
        exact_body = body if proposal is proposals[0] else proposal["SpanAttributes"]["demo.activity.message"].encode()
        report["pairs"].append(wait_allowed_pair(proposal, exact_body, activity))
    validate_coverage(report["pairs"])
    report["passed"] = True
