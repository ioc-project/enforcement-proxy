#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real Envoy + current Linux plugin; isolated protocol fixtures, no cluster.

Requires --plugin and --fixture-binary built from this checkout for Linux.
Does not assert Istio injection, Wasm loading, or production CF/CE/OXP behavior.
"""
import argparse
import json
import secrets
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path


def docker(*args, check=True):
    result = subprocess.run(["docker", *args], check=check, text=True, capture_output=True)
    return result.stdout.strip()


def get(url):
    with urllib.request.urlopen(url, timeout=2) as response:
        return json.load(response)


def main():
    from activation import ActivationLease
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--plugin", type=Path, required=True)
    parser.add_argument("--fixture-binary", type=Path, required=True)
    parser.add_argument("--envoy-image", default="envoyproxy/envoy:contrib-v1.38.0")
    parser.add_argument("--envoy-platform")
    parser.add_argument("--envoy-entrypoint", default="/usr/local/bin/envoy")
    args = parser.parse_args()
    prefix = "ioc-boundary-test-" + secrets.token_hex(6)
    network = False
    containers = []
    try:
        docker("network", "create", prefix)
        network = True
        with tempfile.TemporaryDirectory(prefix=prefix) as temporary, ActivationLease(Path(temporary)) as lease:
            directory = Path(temporary)
            directory.chmod(0o755)
            routes = []
            for action in ("allow", "block"):
                routes.append({"path": "/" + action, "mas_id": "test-mas", "source_agent_id": "source",
                               "destination_agent_id": action, "protocol": "http", "item_kind": "tool_call",
                               "operating_model": "blackbox", "activity_profile": "boundary",
                               "allow_insecure_local": True, "upstream_cluster": "fixture"})
            (directory / "profile.json").write_text(json.dumps({"mediation": {"inbound": {"routes": routes}, "outbound": {"routes": []}}}))
            plugin = {"name": "envoy.filters.http.golang", "typed_config": {
                "@type": "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config",
                "library_id": "ioc-sidecar-core", "library_path": "/plugin.so", "plugin_name": "ioc_sidecar_core",
                "plugin_config": {"@type": "type.googleapis.com/google.protobuf.StringValue",
                                  "value": json.dumps(lease.reference('/config/profile.json') | {"direction": "inbound"})}}}
            config = {"admin": {"address": {"socket_address": {"address": "0.0.0.0", "port_value": 9901}}},
                      "static_resources": {"listeners": [{"name": "boundary", "address": {"socket_address": {"address": "0.0.0.0", "port_value": 18080}},
                          "filter_chains": [{"filters": [{"name": "envoy.filters.network.http_connection_manager", "typed_config": {
                              "@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager",
                              "stat_prefix": "boundary", "route_config": {"name": "local", "virtual_hosts": [{"name": "fixture", "domains": ["*"], "routes": [{"match": {"prefix": "/"}, "route": {"cluster": "fixture"}}]}]},
                              "http_filters": [plugin, {"name": "envoy.filters.http.router", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}}]}}]}]}],
                          "clusters": [{"name": "fixture", "type": "STRICT_DNS", "connect_timeout": "1s", "load_assignment": {"cluster_name": "fixture", "endpoints": [{"lb_endpoints": [{"endpoint": {"address": {"socket_address": {"address": "fixture", "port_value": 8080}}}}]}]}}]}}
            (directory / "envoy.json").write_text(json.dumps(config))
            fixture = prefix + "-fixture"
            containers.append(fixture)
            docker("run", "-d", "--name", fixture, "--network", prefix, "--network-alias", "fixture", "-p", "127.0.0.1::8080",
                   "-v", str(args.fixture_binary.resolve()) + ":/fixture:ro", "debian:bookworm-slim", "/fixture")
            evidence_url = "http://" + docker("port", fixture, "8080/tcp") + "/evidence"
            envoy = prefix + "-envoy"
            containers.append(envoy)
            environment = {"CF_ENFORCEMENT_ADDRESS": "fixture:50051", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true",
                           "AUDIT_QUEUE_CAPACITY": "256", "AUDIT_RPC_TIMEOUT": "2s",
                           "AUDIT_CAPTURE_MAX_BYTES": "1024", "AUDIT_REDACT_PATTERNS": "[]", "MAX_MEDIATED_BODY_BYTES": "65536",
                           "BOUNDARY_ACTIVITY_ENABLED": "true", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL": "true",
                           "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://fixture:8080/v1/traces", "BOUNDARY_HOLD_TIMEOUT": "5s",
                           "OTEL_SERVICE_NAME": "ioc-boundary-test", "ENFORCEMENT_FAILURE_POSTURE": "fail_closed"}
            env_args = [item for key, value in environment.items() for item in ("-e", key + "=" + value)]
            platform_args = ["--platform", args.envoy_platform] if args.envoy_platform else []
            docker("run", "-d", "--name", envoy, "--network", prefix, "-p", "127.0.0.1::18080", *platform_args,
                   "--entrypoint", args.envoy_entrypoint,
                   "-v", str(directory) + ":/config:ro", "-v", str(args.plugin.resolve()) + ":/plugin.so:ro",
                   *env_args, args.envoy_image, "-c", "/config/envoy.json", "--concurrency", "1", "--log-level", "warn")
            base_url = "http://" + docker("port", envoy, "18080/tcp")
            for _ in range(100):
                try:
                    get(evidence_url)
                    with urllib.request.urlopen(base_url + "/unconfigured", timeout=1):
                        break
                except (OSError, urllib.error.URLError):
                    time.sleep(0.1)
            body = b'{"message":"complete proposed activity"}'
            for action, expected in (("allow", 200), ("block", 403)):
                request = urllib.request.Request(base_url + "/" + action, body, {"Content-Type": "application/json",
                    "traceparent": "00-" + secrets.token_hex(16) + "-2222222222222222-01"})
                try:
                    with urllib.request.urlopen(request, timeout=10) as response:
                        code = response.status
                except urllib.error.HTTPError as response:
                    code = response.code
                assert code == expected, (action, code)
            for _ in range(100):
                evidence = get(evidence_url)
                if len(evidence["records"]) == 2:
                    break
                time.sleep(0.05)
            assert evidence["cf"] == {"allow": 1, "block": 1}, evidence
            assert evidence["upstream"].get("/allow") == body.decode() and "/block" not in evidence["upstream"], evidence
            assert len(evidence["activities"]) == len(evidence["records"]) == 2, evidence
            for record in evidence["records"]:
                key = record["traceId"] + "/" + record["spanId"]
                assert record["spanId"] != "2222222222222222" and evidence["activities"][key] == body.decode(), evidence
                assert record["boundaryEvidence"]["export_outcome"] == "accepted", record
            print("PASS: real Envoy completed OTLP publication before reference-only CF; ALLOW forwarded exact body, BLOCK made no upstream call; final CFN audit evidence retained activity references.")
    except Exception:
        for container in containers:
            print(docker("logs", container, check=False))
        raise
    finally:
        for container in containers:
            docker("rm", "-f", container, check=False)
        if network:
            docker("network", "rm", prefix, check=False)


if __name__ == "__main__":
    main()
