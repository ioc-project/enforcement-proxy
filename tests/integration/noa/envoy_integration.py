"""Real CF integration gates; recording destinations exist only in this test.

The native MAS/UI flow is qualified separately by verify.py. This driver uses
the deployed Envoy image, Go/Wasm libraries, mTLS and exact route tables against
real CF/Fake CE, replacing only upstream endpoints with an independent recorder.
No OXP proposal is published and no content-policy claim is made.
"""
import base64
import copy
import json
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.parse import urlencode
from urllib.request import urlopen
import uuid

ROOT = Path(__file__).resolve().parents[3]
DEMO = ROOT / "demos/docker-compose/noa"
AUDIT = os.getenv("DEMO_AUDIT_BASE_URL", "http://127.0.0.1:18082")
ENVOY = os.getenv("NOA_ENVOY_CONTAINER", "ioc-scale-demo-noa-enforcement-envoy")
CFN = os.getenv("NOA_CFN_CONTAINER", "ioc-scale-cfn-svc")
CE = os.getenv("NOA_CE_CONTAINER", "ioc-scale-demo-noa-fake-ce")
MAS = os.getenv("NOA_MAS_CONTAINER", "ioc-scale-demo-noa-api")
PROBE_IMAGE = os.getenv("NOA_PROBE_IMAGE", "ioc-noa-mas:dev")
SPECIALISTS = ("schedule_agent", "itinerary_agent", "concierge_agent")


def validate_native_execution(spans):
    completed = [span for span in spans if span.get("StatusCode") in ("Unset", "Ok", "OK")]
    successful = {span["SpanName"] for span in completed if span.get("ServiceName") == "noa-trip-planner-mas"}
    for name in SPECIALISTS:
        assert name + ".agent" in successful, f"No completed native specialist execution: {name}"
    assert "ChatOpenAI.chat" in successful, "No completed native LLM execution"
    assert any(span.get("ServiceName") == "noa-trip-planner-mcp" and span["SpanName"].endswith(".tool")
               for span in completed), "No completed tool execution at native MCP destination"


def native_execution_ready(spans):
    try:
        validate_native_execution(spans)
        return True
    except AssertionError:
        return False


