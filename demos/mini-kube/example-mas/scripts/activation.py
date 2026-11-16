# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Observe current native grants before committing the demo's owner selection."""

from datetime import datetime, timezone
import yaml
import json
import hashlib
import identity

OWNER = "ioc.cisco.com/binding"
GENERATION = "ioc.cisco.com/configuration-hash"


def identity_revision(supplied):
    """Match declaration.IdentityConfig.Revision, including Go JSON string escaping."""
    normalized = {"workspace": "default", "mas_id": supplied["mas_id"], "workloads": []}
    for member in sorted(supplied["workloads"], key=lambda item: item["workload_ref"]):
        item = {"workload_ref": member["workload_ref"], "kind": member["kind"]}
        for key in ("agent_id", "mcp_server_id"):
            if member.get(key):
                item[key] = member[key]
        normalized["workloads"].append(item)
    providers = supplied.get("external_destinations", [])
    if providers:
        normalized["external_destinations"] = [
            {"setting": item["setting"], "agent_id": item["agent_id"]}
            for item in sorted(providers, key=lambda item: item["setting"])
        ]
    raw = json.dumps(normalized, ensure_ascii=False, separators=(",", ":"))
    for char in ("<", ">", "&", "\u2028", "\u2029"):
        raw = raw.replace(char, "\\u%04x" % ord(char))
    return hashlib.sha256(raw.encode()).hexdigest()


def _controller(metadata, kind):
    owners = [
        owner
        for owner in metadata.get("ownerReferences", [])
        if owner.get("controller") is True and owner.get("kind") == kind
    ]
    return owners[0]["uid"] if len(owners) == 1 else None


def _retired_openshell_binding(binding):
    """Native retirement retains state ownership after its authorization is empty."""
    status = binding.get("status", {})
    gate = status.get("runtimeGate", {})
    return (
        binding["metadata"].get("annotations", {}).get("ioc.cisco.com/openshell-source")
        == "true"
        and status.get("phase") == "Retired"
        and gate.get("revoked") is True
        and gate.get("pods") == {}
    )


def grants_ready(source, objects, supplied, adapter, now=None):
    """Check a read-only API snapshot; partial unsupported coverage stays explicit."""
    now = now or datetime.now(timezone.utc)
    if adapter == "openshell":
        import openshell_runtime

        return openshell_runtime.grants_ready(source, objects, supplied, now)
    try:
        metadata, data = source["metadata"], source["data"]
        source_uid = metadata["uid"]
        if (
            not source_uid
            or metadata.get("deletionTimestamp")
            or metadata["name"] != "example-mas-identities"
            or metadata["namespace"] != "ioc-example-mas-operator"
            or data["namespace"] != identity.NAMESPACE
            or data["adapter"] != adapter
            or yaml.load(data["identity.yaml"], Loader=identity._IdentityLoader)
            != supplied
        ):
            return False
        required = {
            item["workload_ref"].split("/Deployment:", 1)[1]
            for item in supplied["workloads"]
        }
        if not required:
            return False  # Retirement has its own explicit path, never a vacuous grant.
        deployments = {
            o["metadata"]["name"]: o for o in objects if o["kind"] == "Deployment"
        }
        replicas = {
            o["metadata"]["uid"]: o for o in objects if o["kind"] == "ReplicaSet"
        }
        pods = [
            o
            for o in objects
            if o["kind"] == "Pod" and not o["metadata"].get("deletionTimestamp")
        ]
        bindings = [
            o
            for o in objects
            if o["kind"] == "MediationBinding"
            and o["spec"].get("masUID") == source_uid
            and not _retired_openshell_binding(o)
        ]
        expected = required if adapter == "envoy" else {"example-mas-identities"}
        if (
            len(bindings) != len(expected)
            or {b["spec"]["workloadName"] for b in bindings} != expected
        ):
            return False
        for binding in bindings:
            meta, spec, status = binding["metadata"], binding["spec"], binding["status"]
            gate = status["runtimeGate"]
            generation = spec["configurationHash"]
            if (
                meta.get("deletionTimestamp")
                or spec.get("masID") != supplied["mas_id"]
                or spec.get("identityRevision") != identity_revision(supplied)
                or not meta["uid"]
                or not generation
                or status.get("observedGeneration") != meta["generation"]
                or status.get("desiredGeneration") != generation
                or gate.get("generation") != generation
                or gate.get("epoch") != "example-mas-minikube:" + meta["uid"]
                or type(gate.get("revision")) is not int
                or gate["revision"] <= 0
                or gate.get("revoked") is not False
                or datetime.fromisoformat(gate["expires_at"].replace("Z", "+00:00"))
                <= now
            ):
                return False
            names = (
                {spec["workloadName"]}
                if adapter == "envoy"
                else required | {meta["name"] + "-verifier"}
            )
            if adapter == "shadi" and spec.get("deploymentUID") != source_uid:
                return False
            admitted = {}
            for name in names:
                deployment = deployments[name]
                depmeta, template = (
                    deployment["metadata"],
                    deployment["spec"]["template"]["metadata"],
                )
                desired = deployment["spec"].get("replicas", 1)
                if (
                    depmeta.get("deletionTimestamp")
                    or desired <= 0
                    or template.get("labels", {}).get(OWNER) != meta["name"]
                    or template.get("annotations", {}).get(GENERATION) != generation
                    or (
                        adapter == "envoy"
                        and spec.get("deploymentUID") != depmeta["uid"]
                    )
                ):
                    return False
                current = []
                for pod in pods:
                    replica = replicas.get(_controller(pod["metadata"], "ReplicaSet"))
                    if (
                        replica
                        and _controller(replica["metadata"], "Deployment")
                        == depmeta["uid"]
                    ):
                        current.append(pod)
                if len(current) != desired:
                    return False
                for pod in current:
                    pm, ps = pod["metadata"], pod["status"]
                    containers = ps.get("containerStatuses", [])
                    ips = [item["ip"] for item in ps.get("podIPs", [])]
                    if (
                        pm.get("labels", {}).get(OWNER) != meta["name"]
                        or pm.get("annotations", {}).get(GENERATION) != generation
                        or ps.get("phase") != "Running"
                        or not ips
                        or not any(
                            c.get("type") == "Ready" and c.get("status") == "True"
                            for c in ps.get("conditions", [])
                        )
                        or {c["name"] for c in containers}
                        != {c["name"] for c in pod["spec"]["containers"]}
                        or not all(c.get("ready") is True for c in containers)
                    ):
                        return False
                    admitted[pm["uid"]] = ips
            if gate.get("pods") != admitted:
                return False
        return True
    except (KeyError, ValueError, TypeError, AttributeError, yaml.YAMLError):
        return False


