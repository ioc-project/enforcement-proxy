#!/usr/bin/env python3
"""Opt-in real Istio Envoy/Go/Wasm trace regression in unique Docker resources.

Uses protocol-fixture CF, journal, upstream and OTLP collectors. No Kubernetes,
real CF/CE, OXP or production deployment qualification is implied.
"""
import argparse
import sys
import base64
import datetime
import hashlib
import http.client
import json
from pathlib import Path
import re
import secrets
import subprocess
import time
import urllib.request

PINNED_ISTIO = "docker.io/istio/proxyv2@sha256:33d4df3e5ada35be28e86fd84212cab895cd506405f3f5eb3dd4c0a33d90c881"
TRACE = "11111111111111111111111111111111"
PARENT = "2222222222222222"
SPOOF_TRACE = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
SPOOF_SPAN = "bbbbbbbbbbbbbbbb"
CASES = [
    ("no-header-sampled", 100, "external", [], 200, "01"),
    ("no-header-unsampled", 0, "external", [], 200, "00"),
    ("fixed-sampled", 100, "external", [("traceparent", f"00-{TRACE}-{PARENT}-01"), ("tracestate", "fixture=preserved")], 200, "01"),
    ("fixed-unsampled", 100, "external", [("traceparent", f"00-{TRACE}-{PARENT}-00"), ("tracestate", "fixture=preserved")], 200, "00"),
    ("malformed-original", 100, "external", [("traceparent", "invalid")], 403, None),
    ("duplicate-original", 100, "external", [("traceparent", f"00-{TRACE}-{PARENT}-01"), ("traceparent", f"00-{TRACE}-{PARENT}-01")], 403, None),
    ("empty-original", 100, "external", [("traceparent", "")], 403, None),
    ("spoofed-bridge", 100, "external", [("x-ioc-active-trace-id", SPOOF_TRACE), ("x-ioc-active-span-id", SPOOF_SPAN)], 200, "01"),
    ("boundary-sampled", 100, "boundary", [], 200, "01"),
    ("boundary-unsampled", 0, "boundary", [], 200, "00"),
]


def bridge_filter():
    # Same native configuration as operator.activeSpanBridgePatch. Only its
    # location changes from an xDS insertion to this isolated static bootstrap.
    return {"name": "ioc.active_span_bridge", "typed_config": {
        "@type": "type.googleapis.com/envoy.extensions.filters.http.header_mutation.v3.HeaderMutation",
        "mutations": {"request_mutations": [{"append": {
            "header": {"key": key, "value": value},
            "append_action": "OVERWRITE_IF_EXISTS_OR_ADD", "keep_empty_value": True,
        }} for key, value in (("x-ioc-active-trace-id", "%TRACE_ID%"), ("x-ioc-active-span-id", "%SPAN_ID%"))]}}}


def bootstrap(without_bridge=False):
    listeners = []
    for sampling, port in ((100, 18080), (0, 18081)):
        filters = [{"name": "ioc.traceparent", "typed_config": {
            "@type": "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm",
            "config": {"name": "ioc.traceparent", "root_id": "ioc_traceparent", "vm_config": {
                "vm_id": "ioc_traceparent_vm", "runtime": "envoy.wasm.runtime.v8",
                "code": {"local": {"filename": "/wasm.wasm"}}},
                "configuration": {"@type": "type.googleapis.com/google.protobuf.StringValue", "value": '{"mode":"preserve"}'}}}}]
        if not without_bridge:
            filters.append(bridge_filter())
        filters += [{"name": "envoy.filters.http.golang", "typed_config": {
            "@type": "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config",
            "library_id": "ioc-sidecar-core", "library_path": "/plugin.so", "plugin_name": "ioc_sidecar_core",
            "plugin_config": {"@type": "type.googleapis.com/google.protobuf.StringValue", "value": json.dumps({
                "spec_path": "/config/profile.json", "direction": "inbound", "active_span_bridge": True})}}},
            {"name": "envoy.filters.http.router", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}}]
        hcm = {"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager",
               "stat_prefix": f"trace_bridge_{sampling}", "tracing": {
                   "client_sampling": {"value": sampling}, "random_sampling": {"value": sampling}, "overall_sampling": {"value": sampling},
                   "provider": {"name": "envoy.tracers.opentelemetry", "typed_config": {
                       "@type": "type.googleapis.com/envoy.config.trace.v3.OpenTelemetryConfig",
                       "grpc_service": {"envoy_grpc": {"cluster_name": "collector"}},
                       "service_name": f"trace-bridge-{sampling}"}}},
               "route_config": {"name": "local", "virtual_hosts": [{"name": "fixture", "domains": ["*"], "routes": [
                   {"match": {"prefix": "/"}, "route": {"cluster": "fixture"}}]}]}, "http_filters": filters}
        listeners.append({"name": f"trace-{sampling}", "address": {"socket_address": {"address": "0.0.0.0", "port_value": port}},
                          "filter_chains": [{"filters": [{"name": "envoy.filters.network.http_connection_manager", "typed_config": hcm}]}]})
    clusters = []
    for name, port in (("fixture", 8080), ("collector", 50051)):
        cluster = {"name": name, "type": "STRICT_DNS", "connect_timeout": "1s", "load_assignment": {
            "cluster_name": name, "endpoints": [{"lb_endpoints": [{"endpoint": {"address": {
                "socket_address": {"address": "fixture", "port_value": port}}}}]}]}}
        if name == "collector":
            cluster["http2_protocol_options"] = {}
        clusters.append(cluster)
    return {"admin": {"address": {"socket_address": {"address": "0.0.0.0", "port_value": 9901}}},
            "static_resources": {"listeners": listeners, "clusters": clusters}}


