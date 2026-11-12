# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Native Docker enforcement smoke; CF RPC logs never substitute for persisted audit."""
from datetime import datetime, timezone
import json
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen
import uuid

ROOT = Path(__file__).resolve().parents[4]
PROJECT = "ioc-scale-demo-example-mas"
ROLES = ("coordinator", "worker", "mcp")
CONFIG = "/run/openshell/config.json"
PHYSICAL = (
    '{"id":{{json .Id}},"image":{{json .Image}},"running":{{json .State.Running}},'
    '"user":{{json .Config.User}},"network_mode":{{json .HostConfig.NetworkMode}},'
    '"privileged":{{json .HostConfig.Privileged}},"cap_add":{{json .HostConfig.CapAdd}},'
    '"mounts":{{json .Mounts}}}'
)


def members(ids):
    result = {}
    for member in ids["workloads"]:
        for role in ROLES:
            if member["workload_ref"] == "compose:" + PROJECT + "/service:" + role:
                assert role not in result, "Duplicate canonical role"
                key = "mcp_server_id" if role == "mcp" else "agent_id"
                result[role] = {
                    "workload_ref": member["workload_ref"],
                    "id": member[key],
                }
    assert (
        set(result) == set(ROLES) and len(ids["workloads"]) == 3
    ), "Expected exact owned canonical roles"
    return result


def service(name, env, command):
    matches = command(
        "docker",
        "ps",
        "--filter",
        "label=com.docker.compose.project=" + PROJECT,
        "--filter",
        "label=com.docker.compose.service=" + name,
        "--filter",
        "label=com.docker.compose.oneoff=False",
        "--format",
        "{{.ID}}",
        env=env,
    ).splitlines()
    assert len(matches) == 1, "Expected one running owned " + name
    return matches[0]


def cli(client, values, env, command, *args):
    return command(
        "docker",
        "exec",
        client,
        "openshell",
        "--gateway",
        values.get("OPENSHELL_GATEWAY", "example-mas"),
        "--workspace",
        "default",
        "--color",
        "never",
        *args,
        env=env
    )


def inventory(values, ids, env, command):
    expected = members(ids)
    middleware = service("openshell-middleware", env, command)
    client = service("openshell-client", env, command)
    config = json.loads(command("docker", "exec", middleware, "cat", CONFIG, env=env))
    assert config["gateway_id"] == values.get(
        "OPENSHELL_GATEWAY_ID", "ioc-example-mas-openshell"
    ), "Foreign gateway"
    activation = config["activation"]
    assert activation["path"].startswith(
        "/etc/ioc/control/"
    ), "Unexpected activation path"
    lease = json.loads(
        command("docker", "exec", middleware, "cat", activation["path"], env=env)
    )
    assert lease["revoked"] is False and all(
        lease[k] == activation[k] for k in ("epoch", "generation")
    ), "Inactive native lease"
    assert datetime.fromisoformat(
        lease["expires_at"].replace("Z", "+00:00")
    ) > datetime.now(timezone.utc), "Expired native lease"
    listed = json.loads(
        cli(
            client,
            values,
            env,
            command,
            "sandbox",
            "list",
            "--output",
            "json",
            "--page-size",
            "1000",
        )
    )
    assert not listed.get("next_page_token"), "Incomplete native inventory"
    actual = {}
    for sandbox in listed["sandboxes"]:
        assert sandbox["id"] not in actual, "Duplicate native sandbox UUID"
        actual[sandbox["id"]] = sandbox
    bound = {}
    native_ids = set()
    for sandbox in config["sandboxes"]:
        matches = [
            role
            for role, member in expected.items()
            if sandbox["workload_ref"] == member["workload_ref"]
        ]
        assert len(matches) == 1, "Foreign native workload reference"
        role = matches[0]
        assert (
            role not in bound and sandbox["sandbox_id"] not in native_ids
        ), "Duplicate native binding"
        assert (
            sandbox["mas_id"] == ids["mas_id"]
            and sandbox["agent_id"] == expected[role]["id"]
        ), "Foreign canonical identity"
        observed = actual.get(sandbox["sandbox_id"])
        assert (
            observed
            and observed["phase"].lower() == "ready"
            and observed["workspace"] == "default"
        ), "Native sandbox not Ready"
        physical = command(
            "docker",
            "ps",
            "--filter",
            "label=openshell.ai/managed-by=openshell",
            "--filter",
            "label=openshell.ai/isolation-role=sandbox",
            "--filter",
            "label=openshell.ai/sandbox-id=" + sandbox["sandbox_id"],
            "--format",
            "{{.ID}}",
            env=env,
        ).splitlines()
        assert len(physical) == 1, "Missing unique native workload container"
        inspected = json.loads(
            command("docker", "inspect", "--format", PHYSICAL, physical[0], env=env)
        )
        user = inspected["user"].split(":", 1)[0]
        assert user and user not in (
            "root",
            "0",
        ), "Native workload is not explicitly nonroot"
        assert (
            inspected["running"] and inspected["network_mode"] == "none"
        ), "Unsafe native network isolation"
        assert (
            inspected["privileged"] is False and not inspected["cap_add"]
        ), "Unsafe native privileges"
        assert not any(
            m.get("Destination", "").endswith("docker.sock")
            for m in inspected["mounts"]
        ), "Docker socket reached workload"
        bound[role] = {
            "name": observed["name"],
            "id": sandbox["sandbox_id"],
            "workload_ref": sandbox["workload_ref"],
            "canonical_id": sandbox["agent_id"],
            "container_id": inspected["id"],
            "image_id": inspected["image"],
        }
        native_ids.add(sandbox["sandbox_id"])
    assert set(bound) == set(ROLES), "Missing native roles"
    return {
        "client": client,
        "middleware": middleware,
        "epoch": activation["epoch"],
        "generation": activation["generation"],
        "sandboxes": bound,
    }


