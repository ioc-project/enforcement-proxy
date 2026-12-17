# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Preserve controller-owned Service routing across native Helm upgrades."""

from copy import deepcopy
import hashlib
import json
from pathlib import Path

import adapter_transition as transition
import identity
import names

OWNER = "ioc.cisco.com/binding"
LEDGER = "ioc.cisco.com/openshell-service-ledger"
ROLE = "ioc.cisco.com/openshell-role"
WORKLOADS = ("coordinator", "worker", "mcp")


def prepare_values(cluster, values):
    """Read only protected native steering; never guess or repair mixed routing."""
    routing = {}
    source = None
    bindings = None
    for name in WORKLOADS:
        service = transition._get(cluster, "service", names.service(name))
        if service is None or not service["metadata"].get("annotations", {}).get(
            LEDGER
        ):
            continue
        meta = service["metadata"]
        annotations = meta.get("annotations", {})
        if (
            meta.get("namespace") != transition.NAMESPACE
            or not meta.get("uid")
            or not meta.get("resourceVersion")
            or meta.get("deletionTimestamp")
            or annotations.get("meta.helm.sh/release-name") != "example-mas-demo"
            or annotations.get("meta.helm.sh/release-namespace") != transition.NAMESPACE
            or meta.get("labels", {}).get("app.kubernetes.io/managed-by") != "Helm"
            or meta.get("labels", {}).get("ioc.cisco.com/demo")
            != "example-mas-minikube"
        ):
            raise ValueError(
                "native Service routing requires exact demo Helm ownership"
            )
        if source is None:
            source = transition._source(cluster)
            if source is None or source["data"].get("adapter") != "openshell":
                raise ValueError(
                    "native Service routing requires its protected OpenShell source"
                )
            bindings = transition._bindings(cluster, source["metadata"]["uid"])
        native = [
            b
            for b in bindings.values()
            if b["metadata"]
            .get("annotations", {})
            .get("ioc.cisco.com/openshell-source")
            == "true"
        ]
        if len(native) != 1:
            raise ValueError("native Service routing requires one exact source binding")
        binding = native[0]
        bm = binding["metadata"]
        spec = binding["spec"]
        if (
            not bm.get("uid")
            or bm.get("deletionTimestamp")
            or bm.get("namespace") != transition.NAMESPACE
            or bm.get("labels", {}).get(OWNER) != bm["name"]
            or spec.get("workloadName") != transition.SOURCE
            or spec.get("deploymentUID") != source["metadata"]["uid"]
        ):
            raise ValueError("native Service routing binding ownership differs")
        ledger_name = (
            bm["name"] + "-svc-" + hashlib.sha256(meta["uid"].encode()).hexdigest()[:10]
        )
        if annotations[LEDGER] != ledger_name:
            raise ValueError("native Service routing ledger reference differs")
        ledger = transition._get(cluster, "configmap", ledger_name)
        if ledger is None:
            raise ValueError("native Service routing ledger is unavailable")
        lm = ledger["metadata"]
        if (
            ledger.get("immutable") is not True
            or not lm.get("uid")
            or lm.get("deletionTimestamp")
            or lm.get("namespace") != transition.NAMESPACE
            or lm.get("labels", {}).get(OWNER) != bm["name"]
            or lm.get("annotations", {}).get("ioc.cisco.com/binding-uid") != bm["uid"]
        ):
            raise ValueError("native Service routing ledger ownership differs")
        original = json.loads(ledger["data"]["service.json"])
        om = original["metadata"]
        if (
            om.get("uid") != meta["uid"]
            or om.get("name") != names.service(name)
            or om.get("namespace") != transition.NAMESPACE
            or om.get("annotations", {}).get(LEDGER)
            or original["spec"].get("selector") != {"app": name}
        ):
            raise ValueError("native Service routing ledger original differs")
        selector = service["spec"].get("selector")
        client = {OWNER: bm["name"], ROLE: "client"}
        retired = {OWNER: bm["name"], ROLE: "retired"}
        if selector not in (client, retired):
            raise ValueError(
                "mixed or foreign native Service routing; complete owned retirement before recovery"
            )
        ports = service["spec"].get("ports", [])
        original_ports = original["spec"]["ports"]
        unchanged = deepcopy(service["spec"])
        unchanged["selector"] = original["spec"]["selector"]
        unchanged["ports"] = original_ports
        if unchanged != original["spec"] or len(ports) != len(original_ports):
            raise ValueError("native Service differs outside controller-owned routing")
        for current, prior in zip(ports, original_ports, strict=True):
            normalized = deepcopy(current)
            normalized["targetPort"] = prior["targetPort"]
            if normalized != prior or (selector == retired and current != prior):
                raise ValueError("native Service public ports or drained target differ")
            target = current.get("targetPort")
            if selector == client and (
                type(target) is not int or not 20000 <= target < 20256
            ):
                raise ValueError("native Service client tunnel target is invalid")
        routing[name] = {"selector": deepcopy(selector), "ports": deepcopy(ports)}
    values["nativeServiceRouting"] = routing


def restore_after_retirement(cluster, source, bindings, supplied, env, journal_path):
    """Restore originals only after native cleanup and absence of selected source Pods."""
    selected = identity.projection(supplied, "openshell", env)
    transition._verify_completed_native_retirement(cluster, source, bindings, selected)
    owners = transition._owned_deployments(cluster, selected, bindings, "openshell")
    for name in owners:
        if transition._get(cluster, "deployment", name)["spec"].get("replicas", 1) != 0:
            raise RuntimeError(
                "selected source Deployments must be stopped before Service restoration"
            )
    observation = {
        "previous_adapter": "openshell",
        "deployments": owners,
        "bindings": bindings,
        "pod_uids": [],
    }
    if transition._old_pods(cluster, observation):
        raise RuntimeError(
            "selected source Pods remain; native Service restoration is stopped"
        )
    binding = next(iter(bindings.values()))
    path = Path(journal_path)
    expected = {
        "version": 1,
        "context": cluster.context,
        "source_uid": source["metadata"]["uid"],
        "binding_uid": binding["metadata"]["uid"],
        "generation": binding["spec"]["configurationHash"],
    }
    journal = json.loads(path.read_text()) if path.exists() else None
    if journal and journal.get("phase") != "complete":
        if any(journal.get(k) != v for k, v in expected.items()):
            raise ValueError(
                "another native Service retirement is pending; explicit recovery required"
            )
    else:
        journal = {**expected, "phase": "restoring"}
        transition._save(path, journal)
    retired = identity.projection(supplied, "openshell", env)
    retired["workloads"] = []
    fence = {
        "source_uid": source["metadata"]["uid"],
        "previous_adapter": "openshell",
        "retired_identity": retired,
    }
    transition._assert_retirement_source(cluster, fence)
    transition.restore_openshell_services(
        cluster,
        {name: b["metadata"]["uid"] for name, b in bindings.items()},
        journal,
        path,
    )
    transition._assert_retirement_source(cluster, fence)
    journal["phase"] = "complete"
    transition._save(path, journal)