def profile():
    routes = []
    for name, _, kind, _, _, _ in CASES:
        routes.append({"path": "/" + name, "mas_id": "test-mas", "source_agent_id": "source", "destination_agent_id": kind + "-" + name,
                       "protocol": "http", "item_kind": "tool_call", "operating_model": "blackbox" if kind == "boundary" else "white-box",
                       "activity_profile": kind, **({"activity_context": "http"} if kind == "external" else {}),
                       "allow_insecure_local": True, "upstream_cluster": "fixture"})
    return {"mediation": {"inbound": {"routes": routes}, "outbound": {"routes": []}}}


def raw_request(address, path, body, headers):
    host, port = address.rsplit(":", 1)
    connection = http.client.HTTPConnection(host, int(port), timeout=10)
    try:
        connection.putrequest("POST", path)
        connection.putheader("content-type", "application/json")
        connection.putheader("content-length", str(len(body)))
        for key, value in headers:
            connection.putheader(key, value)
        connection.endheaders(body)
        response = connection.getresponse()
        return {"status": response.status, "headers": response.getheaders(), "body": response.read().decode()}
    finally:
        connection.close()


def get_json(url):
    with urllib.request.urlopen(url, timeout=3) as response:
        return json.load(response)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--plugin", required=True, type=Path)
    parser.add_argument("--fixture-binary", required=True, type=Path)
    parser.add_argument("--wasm-image", required=True)
    parser.add_argument("--envoy-image", default=PINNED_ISTIO)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--without-bridge", action="store_true", help="negative control: regression must fail without native bridge")
    parser.add_argument("--expect-negative-control", action="store_true", help="succeed only if omitting the bridge produces the exact expected behavioral failures")
    args = parser.parse_args()
    if args.expect_negative_control and not args.without_bridge:
        parser.error("--expect-negative-control requires --without-bridge")
    args.output.mkdir(parents=True, exist_ok=False)
    output = args.output.resolve()
    output.chmod(0o755)
    prefix = "ioc-istio-trace-bridge-" + secrets.token_hex(6)
    containers = []
    network = False
    summary = {"passed": False, "scope": __doc__, "negativeControl": args.without_bridge, "cases": []}

    def save(name, value):
        (output / name).write_text(value if isinstance(value, str) else json.dumps(value, indent=2))

    def docker(*command, check=True):
        result = subprocess.run(["docker", *map(str, command)], text=True, capture_output=True)
        with (output / "commands.log").open("a") as log:
            log.write(json.dumps(["docker", *map(str, command)]) + "\n" + result.stdout + result.stderr)
        if check and result.returncode:
            raise RuntimeError("Docker command failed: " + result.stderr)
        return (result.stdout + result.stderr if command and command[0] == "logs" else result.stdout).strip()

    try:
        save("started-utc.txt", datetime.datetime.now(datetime.timezone.utc).isoformat())
        save("envoy.json", bootstrap(args.without_bridge))
        save("profile.json", profile())
        artifact_metadata = {"envoyImage": args.envoy_image, "wasmImage": args.wasm_image,
                             "pluginSHA256": hashlib.sha256(args.plugin.read_bytes()).hexdigest(),
                             "fixtureSHA256": hashlib.sha256(args.fixture_binary.read_bytes()).hexdigest()}
        for key, reference in (("envoy", args.envoy_image), ("wasm", args.wasm_image)):
            artifact_metadata[key + "ImageID"] = json.loads(docker("image", "inspect", reference))[0]["Id"]
        wasm_container = prefix + "-wasm"
        containers.append(wasm_container)
        docker("create", "--name", wasm_container, args.wasm_image)
        docker("cp", wasm_container + ":/ioc_traceparent.wasm", output / "traceparent.wasm")
        artifact_metadata["wasmSHA256"] = hashlib.sha256((output / "traceparent.wasm").read_bytes()).hexdigest()
        save("artifacts.json", artifact_metadata)
        docker("network", "create", prefix)
        network = True
        fixture = prefix + "-fixture"
        containers.append(fixture)
        docker("run", "-d", "--name", fixture, "--network", prefix, "--network-alias", "fixture", "-p", "127.0.0.1::8080",
               "-v", str(args.fixture_binary.resolve()) + ":/fixture:ro", "debian:bookworm-slim", "/fixture")
        evidence_url = "http://" + docker("port", fixture, "8080/tcp") + "/evidence"
        environment = {"CF_ENFORCEMENT_ADDRESS": "fixture:50051", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true",
                       "AUDIT_JOURNAL_ADDRESS": "fixture:50051", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true",
                       "CF_ENFORCEMENT_TIMEOUT": "2s", "AUDIT_CAPTURE_MAX_BYTES": "65536", "AUDIT_REDACT_PATTERNS": "[]",
                       "MAX_MEDIATED_BODY_BYTES": "65536", "BOUNDARY_ACTIVITY_ENABLED": "true", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL": "true",
                       "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://fixture:8080/v1/traces", "BOUNDARY_HOLD_TIMEOUT": "5s",
                       "OTEL_SERVICE_NAME": "trace-bridge-boundary", "ENFORCEMENT_FAILURE_POSTURE": "fail_closed",
                       "LOG_FORMAT": "json", "LOG_LEVEL": "info", "NO_COLOR": "1"}
        env_args = [item for key, value in environment.items() for item in ("-e", key + "=" + value)]
        envoy = prefix + "-envoy"
        containers.append(envoy)
        docker("run", "-d", "--name", envoy, "--network", prefix, "-p", "127.0.0.1::18080", "-p", "127.0.0.1::18081", "-p", "127.0.0.1::9901",
               "--entrypoint", "/usr/local/bin/envoy", "-v", str(output) + ":/config:ro", "-v", str(args.plugin.resolve()) + ":/plugin.so:ro",
               "-v", str(output / "traceparent.wasm") + ":/wasm.wasm:ro", *env_args, args.envoy_image,
               "-c", "/config/envoy.json", "--concurrency", "1", "--log-level", "warn")
        addresses = {100: docker("port", envoy, "18080/tcp"), 0: docker("port", envoy, "18081/tcp")}
        admin = "http://" + docker("port", envoy, "9901/tcp")
        for attempt in range(100):
            try:
                get_json(evidence_url)
                with urllib.request.urlopen(admin + "/ready", timeout=1) as response:
                    assert response.status == 200
                break
            except (OSError, AssertionError):
                if attempt == 99:
                    raise RuntimeError("fixture/Envoy readiness did not succeed")
                time.sleep(.1)
        save("config-dump.json", get_json(admin + "/config_dump"))
        results = []
        for name, sampling, kind, headers, expected_status, flags in CASES:
            body = json.dumps({"qualificationMarker": prefix + "-" + name}, separators=(",", ":")).encode()
            before = get_json(evidence_url)
            request = {"path": "/" + name, "headers": headers, "body": body.decode(), "samplingPercent": sampling, "activityProfile": kind}
            save(name + "-request.json", request)
            response = raw_request(addresses[sampling], "/" + name, body, headers)
            save(name + "-response.json", response)
            encoded = base64.b64encode(body).decode()
            for attempt in range(100):
                evidence = get_json(evidence_url)
                rows = [r for r in evidence["records"] if r.get("submittedForm", {}).get("body") == encoded]
                if len(rows) == 1:
                    break
                time.sleep(.05)
            save(name + "-before.json", before)
            save(name + "-after.json", evidence)
            upstream = [u for u in evidence["upstream"] if u["path"] == "/" + name]
            cf_requests = [c for c in evidence["cfRequests"] if c.get("payload", {}).get("destinationAgentId") == kind + "-" + name]
            results.append({"name": name, "kind": kind, "sampling": sampling, "expectedStatus": expected_status, "flags": flags,
                            "request": request, "response": response, "audit": rows, "upstream": upstream, "cf": cf_requests})
        # Give OTel batching a bounded opportunity to flush and persist raw
        # evidence before evaluating any assertions. No requests are repeated.
        for attempt in range(100):
            evidence = get_json(evidence_url)
            expected_hcm = []
            for result in results:
                if result["flags"] == "01" and len(result["upstream"]) == 1:
                    parent = result["upstream"][0]["headers"].get("Traceparent", [""])[0].split("-")
                    if len(parent) == 4:
                        expected_hcm.append((parent[1], parent[2]))
            exported_hcm = {(s["traceId"], s["spanId"]) for s in evidence["spans"] if s["name"] != "ioc.http.proposed"}
            boundary_count = len([s for s in evidence["spans"] if s["name"] == "ioc.http.proposed"])
            expected_boundary_count = 0 if args.without_bridge else 2
            if boundary_count == expected_boundary_count and all(key in exported_hcm for key in expected_hcm):
                break
            time.sleep(.1)
        save("final-evidence.json", evidence)
        logs = docker("logs", envoy, check=False)
        save("envoy.log", logs)
        save("stats.json", get_json(admin + "/stats?format=json"))
        structured_logs = []
        for line in logs.splitlines():
            try:
                structured_logs.append(json.loads(line))
            except json.JSONDecodeError:
                pass
        for result in results:
            ids = {record["auditRecordId"] for record in result["audit"]}
            result["filterApplied"] = [line for line in structured_logs if line.get("stage") == "enforcement.applied" and line.get("audit_record_id") in ids]
            result["filterHeaders"] = [line for line in structured_logs if line.get("stage") == "headers.received" and line.get("route") == result["request"]["path"]]
            try:
                validate_result(result, evidence)
                result["passed"] = True
            except AssertionError as error:
                result["passed"] = False
                result["failure"] = str(error)
            summary["cases"].append(result)
        summary["passed"] = all(case["passed"] for case in summary["cases"])
        if args.expect_negative_control:
            failures = {case["name"] for case in summary["cases"] if not case["passed"]}
            expected_failures = {"no-header-sampled", "no-header-unsampled", "spoofed-bridge", "boundary-sampled", "boundary-unsampled"}
            negative_passed = failures == expected_failures
            for case in summary["cases"]:
                if case["name"].startswith("no-header-"):
                    negative_passed &= case["response"]["status"] == 403 and not case["cf"] and not case["upstream"]
                elif case["kind"] == "boundary":
                    negative_passed &= case["response"]["status"] == 400 and not case["cf"] and not case["upstream"]
                elif case["name"] == "spoofed-bridge":
                    negative_passed &= len(case["audit"]) == len(case["cf"]) == len(case["upstream"]) == 1 and case["audit"][0].get("traceId") == SPOOF_TRACE and "split trace IDs" in case.get("failure", "")
            summary["negativeControlPassed"] = bool(negative_passed)
        save("summary.json", summary)
        print(json.dumps({"passed": summary["passed"], "negativeControlPassed": summary.get("negativeControlPassed"), "output": str(output), "cases": [
            {"name": c["name"], "passed": c["passed"], **({"failure": c["failure"]} if "failure" in c else {})} for c in summary["cases"]]}, indent=2))
        success = summary.get("negativeControlPassed", summary["passed"])
        if not success:
            raise SystemExit(1)
    except BaseException as error:
        summary.setdefault("error", repr(error))
        save("summary.json", summary)
        for container in containers:
            save(container + ".log", docker("logs", container, check=False))
        raise
    finally:
        for container in reversed(containers):
            docker("rm", "-f", container, check=False)
        if network:
            docker("network", "rm", prefix, check=False)


