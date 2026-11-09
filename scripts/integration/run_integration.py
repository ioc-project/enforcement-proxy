#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Provision disposable integration dependencies; required tests may never skip.

No production CF is emulated by this runner. live-cf requires a configured service.
"""
import argparse
import json
import os
import secrets
from pathlib import Path
import subprocess
import time
import uuid

ROOT = Path(__file__).resolve().parents[2]


def require_pass(events, test):
    actions = [event.get("Action") for event in events if event.get("Test") == test]
    rejected = [(event.get("Test"), event.get("Action")) for event in events
                if (event.get("Test") == test or event.get("Test", "").startswith(test + "/"))
                and event.get("Action") in ("skip", "fail")]
    if "pass" not in actions or rejected:
        raise RuntimeError(f"required integration test {test} did not pass: {actions}; rejected: {rejected}")


class Runner:
    def __init__(self, output):
        self.output = output.resolve()
        self.output.mkdir(parents=True, exist_ok=True)
        self.prefix = "ioc-integration-" + uuid.uuid4().hex[:10]
        self.containers = []
        self.networks = []

    def command(self, args, **kwargs):
        return subprocess.run(args, cwd=ROOT, check=True, text=True, **kwargs)

    def docker(self, *args):
        return self.command(["docker", *args], capture_output=True).stdout.strip()

    def container(self, suffix, *args):
        name = self.prefix + "-" + suffix
        # Docker may create the container before reporting a startup failure.
        self.containers.append(name)
        self.docker("run", "-d", "--name", name, *args)
        return name

    def _run_test(self, label, name, args, env=None):
        events = []
        with (self.output / (label + ".jsonl")).open("w") as log:
            result = subprocess.Popen(args, cwd=ROOT / "backend", env={**os.environ, **(env or {})},
                                      stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            for line in result.stdout:
                print(line, end="", flush=True)
                log.write(line)
                try:
                    events.append(json.loads(line))
                except json.JSONDecodeError:
                    pass
            code = result.wait()
        if code:
            raise RuntimeError(f"{label} exited {code}; see {self.output}")
        require_pass(events, name)

    def test(self, label, package, name, env=None, prefix=None):
        args = (prefix or []) + ["go", "test", "-json", "-count=1", "-timeout=120s"]
        args += [package, "-run", "^" + name + "$"]
        self._run_test(label, name, args, env)

    def postgres(self):
        password = secrets.token_hex(32)
        name = self.container("postgres", "-p", "127.0.0.1::5432", "-e", f"POSTGRES_PASSWORD={password}",
                              "-e", "POSTGRES_DB=integration", "postgres:17.6-alpine")
        for _ in range(60):
            ready = subprocess.run(["docker", "exec", name, "pg_isready", "-U", "postgres"],
                                   capture_output=True)
            if ready.returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError("PostgreSQL readiness timed out")
        port = self.docker("port", name, "5432/tcp").rsplit(":", 1)[1]
        postgres_env = {"TEST_POSTGRES_DSN": f"host=127.0.0.1 port={port} user=postgres password={password} dbname=integration sslmode=disable"}
        self.test("postgres", "./internal/core/request/postgres", "TestRepositoryPostgreSQLIntegration", postgres_env)
        self.test("audit-flows-postgres", "./internal/core/request/postgres", "TestAuditFlowsPostgreSQLIntegration", postgres_env)

    def envoy(self):
        image = os.environ.get("ENVOY_PEER_BINDING_IMAGE", "ioc-integration-sidecar:dev")
        self.test("envoy", "./cmd/ioc-sidecar-core", "TestEnvoyPeerBindingIntegration",
                  {"ENVOY_PEER_BINDING_IMAGE": image})

    def live_cf(self):
        keys = ["ADDRESS", "MAS_ID", "SOURCE_AGENT_ID", "DESTINATION_AGENT_ID", "TRACE_ID"]
        missing = ["TEST_CF_ENFORCEMENT_" + key for key in keys if not os.environ.get("TEST_CF_ENFORCEMENT_" + key)]
        if missing:
            raise RuntimeError("live CF requires: " + ", ".join(missing))
        self.test("live-cf", "./pkg/cfenforcement", "TestGetDispositionAgainstConfiguredCF")

    def close(self):
        for name in reversed(self.containers):
            logs = subprocess.run(["docker", "logs", name], text=True, capture_output=True)
            (self.output / (name + ".log")).write_text(logs.stdout + logs.stderr)
            subprocess.run(["docker", "rm", "-f", "-v", name], capture_output=True)
        for network in reversed(self.networks):
            subprocess.run(["docker", "network", "rm", network], capture_output=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=["all", "postgres", "envoy", "live-cf"])
    parser.add_argument("--output", type=Path, default=ROOT / "integration-results")
    args = parser.parse_args()
    runner = Runner(args.output)
    try:
        for suite in (["postgres", "envoy"] if args.suite == "all" else [args.suite]):
            getattr(runner, suite.replace("-", "_"))()
    finally:
        runner.close()


if __name__ == "__main__":
    main()