def local_projections_ready(objects, supplied, read_projection):
    """Observe delivered local identity bytes in each actual trusted Envoy proxy."""
    try:
        members = {
            item["workload_ref"].split("/Deployment:", 1)[1]: item
            for item in supplied["workloads"]
        }
        deployments = {
            o["metadata"]["name"]: o for o in objects if o["kind"] == "Deployment"
        }
        pods = {o["metadata"]["uid"]: o for o in objects if o["kind"] == "Pod"}
        profiles = {
            o["metadata"]["name"]: o for o in objects if o["kind"] == "ConfigMap"
        }
        bindings = [
            o
            for o in objects
            if o["kind"] == "MediationBinding"
            and o["spec"].get("workloadName") in members
        ]
        if len(bindings) != len(members):
            return False
        for binding in bindings:
            meta, spec = binding["metadata"], binding["spec"]
            profile = profiles[meta["name"] + "-profile"]
            if (
                profile["metadata"].get("deletionTimestamp")
                or profile["metadata"].get("labels", {}).get(OWNER) != meta["name"]
            ):
                return False
            data = profile.get("data", {})
            if "local-workload.json" not in data:
                continue  # Inbound-only MCP has no local caller identity projection.
            member = members[spec["workloadName"]]
            deployment = deployments[spec["workloadName"]]
            expected = {
                "binding_uid": meta["uid"],
                "configuration_hash": spec["configurationHash"],
                "identity": {
                    "mas_id": supplied["mas_id"],
                    "source_agent_id": member["agent_id"],
                    "namespace": identity.NAMESPACE,
                    "service_account": deployment["spec"]["template"]["spec"][
                        "serviceAccountName"
                    ],
                    "deployment_uid": deployment["metadata"]["uid"],
                },
                "pods": binding["status"]["runtimeGate"]["pods"],
            }
            if (
                not expected["pods"]
                or json.loads(data["local-workload.json"]) != expected
            ):
                return False
            for uid in expected["pods"]:
                if (
                    json.loads(read_projection(pods[uid]["metadata"]["name"]))
                    != expected
                ):
                    return False
        return True
    except (KeyError, ValueError, TypeError, AttributeError, RuntimeError):
        return False