def validate_result(result, evidence):
    name = result["name"]
    assert result["response"]["status"] == result["expectedStatus"], (name, "HTTP status", result["response"])
    assert len(result["audit"]) == 1, (name, "expected exactly one exact-body audit record", result["audit"])
    audit = result["audit"][0]
    applied = result.get("filterApplied", [])
    assert len(applied) == 1, (name, "expected exactly one filter action", applied)
    assert applied[0].get("trace_id", "") == audit.get("traceId", "") and applied[0].get("span_id", "") == audit.get("spanId", ""), (name, "filter/audit reference mismatch", applied, audit)
    allowed = result["expectedStatus"] == 200
    assert len(result["upstream"]) == int(allowed), (name, "independent upstream call count", result["upstream"])
    assert len(result["cf"]) == int(allowed), (name, "CF call count", result["cf"])
    if not allowed:
        assert audit["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_NOT_CALLED", (name, audit)
        return
    received = result.get("filterHeaders", [])
    assert len(received) == 1, (name, "missing filter header observation", received)
    expected_bridge = not name.startswith("fixed-")
    assert received[0].get("active_span_bridge") == expected_bridge and not received[0].get("traceparent_generated"), (name, "carrier generation/bridge source", received)
    upstream = result["upstream"][0]
    assert upstream["body"] == result["request"]["body"], (name, "body changed")
    headers = {key.lower(): values for key, values in upstream["headers"].items()}
    assert "x-ioc-active-trace-id" not in headers and "x-ioc-active-span-id" not in headers, (name, "internal bridge leaked", headers)
    carrier = headers.get("traceparent", [""])
    assert len(carrier) == 1 and re.fullmatch(r"00-[a-f0-9]{32}-[a-f0-9]{16}-[a-f0-9]{2}", carrier[0]), (name, "invalid upstream carrier", carrier)
    _, trace_id, span_id, flags = carrier[0].split("-")
    result["upstreamTraceparent"] = carrier[0]
    payload = result["cf"][0]["payload"]
    assert trace_id == audit["traceId"] == payload["traceId"], (name, "split trace IDs", trace_id, audit, payload)
    assert flags == result["flags"], (name, "sampling changed", flags)
    assert audit["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_COMPLETED", (name, audit)
    assert payload["spanId"] == audit["spanId"], (name, "CF/audit span split")
    if name.startswith("fixed-"):
        assert trace_id == TRACE and payload["spanId"] == PARENT, (name, "original context replaced")
        assert headers.get("tracestate") == ["fixture=preserved"], (name, "original tracestate replaced", headers)
    elif result["kind"] == "external":
        assert payload["spanId"] == span_id, (name, "active span mismatch", payload, carrier)
    if name == "spoofed-bridge":
        assert trace_id != SPOOF_TRACE and span_id != SPOOF_SPAN, (name, "caller bridge spoof accepted")
    spans = [s for s in evidence["spans"] if s["traceId"] == trace_id]
    hcm = [s for s in spans if s["name"] != "ioc.http.proposed" and s["spanId"] == span_id]
    if flags == "01":
        assert len(hcm) == 1, (name, "sampled HCM span not exported", hcm)
        if name.startswith("fixed-"):
            assert hcm[0]["parentSpanId"] == PARENT, (name, "original parent link changed")
    else:
        assert not hcm, (name, "unsampled HCM unexpectedly exported", hcm)
    if result["kind"] == "boundary":
        proposed = [s for s in spans if s["name"] == "ioc.http.proposed" and s["spanId"] == audit["spanId"]]
        assert len(proposed) == 1 and proposed[0]["parentSpanId"] == span_id, (name, "boundary parent link", proposed)
        assert proposed[0]["flags"] & 1 == 1, (name, "boundary inherited transport sampling")
        assert proposed[0]["attributes"]["demo.activity.message"] == upstream["body"], (name, "boundary snapshot changed")
        assert audit["boundaryEvidence"].get("transport_traceparent", "") == "", (name, "invented boundary carrier")
        assert audit["spanId"] != span_id, (name, "boundary used transport span instead of activity")


def local_identity_main():
    """Native physical-origin and carrier checks with per-Pod approvals; fixture services only."""
    trace = sys.modules[__name__]
    p = argparse.ArgumentParser(description=local_identity_main.__doc__)
    p.add_argument('--plugin', type=Path, required=True)
    p.add_argument('--fixture-binary', type=Path, required=True)
    p.add_argument('--wasm', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    p.add_argument('--envoy-image', default=trace.PINNED_ISTIO)
    args = p.parse_args()
    out = args.output.resolve()
    out.mkdir(parents=True, exist_ok=False)
    (out/'pod').mkdir()
    name = 'ioc-local-identity-' + secrets.token_hex(6)
    created = []
    def docker(*cmd):
        return subprocess.check_output(['docker', *map(str, cmd)], text=True).strip()
    cluster = 'outbound|8080||peer.team.svc.cluster.local'
    identity = dict(namespace='team', service_account='agent', deployment_uid='deployment', mas_id='test-mas', source_agent_id='source')
    binding = dict(binding_uid='binding', configuration_hash='hash', identity=identity, pods={'pod-1':['10.0.0.2']})
    for key, value in dict(uid='pod-1', namespace='team', hash='hash').items():
        (out/'pod'/key).write_text(value)
    def approve(value):
        (out/'local-workload.json').write_text(json.dumps(value))
    approve(binding)
    config = trace.bootstrap()
    for c in config['static_resources']['clusters']:
        if c['name']=='fixture': c['name']=cluster
    for listener in config['static_resources']['listeners']:
        hcm = listener['filter_chains'][0]['filters'][0]['typed_config']
        hcm['route_config']['virtual_hosts'][0]['routes'][0]['route']['cluster']=cluster
        filters=hcm['http_filters']
        plugin=filters[-2]['typed_config']['plugin_config']
        plugin['value']=json.dumps(dict(spec_path='/config/profile.json', direction='outbound', active_span_bridge=True, local_workload_binding=True))
        filters.insert(-2, dict(name='ioc.local_origin', typed_config={'@type':'type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua','inline_code':'function envoy_on_request(h)\n h:streamInfo():dynamicMetadata():set("ioc.local_origin", "direct_remote", h:streamInfo():downstreamDirectRemoteAddress())\nend'}))
    profile=trace.profile()
    routes=[r for r in profile['mediation']['inbound']['routes'] if r['activity_profile']=='external']
    for route in routes:
        route.pop('allow_insecure_local')
        route.update(source_mode='istio_local_workload',local_workload=identity,upstream_cluster=cluster)
    profile['mediation']=dict(inbound=dict(routes=[]),outbound=dict(routes=routes))
    (out/'envoy.json').write_text(json.dumps(config))
    (out/'profile.json').write_text(json.dumps(profile))
    try:
        docker('network','create',name)
        fixture=name+'-fixture'; created.append(fixture)
        docker('run','-d','--name',fixture,'--network',name,'--network-alias','fixture','-v',str(args.fixture_binary.resolve())+':/fixture:ro','debian:bookworm-slim','/fixture')
        proxy=name+'-envoy';created.append(proxy)
        env=dict(MAX_MEDIATED_BODY_BYTES='65536',AUDIT_CAPTURE_MAX_BYTES='65536', CF_ENFORCEMENT_TIMEOUT='2s',CF_ENFORCEMENT_ADDRESS='fixture:50051', CF_ENFORCEMENT_ALLOW_PLAINTEXT='true',AUDIT_JOURNAL_ADDRESS='fixture:50051',AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL='true',BOUNDARY_ACTIVITY_ENABLED='false',ENFORCEMENT_FAILURE_POSTURE='fail_closed',AUDIT_REDACT_PATTERNS='[]')
        envargs=[x for k,v in env.items() for x in ('-e',k+'='+v)]
        wasm=args.wasm.resolve()
        docker('run','-d','--name',proxy,'--network',name,'--entrypoint','/usr/local/bin/envoy','-v',str(out)+':/config:ro','-v',str(out)+':/etc/sidecar/profile:ro','-v',str(out/'pod')+':/etc/sidecar/pod:ro','-v',str(args.plugin.resolve())+':/plugin.so:ro','-v',str(wasm)+':/wasm.wasm:ro',*envargs,args.envoy_image,'-c','/config/envoy.json','--concurrency','1','--log-level','warn')
        code='import http.client,json; c=http.client.HTTPConnection("127.0.0.1",18080,timeout=5);c.request("POST","/no-header-sampled",b"{}",{"content-type":"application/json"});r=c.getresponse();print(r.status);print(r.read().decode())'
        def local(): return docker('run','--rm','--network','container:'+proxy,'python:3.12-slim','python','-c',code)
        for attempt in range(40):
            try:
                result=local()
                if result.startswith('200'): break
            except subprocess.CalledProcessError: pass
            time.sleep(.25)
        else: raise AssertionError('local request failed: '+docker('logs',proxy))
        results=[dict(case='approved local plaintext, missing carrier',result=result)]
        # Remote callers cannot acquire the workload by forging forwarding headers.
        remote=code.replace('"127.0.0.1"',repr(proxy)).replace('{"content-type":"application/json"}','{"content-type":"application/json","x-forwarded-for":"127.0.0.1","x-forwarded-client-cert":"spiffe://team/agent"}')
        result=docker('run','--rm','--network',name,'python:3.12-slim','python','-c',remote)
        assert result.startswith('403'),result
        results.append(dict(case='remote and forged headers',result=result))
        (out/'pod'/'uid').write_text('replacement')
        result=local(); assert result.startswith('403'),result
        results.append(dict(case='replacement UID',result=result))
        (out/'pod'/'uid').write_text('pod-1')
        approve({})
        result=local(); assert result.startswith('403'),result
        results.append(dict(case='approval revoked',result=result))
        approve(binding)
        for case,sampling,kind,headers,status,flags in trace.CASES:
            if kind!='external' or case=='no-header-sampled': continue
            request_code='import http.client,json; c=http.client.HTTPConnection("127.0.0.1",'+str(18080 if sampling else 18081)+',timeout=5);c.putrequest("POST",'+repr('/'+case)+');c.putheader("content-type","application/json");c.putheader("content-length","2");'
            request_code+=''.join('c.putheader('+repr(k)+','+repr(v)+');' for k,v in headers)
            request_code+='c.endheaders(b"{}");r=c.getresponse();print(r.status);print(r.read().decode())'
            result=docker('run','--rm','--network','container:'+proxy,'python:3.12-slim','python','-c',request_code)
            assert result.startswith(str(status)),(case,result)
            if status==200:
                carrier=json.loads(result.split('\n',1)[1])['traceparent'].split('-')
                assert carrier[3]==flags,(case,carrier)
                if case.startswith('fixed'):
                    assert carrier[1]==trace.TRACE,(case,carrier)
                    assert json.loads(result.split('\n',1)[1])['tracestate']=='fixture=preserved'
                assert 'X-Ioc-Active-Trace-Id' not in json.loads(result.split('\n',1)[1])['headers']
            results.append(dict(case=case,result=result))
        evidence=json.loads(docker('run','--rm','--network',name,'python:3.12-slim','python','-c','import urllib.request;print(urllib.request.urlopen("http://fixture:8080/evidence").read().decode())'))
        assert len(evidence['cfRequests'])==5,evidence['cfRequests']
        assert len(evidence['upstream'])==5,evidence['upstream']
        carrier=evidence['upstream'][0]['headers']['Traceparent'][0].split('-')
        payload=evidence['cfRequests'][0]['payload']
        assert carrier[1]==payload['traceId'] and carrier[2]==payload['spanId'],(carrier,payload)
        assert 'X-Ioc-Active-Trace-Id' not in evidence['upstream'][0]['headers']
        assert evidence['cfRequests'][-1]['payload']['traceId']!=trace.SPOOF_TRACE
        assert len(evidence['records'])==11,evidence['records']
        (out/'evidence.json').write_text(json.dumps(evidence,indent=2))
        (out/'summary.json').write_text(json.dumps(dict(passed=True,scope=local_identity_main.__doc__,envoyImage=args.envoy_image,pluginSHA256=hashlib.sha256(args.plugin.read_bytes()).hexdigest(),wasmSHA256=hashlib.sha256(args.wasm.read_bytes()).hexdigest(),cases=results),indent=2))
        print(json.dumps(results,indent=2))
    finally:
        for c in reversed(created):
            subprocess.run(['docker','rm','-f',c],stdout=subprocess.DEVNULL,check=False)
        subprocess.run(['docker','network','rm',name],stdout=subprocess.DEVNULL,check=False)


if __name__ == "__main__":
    if "--local-workload" in sys.argv:
        sys.argv.remove("--local-workload")
        local_identity_main()
    else:
        main()