def validate_beat(case, record, observations, *, beat):
    _, trace, span, _ = case["traceparent"].split("-")
    for key, value in {"traceId": trace, "spanId": span, "sourceAgentId": case["identity"],
                       "destinationAgentId": case["destination"], "route": case["path"],
                       "protocol": case["protocol"]}.items():
        assert record.get(key) == value, f"Audit binding mismatch: {key}"
    assert record.get("masId"), "Audit omitted configured MAS"
    form = record["submittedForm"]
    assert not form.get("truncated") and not form.get("redacted"), "Incomplete synthetic audit body"
    assert base64.b64decode(form["body"]) == case["body"].encode(), "Audit captured different bytes"
    matching = [row for row in observations if row.get("activity_traceparent", row["traceparent"]) == case["traceparent"]]
    if beat in ("allow", "native_context_only"):
        assert len(matching) == 1 and matching[0]["body"] == case["body"], "Allow did not execute exactly once with unchanged bytes"
        assert record["returnedDisposition"] == "DISPOSITION_ACTION_ALLOW"
        assert record["appliedOutcome"] == "APPLIED_OUTCOME_ALLOWED"
        assert record["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_COMPLETED"
        if beat == "native_context_only":
            assert matching[0]["traceparent"] == "", "Proxy manufactured a missing HTTP carrier"
    else:
        assert not matching, "Denied request reached independent upstream"
        assert record["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_NOT_CALLED"
        if beat == "block":
            assert record["returnedDisposition"] == "DISPOSITION_ACTION_BLOCK"
            assert record["appliedOutcome"] == "APPLIED_OUTCOME_BLOCKED"
            assert not record.get("degradationReason"), "Policy block confused with outage"
        else:
            assert beat == "outage"
            assert record.get("returnedDisposition", "DISPOSITION_ACTION_UNSPECIFIED") == "DISPOSITION_ACTION_UNSPECIFIED"
            assert record["appliedOutcome"] == "APPLIED_OUTCOME_DEGRADED"
            assert record.get("degradationReason"), "Outage was not labelled degraded"


def recording_config(config):
    result = copy.deepcopy(config)
    for cluster in result["static_resources"]["clusters"]:
        assert cluster["name"].startswith("noa-"), "Unexpected production cluster"
        cluster.pop("transport_socket", None)
        for endpoints in cluster["load_assignment"]["endpoints"]:
            for endpoint in endpoints["lb_endpoints"]:
                endpoint["endpoint"]["address"]["socket_address"] = {"address": "recorder", "port_value": 8080}
    result["admin"] = {"address": {"socket_address": {"address": "127.0.0.1", "port_value": 9901}}}
    return result


def validate_journal_metrics(stats):
    required = ("ioc.audit_journal_dropped_total", "ioc.audit_journal_delivery_failures_total", "ioc.audit_journal_queue_depth")
    metrics = [row for row in stats if any(name in row.get("name", "") for name in required)]
    for name in required:
        assert any(name in row["name"] for row in metrics), "Missing journal metric: " + name
    assert all(row["value"] == 0 for row in metrics), "Journal loss/failure/pending delivery"
    return metrics


# Test-only destination: no application/SDK imports, instrumentation or policy.
RECORDER = r'''
import json, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
rows, lock = [], threading.Lock()
class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args): pass
    def do_GET(self):
        with lock: body = json.dumps(rows if self.path == "/observations" else {"ready": True}).encode()
        self.send_response(200); self.end_headers(); self.wfile.write(body)
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("content-length", "0"))).decode()
        payload = json.loads(body)
        parent = payload.get("message", {}).get("metadata", {}).get("observe", {}).get("traceparent") or payload.get("params", {}).get("_meta", {}).get("traceparent") or self.headers.get("traceparent", "")
        with lock: rows.append({"path": self.path, "body": body, "traceparent": self.headers.get("traceparent", ""), "activity_traceparent": parent})
        self.send_response(200); self.send_header("content-type", "application/json"); self.end_headers()
        self.wfile.write(b'{"recorded":true}')
ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
'''

PROBE = r'''
import json, ssl, sys, urllib.request, urllib.error
items = json.loads(sys.argv[1]); results = []
for item in items:
    root = "/credentials/" + item["identity"]
    tls = ssl.create_default_context(cafile=root + "/ca.crt")
    tls.load_cert_chain(root + "/client.crt", root + "/client.key")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=tls))
    headers = {"content-type":"application/json"}
    if not item.get("omit_http_traceparent"):
        headers["traceparent"] = item["traceparent"]
    request = urllib.request.Request("https://envoy:" + str(item["port"]) + item["path"],
        data=item["body"].encode(), headers=headers)
    try:
        with opener.open(request, timeout=15) as response: status = response.status
    except urllib.error.HTTPError as error: status = error.code
    results.append(dict(item, status=status))
print(json.dumps(results))
'''


def docker(*args, input=None, timeout=180):
    return subprocess.check_output(["docker", *args], input=input, text=True, timeout=timeout).strip()


def inspect(name):
    return json.loads(docker("inspect", name))[0]


def wait_ready(predicate, description, timeout=60):
    deadline = time.monotonic() + timeout
    while True:
        try:
            if predicate():
                return
        except (subprocess.CalledProcessError, OSError):
            pass
        assert time.monotonic() < deadline, "Not ready: " + description
        time.sleep(.5)


def fixture_block():
    result = docker("exec", CE, "wget", "-qO-", "--post-data=", "http://127.0.0.1:18000/demo/decisions/block")
    return json.loads(result)["traceparent"]


def cleanup_resources(created, *, stopped_cfn):
    errors = []
    if stopped_cfn:
        try:
            docker("start", CFN)
            wait_ready(lambda: inspect(CFN)["State"].get("Health", {}).get("Status") == "healthy", "restored CFN")
        except Exception as error:
            errors.append(f"CFN restoration: {error}")
    for kind, name in reversed(created):
        try:
            docker("rm", "-f", name) if kind == "container" else docker("network", "rm", name)
        except Exception as error:
            errors.append(f"Cleanup {name}: {error}")
    return errors


def cases(beat):
    items = []
    for agent in SPECIALISTS:
        items += [("noa-moderator", "noa-" + agent.replace("_", "-"), "a2a",
                   f"/a2a/{agent}/{operation}", 8444) for operation in ("message:send", "message:stream")]
        items += [("noa-" + agent.replace("_", "-"), "noa-mcp", "mcp", f"/mcp-{kind}/{agent}", 8444)
                  for kind in ("call", "control")]
    items += [("noa-" + agent.replace("_", "-"), "noa-llm", "llm", f"/llm/{agent}/v1/chat/completions", 8444)
              for agent in ("moderator", *SPECIALISTS)]
    result = []
    for identity, destination, protocol, path, port in items:
        reference = fixture_block() if beat == "block" else f"00-{uuid.uuid4().hex}-{uuid.uuid4().hex[:16]}-01"
        # These are transport probes, not valid application tool/LLM invocations.
        result.append(dict(identity=identity, destination=destination, protocol=protocol,
                           path=path, port=port, traceparent=reference,
                           body=json.dumps({"message": {"metadata": {"observe": {"traceparent": reference}}, "parts": [{"text": "synthetic transport probe"}]}} if protocol == "a2a" else {"jsonrpc": "2.0", "id": 1, "method": "tools/call" if "/mcp-call/" in path else "initialize", "params": {"name": "synthetic", "_meta": {"traceparent": reference}}} if protocol == "mcp" else {"synthetic_integration_probe": reference})))
    assert len(result) == 16
    if beat == "native_context_only":
        result = [dict(item, omit_http_traceparent=True) for item in result if item["protocol"] in ("a2a", "mcp")]
    return result


def read_record(case):
    _, trace, span, _ = case["traceparent"].split("-")
    deadline = time.monotonic() + 20
    while True:
        with urlopen(AUDIT + "/v1/audit-records?" + urlencode({"trace_id": trace, "span_id": span}), timeout=5) as response:
            rows = json.load(response)["records"]
        assert len(rows) <= 1, "Duplicate audit for one controlled request"
        if rows and rows[0]["upstreamInvocation"] in ("UPSTREAM_INVOCATION_STATE_COMPLETED", "UPSTREAM_INVOCATION_STATE_NOT_CALLED"):
            return rows[0]
        assert time.monotonic() < deadline, "Final audit missing"
        time.sleep(.2)


def main():
    run = "noa-integration-" + str(uuid.uuid4())
    out = ROOT / "integration-results/noa" / run
    out.mkdir(parents=True)
    evidence = {"passed": False, "profile": "deterministic integration; not content-policy enforcement",
                "cases": [], "upstream_evidence": "isolated test-only HTTP recorder; native MAS flow qualified separately"}
    network, recorder, proxy = run + "-net", run + "-recorder", run + "-envoy"
    created, stopped_cfn = [], False
    deployed = inspect(ENVOY)
    ce_env = dict(value.split("=", 1) for value in inspect(CE)["Config"]["Env"])
    assert not ce_env.get("OXP_API_URL"), "NOA Fake CE is not in approved deterministic mode"
    assert inspect(CFN)["State"]["Running"], "CFN must start healthy"
    evidence["images"] = {name: inspect(name)["Image"] for name in (ENVOY, CE, MAS)}
    credentials = Path(os.getenv("NOA_ENVOY_CREDENTIALS", str(DEMO / ".local/envoy-credentials")))
    try:
        config = json.loads(docker("run", "--rm", "--network", "none", "-v", f"{credentials / 'envoy'}:/config:ro",
            "--entrypoint", "python", "ioc-demo-envoy-setup:dev", "-c",
            "import json,yaml; print(json.dumps(yaml.safe_load(open('/config/envoy.yaml'))))"))
        controlled = recording_config(config)
        (out / "envoy.json").write_text(json.dumps(controlled))
        evidence["configuration"] = "Production listeners/routes/filter chain and sidecar tables; only upstream endpoints replaced"
        default_net = os.getenv("NOA_RUNTIME_NETWORK") or next(
            name for name in deployed["NetworkSettings"]["Networks"]
            if name.endswith(("_default", "-default")))
        docker("network", "create", network); created.append(("network", network))
        docker("run", "-d", "--name", recorder, "--network", network, "--network-alias", "recorder",
               "--entrypoint", "/app/bin/python", PROBE_IMAGE, "-c", RECORDER)
        created.append(("container", recorder))
        command = ["create", "--name", proxy, "--network", default_net]
        for mount in deployed["Mounts"]:
            source = mount.get("Name") if mount["Type"] == "volume" else str(credentials / "envoy")
            command += ["-v", f"{source}:{mount['Destination']}:ro"]
        command += ["-v", f"{out / 'envoy.json'}:/test/envoy.json:ro"]
        for value in deployed["Config"]["Env"]:
            if value.split("=", 1)[0].startswith(("CF_ENFORCEMENT_", "AUDIT_", "MAX_MEDIATED_", "ENFORCEMENT_")):
                command += ["-e", value]
        docker(*command, deployed["Image"], "-c", "/test/envoy.json", "--concurrency", "2", "--log-level", "warn")
        created.append(("container", proxy))
        docker("network", "connect", "--alias", "envoy", network, proxy)
        docker("start", proxy)
        def admin():
            code = "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:9901/stats?format=json',timeout=2).read().decode())"
            return json.loads(docker("run", "--rm", "--network", "container:" + proxy,
                "--entrypoint", "/app/bin/python", PROBE_IMAGE, "-c", code))
        wait_ready(lambda: admin(), "controlled Envoy")
        # STRICT_DNS resolves test destinations asynchronously; readiness alone is not enough.
        wait_ready(lambda: any(row.get("name", "").endswith("noa-llm.membership_total") and row["value"] == 1
                              for row in admin()["stats"]), "recording upstream DNS")
        def observations():
            code = "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8080/observations').read().decode())"
            return json.loads(docker("exec", recorder, "/app/bin/python", "-c", code))
        for beat in ("allow", "native_context_only", "block", "outage"):
            if beat == "outage":
                stopped_cfn = True
                docker("stop", CFN)
            items = cases(beat)
            results = json.loads(docker("run", "--rm", "--network", network, "--user", "0:0",
                "-v", f"{credentials}:/credentials:ro", "--entrypoint", "/app/bin/python",
                PROBE_IMAGE, "-c", PROBE, json.dumps(items)))
            observed = observations()
            for result in results:
                assert result["status"] == (200 if beat in ("allow", "native_context_only") else 403), result
                record = read_record(result)
                validate_beat(result, record, observed, beat=beat)
                evidence["cases"].append(dict(beat=beat, request=result, audit=record))
            print(f"PASS {beat}: {len(items)} MAS routes, exact audits, independent upstream observations", flush=True)
        evidence["upstream_observations"] = observations()
        assert len(evidence["upstream_observations"]) == 28, "Unexpected uncorrelated upstream invocation"
        evidence["journal_metrics"] = validate_journal_metrics(admin()["stats"])
        evidence["passed"] = True
    except Exception as error:
        evidence["error"] = f"{type(error).__name__}: {error}"
        if any(name == proxy for _, name in created):
            logs = subprocess.run(["docker", "logs", proxy], capture_output=True, text=True, timeout=10)
            evidence["envoy_logs"] = logs.stdout + logs.stderr
        raise
    finally:
        original_error = sys.exc_info()[0]
        cleanup_errors = cleanup_resources(created, stopped_cfn=stopped_cfn)
        if cleanup_errors:
            evidence.update(passed=False, cleanup_errors=cleanup_errors)
        else:
            evidence["cleanup"] = "CFN restored; isolated containers/network removed; production Envoy unchanged"
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
        print("Evidence:", out / "evidence.json", flush=True)
        if cleanup_errors and not original_error:
            raise RuntimeError("; ".join(cleanup_errors))


if __name__ == "__main__":
    main()
