#!/usr/bin/env python3
"""Real upstream SHADi/SLIM + mTLS Go adapter + journal/Postgres.

Uses the published CF contract TEST FIXTURE, not CF/OXP or an LLM demo.
All resources are disposable and isolated from running demos.
"""
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import urllib.request

from composed_envoy_e2e import docker, wait_until, http_ready, ROOT


def read(url):
    with urllib.request.urlopen(url, timeout=5) as response:
        return json.load(response)


def main():
    output = ROOT / "integration-results/shadi-verifier"
    output.mkdir(parents=True, exist_ok=True)
    (output / "evidence.json").unlink(missing_ok=True)
    images = {
        "host": "ioc-enforcement-shadi-host:dev",
        "verifier": "ioc-enforcement-shadi-verifier:dev",
        "fixture": "ioc-composed-fixture:integration",
        "mediation-core": "ioc-scaling-enforcement-mediation:integration",
    }
    # Always build the current source; do not silently test stale image tags.
    for key, file in [
        ("host", "deployments/docker/Dockerfile.ioc-shadi-host"),
        ("verifier", "deployments/docker/Dockerfile.ioc-shadi-verifier"),
        ("fixture", "scripts/integration/Dockerfile.fixture"),
        ("mediation-core", "deployments/docker/Dockerfile.ioc-mediation-core"),
    ]:
        if key == "host" and os.environ.get("SHADI_HOST_IMAGE_PREBUILT"):
            # CI builds the host from this checkout in an earlier step, with a layer cache that survives between runs
            # (the dependency layer is several minutes of Rust). It fails here if that step did not leave the image.
            docker("image", "inspect", images[key])
            continue
        # The host is Rust: a release build is slower than the 15 minute limit of each command, and this test does not
        # need optimized code. The published image is built in release mode by CI.
        profile =["--build-arg", "CARGO_PROFILE=dev"] if key == "host" else []
        docker("build", "--secret", "id=github_token,env=GITHUB_TOKEN", *profile, "-f", str(ROOT / file), "-t", images[key], str(ROOT), capture=False)
    # Exercise the actual Linux root/nonroot cleanup boundary, including failed setup.
    docker("run", "--rm", "--user", "0:0", "--entrypoint", "python",
           "-v", f"{ROOT}:/repo:ro", "-w", "/repo", images["host"],
           "-m", "unittest", "tests.demos.test_integration.DemoHostnameTest",
           "tests.demos.test_integration.CredentialCleanupTest", capture=False)
    prefix = "ioc-shadi-test-" + secrets.token_hex(5)
    containers = []
    report = {"passed": False, "cf": "contract fixture, not real CF/OXP", "cases": []}
    docker("network", "create", prefix)
    try:
        with tempfile.TemporaryDirectory(prefix=prefix) as tmp:
            tmp = Path(tmp)
            tmp.chmod(0o755)
            (tmp / "mas-id").write_text("fixture-mas")
            (tmp / "credentials").mkdir()
            def run(name, image, *args):
                container = prefix + "-" + name
                containers.append(container)
                docker("run", "-d", "--name", container, "--network", prefix, "--network-alias", name, *args, image)
                return container

            hosts = ["fixture-source", "inbound-allow", "block", "outage"]
            docker("run", "--rm", "--user", "0:0", "--entrypoint", "python", "-v", f"{tmp}/credentials:/output", "-v", f"{tmp}:/demo-state:ro",
                   "-v", f"{ROOT}/scripts/integration/credential_setup.py:/opt/integration-credential-setup.py:ro",
                   "-e", "DEMO_HOSTS=" + json.dumps(hosts), "-e", "DEMO_ROUTES=" + json.dumps([[hosts[0], n] for n in hosts[1:]]),
                   images["host"], "/opt/integration-credential-setup.py", "/opt/setup.py", "/output", str(os.getuid()), str(os.getgid()))
            password = secrets.token_hex(24)
            db = run("postgres", "postgres:17-alpine", "-e", "POSTGRES_DB=ioc_enforcement_proxy", "-e", f"POSTGRES_PASSWORD={password}", "--tmpfs", "/var/lib/postgresql/data")
            wait_until(lambda: docker("exec", db, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"), "Postgres")
            controller = run("mediation-core", images["mediation-core"], "-e", "DB_HOST=postgres", "-e", "DB_PORT=5432", "-e", "DB_USERNAME=postgres", "-e", f"DB_PASSWORD={password}",
                             "-e", "DB_NAME=ioc_enforcement_proxy", "-e", "BFF_GRPC_ALLOW_INSECURE_LOCAL=true", "-p", "127.0.0.1::8082")
            audit = "http://" + docker("port", controller, "8082/tcp") + "/v1/audit-records"
            wait_until(lambda: http_ready(audit), "journal")
            fixture = run("fixture", images["fixture"], "-p", "127.0.0.1::8080")
            counts = "http://" + docker("port", fixture, "8080/tcp") + "/counts"
            wait_until(lambda: http_ready(counts), "CF fixture")
            verifier = run("enforcement-shadi-verifier", images["verifier"], "-v", f"{tmp}/credentials/verifier:/credentials:ro",
                "-e", "SHADI_VERIFIER_CONFIG=/credentials/config.json", "-e", "SHADI_VERIFIER_TLS_CA_FILE=/credentials/ca.crt",
                "-e", "SHADI_VERIFIER_TLS_CERT_FILE=/credentials/client.crt", "-e", "SHADI_VERIFIER_TLS_KEY_FILE=/credentials/client.key",
                "-e", "CF_ENFORCEMENT_ADDRESS=fixture:50051", "-e", "CF_ENFORCEMENT_ALLOW_PLAINTEXT=true",
                "-e", "AUDIT_JOURNAL_ADDRESS=mediation-core:8081", "-e", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL=true",
                "-e", "MAX_MEDIATED_BODY_BYTES=65536", "-e", "AUDIT_CAPTURE_MAX_BYTES=4096",
                "-e", "AUDIT_REDACT_PATTERNS=[]", "-e", "ENFORCEMENT_FAILURE_POSTURE=fail_closed")
            for name in hosts[1:]:
                container = run(name, images["host"], "-v", f"{tmp}/credentials/{name}:/credentials:ro",
                                "-e", "HOST_ROLE=http-executor", "-e", "HOST_EXECUTOR_URL=http://fixture:8080/agent-execute")
                wait_until(lambda: docker("exec", container, "test", "-f", "/tmp/ready") or True, f"{name} receiver")
            sender = run(hosts[0], images["host"], "-v", f"{tmp}/credentials/{hosts[0]}:/credentials:ro", "-e", "HOST_ROLE=ingress", "-e", "RUST_LOG=warn,ioc_shadi_host=debug")
            wait_until(lambda: docker("exec", sender, "test", "-S", "/run/host/send.sock") or True, "sender socket")
            # A private socket is used only by this trusted test driver.
            client = '''import json,socket,struct,sys
s=socket.socket(socket.AF_UNIX);s.settimeout(25);s.connect('/run/host/send.sock')
data=sys.argv[1].encode();s.sendall(struct.pack('!I',len(data))+data)
f=s.makefile('rb');n=struct.unpack('!I',f.read(4))[0];print(f.read(n).decode())
'''
            def send(destination):
                trace, span = secrets.token_hex(16), secrets.token_hex(8)
                body = json.dumps({"message": "correlation-" + trace})
                value = {"destination": destination, "body": body, "activity": {"trace_id":trace,"span_id":span}, "decision_deadline_ms": int((time.time() + 2) * 1000), "event_id": "event-" + trace}
                result = json.loads(docker("exec", sender, "python", "-c", client, json.dumps(value)))
                return {"destination":destination,"trace":trace,"span":span,"body":body,"result":result}
            for dest in hosts[1:]:
                before = read(counts)["upstream"].get("/agent-execute", 0)
                case = send(dest)
                delta = read(counts)["upstream"].get("/agent-execute", 0) - before
                assert delta == (1 if dest == "inbound-allow" else 0), case
                if dest == "inbound-allow":
                    assert case["result"] == {"response":case["body"]}, case
                else:
                    assert case["result"].get("error") == ("blocked" if dest == "block" else "authorization_unavailable"), case
                report["cases"].append(case)
            with ThreadPoolExecutor(max_workers=4) as pool:
                concurrent = list(pool.map(send, ["inbound-allow"]*8))
            assert all(c["result"] == {"response":c["body"]} for c in concurrent), concurrent
            report["cases"] += concurrent
            def delivered():
                records = read(audit + "?pageSize=100").get("records", [])
                return len(records) == 22  # 11 authorizations and 11 host application confirmations.
            wait_until(delivered, "authorization and reply journal delivery")
            records = read(audit + "?pageSize=100")["records"]
            for case in report["cases"]:
                found = [r for r in records if r["traceId"] == case["trace"]]
                auth = [r for r in found if r.get("authorization")]
                replies = [r for r in found if r.get("responseObservation")]
                assert len(auth) == 1, found
                a = auth[0]
                assert a["spanId"] == case["span"]
                assert a["authorization"]["sendTraceId"] == case["trace"]
                assert a["authorization"]["sendSpanId"] != case["span"]
                assert not a.get("submittedForm", {}).get("body"), a
                assert a.get("appliedOutcome", "APPLIED_OUTCOME_UNSPECIFIED") == "APPLIED_OUTCOME_UNSPECIFIED", a
                assert a.get("upstreamInvocation", "UPSTREAM_INVOCATION_STATE_UNSPECIFIED") == "UPSTREAM_INVOCATION_STATE_UNSPECIFIED", a
                assert len(replies) == 1, found
                applied = replies[0]
                expected_outcome = {"inbound-allow":"APPLIED_OUTCOME_ALLOWED", "block":"APPLIED_OUTCOME_BLOCKED", "outage":"APPLIED_OUTCOME_DEGRADED"}[case["destination"]]
                assert applied["appliedOutcome"] == expected_outcome, applied
                expected_upstream = "UPSTREAM_INVOCATION_STATE_COMPLETED" if case["destination"] == "inbound-allow" else "UPSTREAM_INVOCATION_STATE_NOT_CALLED"
                assert applied["upstreamInvocation"] == expected_upstream, applied
                assert applied.get("returnedDisposition", "DISPOSITION_ACTION_UNSPECIFIED") == a.get("returnedDisposition", "DISPOSITION_ACTION_UNSPECIFIED"), applied
                if replies:
                    obs = replies[0]["responseObservation"]
                    assert obs["authorizationRecordId"] == a["auditRecordId"]
                    assert obs["authorization"]["evaluationId"] == a["authorization"]["evaluationId"]
                    linked = read(audit + "?authorizationRecordId=" + a["auditRecordId"])["records"]
                    assert len(linked) == 1 and linked[0]["auditRecordId"] == replies[0]["auditRecordId"]
            sender_logs = subprocess.check_output(["docker", "logs", sender], text=True, stderr=subprocess.STDOUT)
            assert sender_logs.count("SHADi sender transport prepared") == len(hosts) - 1, sender_logs
            report["prepared_connections"] = len(hosts) - 1
            report["decision_budget"] = "2s"
            metrics = read(audit.removesuffix("/audit-records") + "/metrics")
            outcomes = {item["value"]: int(item["count"]) for item in metrics["outcomes"]}
            assert int(metrics["observedRecords"]) == 11, metrics
            assert outcomes == {"allowed":9, "blocked":1, "degraded":1}, metrics
            # Restart only the disposable destination. A failed dispatch is never replayed;
            # a new message must recover without restarting the trusted sender.
            receiver = prefix + "-inbound-allow"
            docker("exec", receiver, "rm", "-f", "/tmp/ready")
            docker("restart", receiver)
            wait_until(lambda: docker("exec", receiver, "test", "-f", "/tmp/ready") or True, "restarted receiver")
            first = send("inbound-allow")
            recovery = [first]
            if first["result"].get("error"):
                recovery.append(send("inbound-allow"))
            assert recovery[-1]["result"] == {"response":recovery[-1]["body"]}, recovery
            before_recheck = read(counts)["upstream"].get("/agent-execute", 0)
            assert send("block")["result"] == {"error":"blocked"}
            assert send("outage")["result"] == {"error":"authorization_unavailable"}
            assert read(counts)["upstream"].get("/agent-execute", 0) == before_recheck
            report["peer_restart"] = {"passed": True, "fresh_dispatches": len(recovery), "other_peers_rechecked": True}
            report.update(passed=True, records=records, metrics=metrics, counts=read(counts), images={k:docker("image","inspect","--format","{{.Id}}",v) for k,v in images.items()})
    finally:
        for container in reversed(containers):
            logs = subprocess.run(["docker","logs",container], text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=30)
            (output / (container.removeprefix(prefix+"-")+".log")).write_text(logs.stdout)
            docker("rm","-f",container,check=False)
        docker("network","rm",prefix,check=False)
        (output / "evidence.json").write_text(json.dumps(report,indent=2)+"\n")
    print("Upstream SHADi + real SLIM + mTLS/journal/Postgres passed:", output)


if __name__ == "__main__":
    main()