def counters(bound, values, env, command):
    code = "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count',timeout=5))))"
    result = {}
    for role in ("worker", "mcp"):
        raw = cli(
            bound["client"],
            values,
            env,
            command,
            "sandbox",
            "exec",
            "--name",
            bound["sandboxes"][role]["name"],
            "--no-tty",
            "--no-login-shell",
            "--",
            "/usr/local/bin/python",
            "-c",
            code,
        )
        result[role] = json.loads(raw.strip().splitlines()[-1])
        assert (
            result[role]["instance_id"]
            and type(result[role]["count"]) is int
            and result[role]["count"] >= 0
        ), "Invalid native counter"
    return result


def request(url, body, headers):
    try:
        with urlopen(Request(url, data=body, headers=headers), timeout=180) as response:
            return response.status, json.load(response)
    except HTTPError as error:
        return error.code, json.load(error)


def decision_logs(bound, since, trace, env, command):
    # Docker logs sends application stderr to its own stderr. The shell program
    # is constant; container ID and timestamp are quoted positional arguments.
    output = command(
        "sh",
        "-c",
        'docker logs --since "$2" "$1" 2>&1',
        "example-openshell-smoke",
        bound["middleware"],
        since,
        env=env,
    )
    rows = []
    fields = (
        "stage",
        "trace_id",
        "span_id",
        "mas_id",
        "source_agent_id",
        "destination_agent_id",
        "protocol",
        "permitted",
        "returned_disposition",
        "degradation_reason",
        "error_code",
    )
    for line in output.splitlines():
        try:
            row = json.loads(line)
        except ValueError:
            continue
        if not isinstance(row, dict) or row.get("trace_id") != trace:
            continue
        if row.get("stage") not in (
            "cfn.response",
            "cfn.failed",
            "enforcement.authorized",
        ):
            continue
        selected = {key: row[key] for key in fields if key in row}
        if row.get("stage") == "cfn.response":
            selected["response"] = {"action": row.get("response", {}).get("action")}
        rows.append(selected)
    return rows


