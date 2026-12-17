# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Current native Pod receipts and committed CFN middleware evidence."""

import json
import activation
import adapter_transition
import identity
import names
import openshell_runtime

NAMESPACE = identity.NAMESPACE


def cli(cluster, binding, *args):
    return cluster.kubectl(
        "-n",
        NAMESPACE,
        "exec",
        "deployment/" + binding + "-client",
        "-c",
        "ioc-openshell-client",
        "--",
        "openshell",
        "--gateway",
        "kubernetes",
        *args,
    )


def inventory(cluster, ids):
    source = adapter_transition._source(cluster)
    assert source is not None, "No protected canonical source"
    objects = json.loads(
        cluster.kubectl(
            "-n",
            NAMESPACE,
            "get",
            "mediationbindings,pods,replicasets,deployments,configmaps",
            "-o",
            "json",
        )
    )["items"]
    assert activation.grants_ready(
        source, objects, ids, "openshell"
    ), "Native identity-bound grants are not active"
    bindings = [
        b
        for b in objects
        if b["kind"] == "MediationBinding"
        and b["spec"].get("masUID") == source["metadata"]["uid"]
        and b["metadata"].get("annotations", {}).get("ioc.cisco.com/openshell-source")
        == "true"
    ]
    assert len(bindings) == 1, "Ambiguous native binding"
    binding = bindings[0]
    name = binding["metadata"]["name"]
    middlewares = [
        o
        for o in objects
        if o["kind"] == "Pod"
        and o["metadata"].get("labels", {}).get("ioc.cisco.com/binding") == name
        and o["metadata"].get("labels", {}).get("ioc.cisco.com/openshell-role")
        == "middleware"
        and not o["metadata"].get("deletionTimestamp")
    ]
    assert len(middlewares) == 1
    volume = next(v for v in middlewares[0]["spec"]["volumes"] if v["name"] == "config")
    cm = next(
        o
        for o in objects
        if o["kind"] == "ConfigMap"
        and o["metadata"]["name"] == volume["configMap"]["name"]
    )
    config = json.loads(cm["data"]["middleware.json"])
    listing = json.loads(
        cli(cluster, name, "sandbox", "list", "--output", "json", "--page-size", "1000")
    )
    assert not listing.get("next_page_token"), "Incomplete native inventory"
    actual = {s["id"]: s for s in listing["sandboxes"]}
    assert len(actual) == len(listing["sandboxes"]), "Duplicate sandbox UUIDs"
    physical_name, pods = openshell_runtime.physical_pods(cluster)
    assert physical_name == name
    result = {
        "binding": name,
        "binding_uid": binding["metadata"]["uid"],
        "generation": binding["spec"]["configurationHash"],
        "sandboxes": {},
    }
    for role in names.ROLES:
        reference = f"kubernetes:{NAMESPACE}/Deployment:" + names.deployment(role)
        selected = [s for s in config["sandboxes"] if s["workload_ref"] == reference]
        assert len(selected) == 1, "Missing exact canonical native role"
        sandbox = selected[0]
        observed = actual[sandbox["sandbox_id"]]
        assert (
            observed["phase"].lower() == "ready" and observed["workspace"] == "default"
        )
        candidates = [
            p
            for p in pods
            if p["metadata"].get("labels", {}).get("openshell.ai/boundary-pair")
            == sandbox["sandbox_id"]
        ]
        assert len(candidates) == 1, "Missing unique actual native workload Pod"
        pod = candidates[0]
        assert (
            pod["spec"].get("securityContext", {}).get("supplementalGroupsPolicy")
            == "Strict"
        )
        assert pod["spec"].get("automountServiceAccountToken") is False
        assert not any("hostPath" in v for v in pod["spec"].get("volumes", []))
        assert any(
            c.get("type") == "Ready" and c.get("status") == "True"
            for c in pod.get("status", {}).get("conditions", [])
        )
        for app in pod["spec"]["containers"]:
            security = app.get("securityContext", {})
            assert (
                security.get("runAsNonRoot") is True
                and security.get("runAsUser", 1) != 0
                and security.get("allowPrivilegeEscalation") is False
            )
            assert not security.get("privileged") and not security.get(
                "capabilities", {}
            ).get("add")
            assert "ALL" in security.get("capabilities", {}).get("drop", [])
        result["sandboxes"][role] = {
            "id": sandbox["sandbox_id"],
            "name": observed["name"],
            "pod_uid": pod["metadata"]["uid"],
            "canonical_id": sandbox["agent_id"],
        }
    return result


def counter(cluster, runtime, role):
    port = 8001 if role == "mcp" else 8000
    code = (
        "import json,urllib.request; print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:%d/execution-count',timeout=5))))"
        % port
    )
    sandbox = runtime["sandboxes"][role]
    raw = cli(
        cluster,
        runtime["binding"],
        "sandbox",
        "exec",
        "--name",
        sandbox["name"],
        "--no-tty",
        "--no-login-shell",
        "--",
        "/usr/local/bin/python",
        "-c",
        code,
    )
    result = json.loads(raw.strip().splitlines()[-1])
    assert isinstance(result.get("instance_id"), str) and result["instance_id"]
    assert type(result.get("count")) is int and result["count"] >= 0
    return result | {"pod_uid": sandbox["pod_uid"], "sandbox_id": sandbox["id"]}


def assert_observations(action, records, runtime):
    """Require persisted native authorizations and linked successful response observations."""
    authorizations = [r for r in records if r.get("middlewareAuthorization")]
    assert authorizations, "Missing committed native authorization variant"
    seen = set()
    edges = [("coordinator", "worker", "a2a"), ("worker", "mcp", "mcp")][
        : 2 if action == "allow" else 1
    ]
    for source, destination, protocol in edges:
        sender, receiver = (
            runtime["sandboxes"][source],
            runtime["sandboxes"][destination],
        )
        selected = [
            r
            for r in authorizations
            if (r.get("sourceAgentId"), r.get("destinationAgentId"), r.get("protocol"))
            == (sender["canonical_id"], receiver["canonical_id"], protocol)
        ]
        assert selected, "Missing exact native canonical edge"
        good = []
        for record in selected:
            context = record["middlewareAuthorization"]["context"]
            assert (
                context.get("gatewayId") == runtime["binding"]
                and context.get("sandboxId") == sender["id"]
            )
            assert all(
                context.get(k)
                for k in ("evaluationId", "requestId", "method", "host", "path")
            )
            assert context["method"] == "POST", "Not a held business request"
            expected_path = "/message:send" if protocol == "a2a" else "/mcp"
            assert (
                context["path"].rstrip("/") == expected_path
            ), "Native audit belongs to another HTTP operation"
            assert (
                record.get("returnedDisposition")
                == "DISPOSITION_ACTION_" + action.upper()
            )
            assert not record.get(
                "degradationReason"
            ), "Failure posture is not a CF policy result"
            key = (context["sandboxId"], context["requestId"])
            assert key not in seen, "Duplicate native authorization request"
            seen.add(key)
            if action == "allow":
                responses = [
                    r
                    for r in records
                    if r.get("middlewareResponseObservation", {}).get(
                        "authorizationRecordId"
                    )
                    == record["auditRecordId"]
                ]
                if any(
                    r["middlewareResponseObservation"].get("context") == context
                    and (r.get("traceId"), r.get("spanId"))
                    == (record.get("traceId"), record.get("spanId"))
                    for r in responses
                ):
                    good.append(record)
            else:
                good.append(record)
        assert good, "Missing linked committed native response observation"
