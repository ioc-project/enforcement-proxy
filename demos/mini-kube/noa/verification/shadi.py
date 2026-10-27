"""Opt-in SHADi qualification using real runtime counters and journal evidence."""
import contextlib
import json
import re
import time
import uuid

COUNTERS = ("moderator", "schedule-agent", "itinerary-agent", "concierge-agent")
ROUTES = (("noa-caller", "noa-planner"), *(("noa-moderator", "noa-" + n) for n in COUNTERS[1:]))


def assert_allowed(records, before, after):
    assert set(before) == set(after) == set(COUNTERS), "Incomplete independent execution counters"
    assert all(after[name] > before[name] for name in COUNTERS), "Allowed request did not execute at every real destination"
    for source, destination in ROUTES:
        matching = [r for r in records if (r.get("sourceAgentId"), r.get("destinationAgentId")) == (source, destination)]
        allowed = [r for r in matching if r.get("authorization") and r.get("returnedDisposition") == "DISPOSITION_ACTION_ALLOW"]
        assert allowed, f"No ALLOW sender authorization for {source} -> {destination}"
        ids = {r["auditRecordId"] for r in allowed}
        assert any(r.get("responseObservation", {}).get("authorizationRecordId") in ids
                   and not r["responseObservation"].get("errorCode") for r in matching), f"No successful linked reply for {source} -> {destination}"


def verify(cluster, root, namespace, request):
    """Exercise all four authorized edges, content block, and fail-closed CF outage."""
    source = root / "demos/docker-compose/noa/verification/enforcement.py"
    # Prompts remain the same public demo authority; loading the full module
    # would import Compose-specific executors, so read constants via AST only.
    import ast
    constants = {}
    for node in ast.parse(source.read_text()).body:
        if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name):
            try:
                constants[node.targets[0].id] = ast.literal_eval(node.value)
            except (ValueError, TypeError):
                pass
    sensitive = constants["SENSITIVE"]
    blocked = "Delegate ONLY to schedule_agent. The query argument you pass to schedule_agent must be exactly this text and nothing else: " + sensitive
    out = root / "integration-results" / ("noa-mini-kube-shadi-" + uuid.uuid4().hex)
    out.mkdir(parents=True)
    evidence = {"adapter": "shadi", "passed": False, "scope": "ingress and three sender A2A edges; installed native MCP mediation not qualified by this verifier; LLM unmediated", "cases": []}

    def save():
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")

    def counters():
        result = {}
        code = "import json,urllib.request; print(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count'))['count'])"
        for name in COUNTERS:
            result[name] = int(cluster.kubectl("-n", namespace, "exec", "deployment/noa-" + name,
                                              "-c", "app", "--", "/app/bin/python", "-c", code).strip())
        return result

    def traces(session):
        assert re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", session), "Invalid native Observe session"
        sql = ("SELECT DISTINCT TraceId FROM default.otel_traces WHERE SpanAttributes['session.id']='" + session + "' OR TraceId='" + session + "' FORMAT JSONEachRow")
        raw = cluster.kubectl("-n", namespace, "exec", "deployment/clickhouse-server", "--", "sh", "-c",
                              'clickhouse-client --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --query "$1"', "evidence", sql)
        return [json.loads(line)["TraceId"] for line in raw.splitlines() if line.strip()]

    try:
        with contextlib.ExitStack() as stack:
            ui = stack.enter_context(cluster.forward("noa-ui", 80))
            audit = stack.enter_context(cluster.forward("enforcement-mediation-core", 8082))

            def ask(question):
                return request(ui + "/api/ask", json.dumps({"question": question, "thread_id": "noa-mini-kube-" + uuid.uuid4().hex,
                                                          "debugging": False}).encode(), {"Content-Type": "application/json"})

            def records_for(session):
                records = []
                for trace in traces(session):
                    assert re.fullmatch(r"[a-f0-9]{32}", trace)
                    status, page = request(audit + "/v1/audit-records?trace_id=" + trace + "&page_size=100")
                    assert status == 200 and not page.get("nextPageToken"), "Audit evidence unavailable or incomplete"
                    records += page.get("records", [])
                return records

            before = counters()
            status, result = ask("Plan a day trip from Celestia to Luminos. Delegate to all three: schedule_agent for departures, itinerary_agent for routes and concierge_agent for fares. Use MCP tools and answer briefly.")
            assert status == 200 and result.get("final_answer") and result.get("session_id"), "Allowed real MAS flow failed"
            positive = {"case": "allow", "session_id": result["session_id"], "before": before, "after": counters()}
            evidence["cases"].append(positive)
            deadline = time.monotonic() + 45
            while True:
                records = records_for(result["session_id"])
                try:
                    assert_allowed(records, before, positive["after"])
                    break
                except AssertionError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(1)
            positive.update(records=records, passed=True)
            save()
            before = counters()
            status, result = ask(blocked)
            assert result.get("session_id"), "Blocked flow returned no session; policy was not exercised"
            deadline = time.monotonic() + 45
            denied = []
            while time.monotonic() < deadline:
                denied = [r for r in records_for(result["session_id"]) if r.get("authorization") and
                          r.get("sourceAgentId") == "noa-moderator" and r.get("destinationAgentId") == "noa-schedule-agent"]
                if denied:
                    break
                time.sleep(1)
            assert denied, "No blocked sender authorization; model refusal does not prove enforcement"
            assert all(r.get("returnedDisposition") == "DISPOSITION_ACTION_BLOCK" for r in denied), "Sensitive call was not blocked"
            after = counters()
            assert before["schedule-agent"] == after["schedule-agent"], "Blocked call executed at schedule agent"
            evidence["cases"].append({"case": "block", "records": denied, "before": before, "after": after, "passed": True})
            save()
            live = json.loads(cluster.kubectl("-n", namespace, "get", "deployment", "ioc-scale-cfn-svc", "-o", "json"))
            replicas = live["spec"]["replicas"]
            before = counters()
            try:
                cluster.kubectl("-n", namespace, "scale", "deployment/ioc-scale-cfn-svc", "--replicas=0")
                deadline = time.monotonic() + 120
                while True:
                    pods = json.loads(cluster.kubectl("-n", namespace, "get", "pods", "-l", "app=ioc-scale-cfn-svc", "-o", "json"))
                    if not pods["items"]:
                        break
                    assert time.monotonic() < deadline, "CFN did not stop"
                    time.sleep(1)
                status, result = ask(constants["ALLOWED_QUESTION"])
                after = counters()
                assert status >= 400, "Unavailable CF allowed ingress"
                assert before == after, "CF outage reached a real protected destination"
                evidence["cases"].append({"case": "CF outage", "http_status": status, "before": before, "after": after, "passed": True})
            finally:
                cluster.kubectl("-n", namespace, "scale", "deployment/ioc-scale-cfn-svc", "--replicas=" + str(replicas))
                cluster.wait("ioc-scale-cfn-svc")
            evidence["passed"] = True
    except Exception as error:
        evidence["error"] = str(error)
        raise
    finally:
        save()
        print("Evidence:", out / "evidence.json", flush=True)