def assert_case(action, status, records, before, after, ids, trace):
    expected = members(ids)
    assert action in ("allow", "block") and status == (
        200 if action == "allow" else 403
    ), "Workflow status differs from policy case"
    for role in ("worker", "mcp"):
        assert (
            before[role]["instance_id"] == after[role]["instance_id"]
        ), "Application restarted during check"
        assert after[role]["count"] - before[role]["count"] == (
            1 if action == "allow" else 0
        ), "Destination execution differs from decision"
    rows = [r for r in records if r.get("trace_id") == trace]
    assert not any(
        r.get("stage") == "cfn.failed" for r in rows
    ), "CF RPC failed during check"
    assert not any(
        r.get("degradation_reason") or r.get("error_code") != "OK"
        for r in rows
        if r.get("stage") == "enforcement.authorized"
    ), "Degraded authorization during check"
    responses = [r for r in rows if r.get("stage") == "cfn.response"]
    routes = [("coordinator", "worker", "a2a"), ("worker", "mcp", "mcp")][
        : 2 if action == "allow" else 1
    ]
    assert len(responses) == len(routes), "Missing or duplicate actual CF decisions"
    for source, destination, protocol in routes:

        def matches(row):
            return (
                row.get("mas_id"),
                row.get("source_agent_id"),
                row.get("destination_agent_id"),
            ) == (ids["mas_id"], expected[source]["id"], expected[destination]["id"])

        edge = [r for r in responses if matches(r)]
        assert (
            len(edge) == 1
            and edge[0].get("response", {}).get("action") == "ACTION_" + action.upper()
        ), "Missing exact canonical CF disposition"
        authorization = [
            r
            for r in rows
            if r.get("stage") == "enforcement.authorized"
            and matches(r)
            and r.get("span_id") == edge[0].get("span_id")
        ]
        assert len(authorization) == 1, "Missing exact authorization completion"
        record = authorization[0]
        assert (
            record.get("protocol") == protocol
            and record.get("permitted") is (action == "allow")
            and record.get("returned_disposition") == action
            and record.get("degradation_reason") == ""
            and record.get("error_code") == "OK"
        ), "Authorization degraded or disagrees with CF"


def smoke(values, ids, env, command):
    if values.get("RUNTIME_ADAPTER") != "openshell":
        raise ValueError("Native OpenShell smoke requires the openshell adapter")
    if values.get("LOG_FORMAT") != "json":
        raise ValueError(
            "Native OpenShell smoke requires LOG_FORMAT=json for exact CF RPC evidence"
        )
    blocked = values.get("EXAMPLE_BLOCKED_TEXT")
    if not blocked:
        raise ValueError(
            "Configure EXAMPLE_BLOCKED_TEXT for the real coordinator -> worker CF rule"
        )
    port = int(values["EXAMPLE_HTTP_PORT"])
    if not 1 <= port <= 65535:
        raise ValueError("Invalid example HTTP port")
    out = (
        ROOT
        / "integration-results"
        / ("example-mas-openshell-smoke-" + uuid.uuid4().hex)
    )
    out.mkdir(parents=True, mode=0o700)
    evidence = {
        "passed": False,
        "adapter": "openshell",
        "qualification": "native_enforcement_smoke",
        "audit_qualified": False,
        "audit_limitation": "Native smoke does not verify committed CFN middleware audit readback",
        "mas_id": ids["mas_id"],
        "cases": [],
    }
    try:
        bound = inventory(values, ids, env, command)
        evidence["binding"] = bound
        for action, text in [
            (
                "allow",
                values.get("EXAMPLE_ALLOWED_TEXT")
                or "Please normalize this demonstration text.",
            ),
            ("block", blocked),
        ]:
            assert (
                inventory(values, ids, env, command) == bound
            ), "Native binding changed before request"
            before = counters(bound, values, env, command)
            trace = uuid.uuid4().hex
            since = datetime.now(timezone.utc).isoformat()
            status, result = request(
                "http://127.0.0.1:" + str(port) + "/ask",
                json.dumps({"question": text}).encode(),
                {
                    "Content-Type": "application/json",
                    "traceparent": "00-" + trace + "-" + uuid.uuid4().hex[:16] + "-01",
                },
            )
            after = counters(bound, values, env, command)
            entry = {
                "action": action,
                "trace_id": trace,
                "status": status,
                "result": result,
                "before": before,
                "after": after,
            }
            evidence["cases"].append(entry)
            assert (
                inventory(values, ids, env, command) == bound
            ), "Native binding changed during request"
            rows = decision_logs(bound, since, trace, env, command)
            entry["cf_rpc_logs"] = rows
            assert_case(action, status, rows, before, after, ids, trace)
            if action == "allow":
                assert (
                    isinstance(result.get("session_id"), str) and result["session_id"]
                ), "Missing genuine Observe session"
            entry["passed"] = True
        evidence["passed"] = True
        print(
            "PASS: native OpenShell ALLOW/BLOCK, exact CF RPC identities and destination effects; committed CFN audit readback is not qualified by this smoke"
        )
    finally:
        path = out / "evidence.json"
        path.write_text(json.dumps(evidence, indent=2) + "\n")
        path.chmod(0o600)
        print("Native smoke evidence:", path)
    return evidence
