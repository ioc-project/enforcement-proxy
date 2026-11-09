#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Provision an isolated real Envoy/Go/Wasm/journal/Postgres adapter contract run.

Requires Docker and (unless --skip-build) GITHUB_TOKEN for the pinned private CF
Go module. The CF contract fixture is NOT a production CF/CE deployment.
"""
import argparse
from contextlib import ExitStack
import importlib.util
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
_activation_spec = importlib.util.spec_from_file_location('integration_activation', ROOT / 'scripts/integration/activation.py')
_activation = importlib.util.module_from_spec(_activation_spec)
_activation_spec.loader.exec_module(_activation)
ActivationLease = _activation.ActivationLease


def render_config(directory, lease):
    config = (ROOT / 'scripts/integration/config/composed-envoy.yaml').read_text()
    config = config.replace('/etc/sidecar/wasm/ioc_traceparent.wasm', '/test/traceparent.wasm')
    config = config.replace('/etc/sidecar/plugins/ioc_sidecar_core.so', '/test/plugin.so')
    for direction in ('inbound', 'outbound'):
        old = json.dumps({'spec_path': '/etc/sidecar/sidecar-spec.yaml', 'direction': direction}, separators=(',', ':'))
        reference = dict(lease.reference('/test/spec.json'), direction=direction)
        config = config.replace(old, json.dumps(reference, separators=(',', ':')))
    config = config.replace('address: upstream,', 'address: fixture,')
    return config.replace('route: { cluster: upstream }', 'route: { cluster: upstream, timeout: 0.5s }')


def command(*args, capture=True, check=True):
    result = subprocess.run(args, check=check, text=True, stdout=subprocess.PIPE if capture else None,
                            stderr=subprocess.PIPE if capture else None, timeout=900)
    return result.stdout.strip() if capture else ""


def docker(*args, **kwargs):
    return command("docker", *args, **kwargs)


def wait_until(check, label, seconds=60):
    deadline = time.monotonic() + seconds
    error = None
    while time.monotonic() < deadline:
        try:
            if check():
                return
        except (OSError, urllib.error.URLError, subprocess.CalledProcessError) as exc:
            error = exc
        time.sleep(0.2)
    raise RuntimeError(f"timed out waiting for {label}: {error}")


def http_ready(url):
    with urllib.request.urlopen(url, timeout=2) as response:
        return response.status == 200


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--skip-build", action="store_true", help="use explicitly prebuilt image tags (caller owns source freshness)")
    parser.add_argument("--output", type=Path, default=ROOT / "integration-results" / "composed")
    args = parser.parse_args()
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    # A failed rerun must not leave a prior success report looking current.
    for name in ("evidence.json", "records.json", "envoy-stats.json"):
        (output / name).unlink(missing_ok=True)
    images = {
        "mediation-core": os.environ.get("COMPOSED_MEDIATION_CORE_IMAGE", "ioc-scaling-enforcement-mediation:integration"),
        "sidecar": os.environ.get("COMPOSED_SIDECAR_IMAGE", "ioc-composed-sidecar:integration"),
        "wasm": os.environ.get("COMPOSED_WASM_IMAGE", "ioc-composed-wasm:integration"),
        "fixture": os.environ.get("COMPOSED_FIXTURE_IMAGE", "ioc-composed-fixture:integration"),
        "envoy": "envoyproxy/envoy:contrib-v1.38.0", "postgres": "postgres:17-alpine",
    }
    if not args.skip_build:
        if not os.environ.get("GITHUB_TOKEN"):
            raise RuntimeError("GITHUB_TOKEN is required to build the pinned private CF dependency")
        dockerfiles = {
            "mediation-core": "deployments/docker/Dockerfile.ioc-mediation-core",
            "sidecar": "deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar",
            "wasm": "deployments/docker/Dockerfile.traceparent-wasm",
            "fixture": "scripts/integration/Dockerfile.fixture",
        }
        for component, dockerfile in dockerfiles.items():
            print(f"Building {component} from current source", flush=True)
            docker("build", "--secret", "id=github_token,env=GITHUB_TOKEN", "-f", str(ROOT / dockerfile),
                   "-t", images[component], str(ROOT), capture=False)
    prefix = "ioc-composed-" + secrets.token_hex(6)
    containers = []
    network_created = False
    try:
        docker("network", "create", prefix)
        network_created = True
        with tempfile.TemporaryDirectory(prefix=prefix) as temp, ExitStack() as controls:
            directory = Path(temp)
            # Envoy's image runs nonroot on some platforms; mount inputs must be traversable.
            directory.chmod(0o755)
            def run(name, image, *extra):
                container = prefix + "-" + name
                containers.append(container)
                docker("run", "-d", "--name", container, "--network", prefix, "--network-alias", name, *extra, image)
                return container

            def endpoint(container, port):
                return "http://" + docker("port", container, str(port) + "/tcp")

            for component, source, target in (("sidecar", "/ioc_sidecar_core.so", "plugin.so"),
                                                ("wasm", "/ioc_traceparent.wasm", "traceparent.wasm")):
                container = prefix + "-" + component
                containers.append(container)
                docker("create", "--name", container, images[component])
                docker("cp", container + ":" + source, str(directory / target))
            def route(destination):
                return {"path": "/" + destination, "mas_id": "fixture-mas", "source_agent_id": "fixture-source",
                        "destination_agent_id": destination, "protocol": "http", "item_kind": "tool_call",
                        "operating_model": "black-box", "upstream_cluster": "upstream", "allow_insecure_local": True}
            spec = {"mediation": {"inbound": {"routes": [route(x) for x in ("inbound-allow", "block", "outage", "upstream-reset", "upstream-timeout", "upstream-503")]},
                                  "outbound": {"routes": [route("outbound-allow")]}}}
            (directory / "spec.json").write_text(json.dumps(spec))
            lease = controls.enter_context(ActivationLease(directory))
            (directory / 'envoy.yaml').write_text(render_config(directory, lease))
            # Disposable credentials are unique to this run and never committed.
            postgres_password = secrets.token_hex(32)
            postgres = run("postgres", images["postgres"], "-e", f"POSTGRES_PASSWORD={postgres_password}",
                           "-e", "POSTGRES_DB=ioc_enforcement_proxy", "--tmpfs", "/var/lib/postgresql/data")
            wait_until(lambda: docker("exec", postgres, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "ioc_enforcement_proxy"), "Postgres")
            controller = run("mediation-core", images["mediation-core"], "-e", "DB_HOST=postgres", "-e", "DB_PORT=5432",
                             "-e", "DB_USERNAME=postgres", "-e", f"DB_PASSWORD={postgres_password}",
                             "-e", "DB_NAME=ioc_enforcement_proxy", "-e", "AUDIT_PERSISTENCE_MODE=AUDIT_PERSISTENCE_MODE_INTERNAL", "-e", "BFF_GRPC_ALLOW_INSECURE_LOCAL=true",
                             "-p", "127.0.0.1::8082")
            journal_url = endpoint(controller, 8082) + "/v1/audit-records"
            wait_until(lambda: http_ready(journal_url), "controller journal gateway")
            fixture = run("fixture", images["fixture"], "-p", "127.0.0.1::8080")
            counts_url = endpoint(fixture, 8080) + "/counts"
            wait_until(lambda: http_ready(counts_url), "CF contract and independent upstream fixture")
            env = {
                "CF_ENFORCEMENT_ADDRESS": "fixture:50051", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true",
                "CF_ENFORCEMENT_TIMEOUT": "2s", "ENFORCEMENT_FAILURE_POSTURE": "fail_closed",
                "AUDIT_JOURNAL_ADDRESS": "mediation-core:8081", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true",
                "AUDIT_JOURNAL_QUEUE_CAPACITY": "256", "AUDIT_JOURNAL_RPC_TIMEOUT": "2s",
                "MAX_MEDIATED_BODY_BYTES": "1024", "AUDIT_CAPTURE_MAX_BYTES": "1024", "AUDIT_REDACT_PATTERNS": "[]",
            }
            envoy = prefix + "-envoy"
            containers.append(envoy)
            docker("run", "-d", "--name", envoy, "--network", prefix,
                   "-v", str(directory) + ":/test:ro", "-p", "127.0.0.1::18080", "-p", "127.0.0.1::18081",
                   "-p", "127.0.0.1::19000", *[arg for pair in env.items() for arg in ("-e", "=".join(pair))],
                   images["envoy"], "-c", "/test/envoy.yaml", "--concurrency", "1", "--log-level", "info")
            admin_url = endpoint(envoy, 19000)
            wait_until(lambda: http_ready(admin_url + "/ready"), "Envoy Go+Wasm readiness")
            inbound, outbound = endpoint(envoy, 18080), endpoint(envoy, 18081)
            os.environ.update({"ENVOY_COMPOSITION_E2E": "1", "ENVOY_E2E_JOURNAL_URL": journal_url,
                               "ENVOY_E2E_ADMIN_URL": admin_url, "ENVOY_E2E_COUNTS_URL": counts_url,
                               "ENVOY_E2E_INBOUND_ALLOW_URL": inbound + "/inbound-allow",
                               "ENVOY_E2E_OUTBOUND_ALLOW_URL": outbound + "/outbound-allow",
                               "ENVOY_E2E_UPSTREAM_RESET_URL": inbound + "/upstream-reset",
                               "ENVOY_E2E_UPSTREAM_TIMEOUT_URL": inbound + "/upstream-timeout",
                               "ENVOY_E2E_UPSTREAM_503_URL": inbound + "/upstream-503",
                               "ENVOY_E2E_BLOCK_URL": inbound + "/block", "ENVOY_E2E_CF_FAILURE_URL": inbound + "/outage"})
            module_spec = importlib.util.spec_from_file_location("composition_driver", ROOT / "scripts/integration/envoy_composition_e2e.py")
            driver = importlib.util.module_from_spec(module_spec)
            module_spec.loader.exec_module(driver)
            report = driver.main()
            report["images"] = {component: {"tag": tag, "id": docker("image", "inspect", "--format", "{{.Id}}", tag)}
                                for component, tag in images.items()}
            report["source_build"] = not args.skip_build
            (output / "evidence.json").write_text(json.dumps(report, indent=2) + "\n")
            (output / "records.json").write_text(json.dumps(driver.records(journal_url), indent=2) + "\n")
            (output / "envoy-stats.json").write_text(json.dumps(driver.stats(admin_url), indent=2) + "\n")
    finally:
        # Cleanup only names generated by this invocation, including partial starts.
        for container in reversed(containers):
            result = subprocess.run(["docker", "logs", container], text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=30)
            (output / (container.removeprefix(prefix + "-") + ".log")).write_text(result.stdout)
            docker("rm", "-f", container, check=False)
        if network_created:
            docker("network", "rm", prefix, check=False)
    print(f"Composed acceptance passed; evidence: {output / 'evidence.json'}", flush=True)


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as exc:
        print(exc.stderr or str(exc), file=sys.stderr)
        raise
