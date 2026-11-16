# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Replace drained demo generations; never remove protection from running Pods."""

import copy
import json
from pathlib import Path
import time
import yaml
import identity

NAMESPACE = "ioc-example-mas-demo"
OPERATOR_NAMESPACE = "ioc-example-mas-operator"
SOURCE = "example-mas-identities"
OWNER = "ioc.cisco.com/binding"
SOURCE_ANNOTATION = "ioc.cisco.com/identity-source"


def _save(path, value):
    import onboarding

    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    onboarding.provisioner.atomic_write(
        path, (json.dumps(value, sort_keys=True) + "\n").encode()
    )


def _source(cluster):
    raw = cluster.kubectl(
        "-n",
        OPERATOR_NAMESPACE,
        "get",
        "configmap/" + SOURCE,
        "-o",
        "json",
        "--ignore-not-found",
        "--request-timeout=5s",
    )
    if not raw.strip():
        return None
    result = json.loads(raw)
    meta = result["metadata"]
    labels = meta.get("labels", {})
    annotations = meta.get("annotations", {})
    if (
        meta.get("name") != SOURCE
        or meta.get("namespace") != OPERATOR_NAMESPACE
        or not meta.get("uid")
        or not meta.get("resourceVersion")
        or labels.get("app.kubernetes.io/managed-by") != "Helm"
        or labels.get("ioc.cisco.com/identity-config") != "true"
        or annotations.get("meta.helm.sh/release-name") != "example-mas"
        or annotations.get("meta.helm.sh/release-namespace") != OPERATOR_NAMESPACE
        or result["data"].get("namespace") != NAMESPACE
    ):
        raise ValueError("adapter transition requires exact protected source ownership")
    return result


def _bindings(cluster, source_uid):
    rows = json.loads(
        cluster.kubectl(
            "-n",
            NAMESPACE,
            "get",
            "mediationbindings",
            "-o",
            "json",
            "--request-timeout=5s",
        )
    )["items"]
    return {
        b["metadata"]["name"]: b
        for b in rows
        if b["metadata"].get("annotations", {}).get(SOURCE_ANNOTATION) == SOURCE
        and b["spec"].get("masUID") == source_uid
    }


def _get(cluster, kind, name):
    raw = cluster.kubectl(
        "-n",
        NAMESPACE,
        "get",
        kind + "/" + name,
        "-o",
        "json",
        "--ignore-not-found",
        "--request-timeout=5s",
    )
    return json.loads(raw) if raw.strip() else None


def _assert_retirement_source(cluster, journal):
    source = _source(cluster)
    if (
        not source
        or source["metadata"]["uid"] != journal["source_uid"]
        or source["data"].get("adapter") != journal["previous_adapter"]
        or yaml.load(source["data"]["identity.yaml"], Loader=identity._IdentityLoader)
        != journal["retired_identity"]
    ):
        raise ValueError(
            "adapter transition source changed; retained guards require explicit recovery"
        )
    return source


def _owned_deployments(cluster, supplied, bindings, previous):
    live = {
        d["metadata"]["name"]: d
        for d in json.loads(
            cluster.kubectl(
                "-n",
                NAMESPACE,
                "get",
                "deployments",
                "-o",
                "json",
                "--request-timeout=5s",
            )
        )["items"]
    }
    expected = {
        x["workload_ref"].split("/Deployment:", 1)[1] for x in supplied["workloads"]
    }
    if (
        previous == "envoy"
        and {b["spec"].get("workloadName") for b in bindings.values()} != expected
        or previous == "shadi"
        and (
            len(bindings) != 1
            or next(iter(bindings.values()))["spec"].get("workloadName") != SOURCE
        )
    ):
        raise ValueError(
            "adapter transition binding scope does not match the canonical owner"
        )
    result = {}
    for name in sorted(expected):
        dep = live.get(name)
        if not dep:
            raise ValueError(
                "adapter transition native deployment ownership unavailable"
            )
        meta = dep["metadata"]
        ann = meta.get("annotations", {})
        labels = meta.get("labels", {})
        owner = dep["spec"]["template"]["metadata"].get("labels", {}).get(OWNER)
        if (
            meta.get("namespace") != NAMESPACE
            or not meta.get("uid")
            or not meta.get("resourceVersion")
            or ann.get("meta.helm.sh/release-name") != "example-mas-demo"
            or ann.get("meta.helm.sh/release-namespace") != NAMESPACE
            or labels.get("app.kubernetes.io/managed-by") != "Helm"
            or labels.get("ioc.cisco.com/demo") != "example-mas-minikube"
            or (previous != "openshell" and owner not in bindings)
            or (
                previous == "openshell"
                and name
                in {
                    w["workload_ref"].split("/Deployment:", 1)[1]
                    for w in identity.projection(supplied, "openshell")["workloads"]
                }
                and ann.get("ioc.cisco.com/openshell-binding") not in bindings
            )
        ):
            raise ValueError(
                "adapter transition requires exact native Helm and binding ownership"
            )
        result[name] = meta["uid"]
    if previous == "shadi":
        binding = next(iter(bindings))
        name = binding + "-verifier"
        dep = live.get(name)
        if (
            not dep
            or dep["metadata"].get("namespace") != NAMESPACE
            or not dep["metadata"].get("uid")
            or dep["metadata"].get("labels", {}).get(OWNER) != binding
            or dep["metadata"].get("labels", {}).get("ioc.cisco.com/shadi-role")
            != "verifier"
            or dep["spec"]["template"]["metadata"].get("labels", {}).get(OWNER)
            != binding
        ):
            raise ValueError(
                "adapter transition generated verifier ownership unavailable"
            )
        result[name] = dep["metadata"]["uid"]
    return result


def _old_pods(cluster, journal, journal_path=None):
    objects = json.loads(
        cluster.kubectl(
            "-n",
            NAMESPACE,
            "get",
            "pods,replicasets",
            "-o",
            "json",
            "--request-timeout=5s",
        )
    )["items"]
    old_uids = set(journal["deployments"].values())
    resolved = {o["metadata"]["uid"] for o in objects if o["kind"] == "ReplicaSet"}
    replicas = set(journal.get("replica_uids", [])) | {
        o["metadata"]["uid"]
        for o in objects
        if o["kind"] == "ReplicaSet"
        and any(
            owner.get("kind") == "Deployment"
            and owner.get("controller") is True
            and owner.get("uid") in old_uids
            for owner in o["metadata"].get("ownerReferences", [])
        )
    }
    known = set(journal.get("pod_uids", []))
    pods = [
        o
        for o in objects
        if o["kind"] == "Pod"
        and (
            o["metadata"].get("uid") in known
            or (
                journal.get("previous_adapter") != "openshell"
                and o["metadata"].get("labels", {}).get(OWNER) in journal["bindings"]
            )
            or any(
                owner.get("kind") == "ReplicaSet"
                and owner.get("controller") is True
                and (owner.get("uid") in replicas or owner.get("uid") not in resolved)
                for owner in o["metadata"].get("ownerReferences", [])
            )
        )
    ]
    before = (journal.get("replica_uids", []), journal.get("pod_uids", []))
    journal["replica_uids"] = sorted(replicas)
    journal["pod_uids"] = sorted(known | {o["metadata"]["uid"] for o in pods})
    if journal_path is not None and before != (
        journal["replica_uids"],
        journal["pod_uids"],
    ):
        _save(journal_path, journal)
    return pods


def _delete(cluster, kind, name, uid):
    value = _get(cluster, kind, name)
    if value is None:
        return
    meta = value["metadata"]
    if meta.get("uid") != uid or not meta.get("resourceVersion"):
        raise ValueError("adapter transition resource UID changed; refusing deletion")
    plural = "deployments" if kind == "deployment" else "mediationbindings"
    group = "apps/v1" if kind == "deployment" else "ioc.cisco.com/v1alpha1"
    options = {
        "apiVersion": "v1",
        "kind": "DeleteOptions",
        "propagationPolicy": "Foreground",
        "preconditions": {"uid": uid, "resourceVersion": meta["resourceVersion"]},
    }
    cluster.kubectl(
        "delete",
        "--raw",
        f"/apis/{group}/namespaces/{NAMESPACE}/{plural}/{name}",
        "-f",
        "-",
        "--request-timeout=15s",
        data=json.dumps(options),
    )


def _verify_completed_native_retirement(cluster, source, bindings, supplied):
    """An empty down source needs completed cleanup and its retained owner registry."""
    import openshell_runtime as openshell

    if len(bindings) != 1:
        raise ValueError(
            "completed native retirement requires one exact source binding"
        )
    binding = next(iter(bindings.values()))
    meta = binding["metadata"]
    spec = binding["spec"]
    status = binding.get("status", {})
    gate = status.get("runtimeGate", {})
    generation = meta.get("generation")
    if (
        not generation
        or meta.get("deletionTimestamp")
        or meta.get("namespace") != NAMESPACE
        or meta.get("labels", {}).get(OWNER) != meta["name"]
        or spec.get("workloadName") != SOURCE
        or spec.get("deploymentUID") != source["metadata"]["uid"]
        or status.get("observedGeneration") != generation
        or status.get("phase") != "Retired"
        or gate.get("revoked") is not True
        or gate.get("pods") != {}
        or gate.get("generation") != spec.get("configurationHash")
        or not any(
            c.get("type") == "Qualified"
            and c.get("status") == "False"
            and c.get("reason") == "OpenShellNativeResourcesRetired"
            and c.get("observedGeneration") == generation
            for c in status.get("conditions", [])
        )
    ):
        raise ValueError(
            "native retirement is incomplete or its binding ownership changed"
        )
    deployment = _get(cluster, "deployment", meta["name"] + "-middleware")
    if deployment is None:
        raise ValueError("retired native owner registry is unavailable")
    dm = deployment["metadata"]
    template = deployment["spec"]["template"]
    if (
        not dm.get("uid")
        or dm.get("deletionTimestamp")
        or dm.get("namespace") != NAMESPACE
        or dm.get("labels", {}).get(OWNER) != meta["name"]
        or dm.get("annotations", {}).get("ioc.cisco.com/binding-uid") != meta["uid"]
        or template.get("metadata", {})
        .get("annotations", {})
        .get("ioc.cisco.com/configuration-hash")
        != spec.get("configurationHash")
    ):
        raise ValueError("retired native middleware ownership changed")
    volumes = [
        v
        for v in template["spec"].get("volumes", [])
        if v.get("name") == "config" and v.get("configMap")
    ]
    if len(volumes) != 1:
        raise ValueError("retired native owner registry is unavailable")
    registry = _get(cluster, "configmap", volumes[0]["configMap"]["name"])
    if registry is None or not openshell.registry_matches(
        template, [registry], supplied, binding
    ):
        raise ValueError(
            "retired native registry differs from the supplied canonical owner"
        )


def prepare(cluster, supplied, target, journal_path, *, timeout=180):
    """Retire old admission, drain old physical owners, then delete by exact UID.

    The journal resumes only this source UID and unchanged owner identity. Source
    adapter stays old and members stay empty until the normal target enrollment.
    Services, PVCs, canonical owner YAML and the source ConfigMap are retained.
    """
    if target not in ("envoy", "shadi", "openshell"):
        raise ValueError("unsupported adapter transition target")
    path = Path(journal_path)
    journal = json.loads(path.read_text()) if path.exists() else None
    pending = journal and journal.get("phase") != "complete"
    source = _source(cluster)
    if source is None:
        if pending:
            raise ValueError(
                "pending adapter transition lost its protected source UID; explicit recovery required"
            )
        return False
    previous = source["data"].get("adapter")
    observed = yaml.load(
        source["data"]["identity.yaml"], Loader=identity._IdentityLoader
    )
    if pending:
        if (
            journal.get("version") != 1
            or journal.get("context") != cluster.context
            or journal.get("source_uid") != source["metadata"]["uid"]
            or journal.get("target_adapter") != target
            or journal.get("identity") != supplied
        ):
            raise ValueError(
                "another adapter transition is pending; explicit recovery required"
            )
        # A process may stop after target publication but before its final
        # readiness check. Resume that target; never retire it a second time.
        if (
            journal.get("phase") == "retired"
            and previous == target
            and observed == identity.projection(supplied, target)
        ):
            return False
        if (
            journal.get("phase") == "retiring"
            and previous == journal["previous_adapter"]
            and observed == identity.projection(supplied, previous)
        ):
            patch = [
                {
                    "op": "test",
                    "path": "/metadata/uid",
                    "value": source["metadata"]["uid"],
                },
                {
                    "op": "test",
                    "path": "/metadata/resourceVersion",
                    "value": source["metadata"]["resourceVersion"],
                },
                {
                    "op": "replace",
                    "path": "/data/identity.yaml",
                    "value": json.dumps(journal["retired_identity"], sort_keys=True),
                },
            ]
            cluster.kubectl(
                "-n",
                OPERATOR_NAMESPACE,
                "patch",
                "configmap/" + SOURCE,
                "--type=json",
                "--patch",
                json.dumps(patch),
                "--request-timeout=5s",
            )
        _assert_retirement_source(cluster, journal)
        if journal.get("phase") == "retired":
            return True
    else:
        if previous == target:
            return False
        projected = identity.projection(supplied, previous)
        retired = copy.deepcopy(projected)
        retired["workloads"] = []
        completed_source = previous == "openshell" and observed == retired
        if (
            previous not in ("envoy", "shadi", "openshell")
            or (observed != projected and not completed_source)
            or not supplied.get("workloads")
        ):
            raise ValueError(
                "adapter transition requires the same complete canonical identity"
            )
        bindings = _bindings(cluster, source["metadata"]["uid"])
        if previous == "openshell":
            bindings = {
                name: b
                for name, b in bindings.items()
                if b["metadata"]
                .get("annotations", {})
                .get("ioc.cisco.com/openshell-source")
                == "true"
            }
        elif previous == "envoy":
            bindings = {
                name: b
                for name, b in bindings.items()
                if b["spec"].get("workloadName") != SOURCE
            }
        else:
            bindings = {
                name: b
                for name, b in bindings.items()
                if b["metadata"]
                .get("annotations", {})
                .get("ioc.cisco.com/openshell-source")
                != "true"
            }
        if not bindings or any(
            b["spec"].get("masID") != supplied["mas_id"] or not b["metadata"].get("uid")
            for b in bindings.values()
        ):
            raise ValueError("adapter transition binding ownership unavailable")
        if completed_source:
            _verify_completed_native_retirement(cluster, source, bindings, projected)
        deployments = _owned_deployments(cluster, supplied, bindings, previous)
        journal = {
            "version": 1,
            "context": cluster.context,
            "source_uid": source["metadata"]["uid"],
            "previous_adapter": previous,
            "target_adapter": target,
            "identity": supplied,
            "retired_identity": retired,
            "deployments": deployments,
            "bindings": {name: b["metadata"]["uid"] for name, b in bindings.items()},
            "pod_uids": (
                []
                if previous == "openshell"
                else sorted(
                    {
                        uid
                        for b in bindings.values()
                        for uid in b.get("status", {})
                        .get("runtimeGate", {})
                        .get("pods", {})
                    }
                )
            ),
            "phase": "retiring",
        }
        _old_pods(cluster, journal)
        _save(path, journal)
        patch = [
            {"op": "test", "path": "/metadata/uid", "value": source["metadata"]["uid"]},
            {
                "op": "test",
                "path": "/metadata/resourceVersion",
                "value": source["metadata"]["resourceVersion"],
            },
            {
                "op": "replace",
                "path": "/data/identity.yaml",
                "value": json.dumps(retired, sort_keys=True),
            },
        ]
        if observed != retired:
            cluster.kubectl(
                "-n",
                OPERATOR_NAMESPACE,
                "patch",
                "configmap/" + SOURCE,
                "--type=json",
                "--patch",
                json.dumps(patch),
                "--request-timeout=5s",
            )
    deadline = time.monotonic() + timeout

    def wait(predicate, message):
        while time.monotonic() < deadline:
            _assert_retirement_source(cluster, journal)
            if predicate():
                return
            time.sleep(1)
        raise RuntimeError(
            "adapter transition timed out waiting for "
            + message
            + "; retained guards require explicit recovery"
        )

    def retired():
        rows = _bindings(cluster, journal["source_uid"])
        for name, uid in journal["bindings"].items():
            b = rows.get(name)
            if b is None:
                continue  # No binding means admission cannot be read.
            if b["metadata"].get("uid") != uid:
                raise ValueError("adapter transition binding UID changed")
            gate = b.get("status", {}).get("runtimeGate", {})
            if (
                gate.get("revoked") is not True
                or gate.get("pods") != {}
                or b.get("status", {}).get("phase") != "Retired"
            ):
                return False
            if journal["previous_adapter"] == "openshell" and not any(
                c.get("reason") == "OpenShellNativeResourcesRetired"
                and c.get("type") == "Qualified"
                and c.get("status") == "False"
                for c in b.get("status", {}).get("conditions", [])
            ):
                return False
        return True

    wait(retired, "admission retirement")
    for name, uid in journal["deployments"].items():
        _assert_retirement_source(cluster, journal)
        dep = _get(cluster, "deployment", name)
        if dep is None:
            continue
        meta = dep["metadata"]
        if meta.get("uid") != uid:
            raise ValueError("adapter transition deployment UID changed")
        if dep["spec"].get("replicas", 1) != 0:
            patch = [
                {"op": "test", "path": "/metadata/uid", "value": uid},
                {
                    "op": "test",
                    "path": "/metadata/resourceVersion",
                    "value": meta["resourceVersion"],
                },
                {"op": "replace", "path": "/spec/replicas", "value": 0},
            ]
            cluster.kubectl(
                "-n",
                NAMESPACE,
                "patch",
                "deployment/" + name,
                "--type=json",
                "--patch",
                json.dumps(patch),
                "--request-timeout=5s",
            )
    wait(lambda: not _old_pods(cluster, journal, path), "zero old Pods")
    for name, uid in journal["deployments"].items():
        _assert_retirement_source(cluster, journal)
        _delete(cluster, "deployment", name, uid)
    wait(
        lambda: all(
            _get(cluster, "deployment", name) is None for name in journal["deployments"]
        ),
        "old Deployment deletion",
    )
    # Removing only retired exact bindings lets their existing finalizers perform
    # guard cleanup after Pods and Deployment owners are gone.
    wait(lambda: not _old_pods(cluster, journal, path), "zero old Pods")
    if journal["previous_adapter"] == "openshell":
        restore_openshell_services(cluster, journal["bindings"], journal, path)
    else:
        for name, uid in journal["bindings"].items():
            _assert_retirement_source(cluster, journal)
            _delete(cluster, "mediationbinding", name, uid)
    if journal["previous_adapter"] != "openshell":
        wait(
            lambda: all(
                _get(cluster, "mediationbinding", name) is None
                for name in journal["bindings"]
            ),
            "retired binding cleanup",
        )
    journal["phase"] = "retired"
    _save(path, journal)
    return True


def complete(cluster, supplied, target, journal_path):
    path = Path(journal_path)
    if not path.exists():
        return
    journal = json.loads(path.read_text())
    if journal.get("phase") == "complete":
        return
    source = _source(cluster)
    if (
        journal.get("phase") != "retired"
        or journal.get("context") != cluster.context
        or journal.get("identity") != supplied
        or journal.get("target_adapter") != target
        or not source
        or source["metadata"]["uid"] != journal.get("source_uid")
        or source["data"].get("adapter") != target
        or yaml.load(source["data"]["identity.yaml"], Loader=identity._IdentityLoader)
        != identity.projection(supplied, target)
    ):
        raise ValueError(
            "adapter transition target did not commit the same canonical owner"
        )
    journal["phase"] = "complete"
    _save(path, journal)


def restore_openshell_services(cluster, bindings, journal=None, journal_path=None):
    """Restore exact recorded Helm Services after native UUID retirement completes."""
    ledger_key = "ioc.cisco.com/openshell-service-ledger"
    services = json.loads(
        cluster.kubectl("-n", NAMESPACE, "get", "services", "-o", "json")
    )["items"]
    patches = []
    for service in services:
        meta = service["metadata"]
        ledger = meta.get("annotations", {}).get(ledger_key)
        if not ledger:
            continue
        binding = next(
            (name for name in bindings if ledger.startswith(name + "-svc-")), None
        )
        if binding is None:
            continue
        record = json.loads(
            cluster.kubectl("-n", NAMESPACE, "get", "configmap/" + ledger, "-o", "json")
        )
        rm = record["metadata"]
        original = json.loads(record["data"]["service.json"])
        if (
            record.get("immutable") is not True
            or rm.get("labels", {}).get(OWNER) != binding
            or rm.get("annotations", {}).get("ioc.cisco.com/binding-uid")
            != bindings[binding]
            or rm.get("deletionTimestamp")
            or original["metadata"].get("uid") != meta.get("uid")
            or original["metadata"].get("namespace") != NAMESPACE
            or original["metadata"].get("name") != meta["name"]
            or meta.get("annotations", {}).get("meta.helm.sh/release-name")
            != "example-mas-demo"
            or meta.get("annotations", {}).get("meta.helm.sh/release-namespace")
            != NAMESPACE
            or meta.get("labels", {}).get("app.kubernetes.io/managed-by") != "Helm"
        ):
            raise ValueError(
                "native Service ledger ownership differs; refusing restoration"
            )
        patches.append(
            {
                "name": meta["name"],
                "uid": meta["uid"],
                "spec": original["spec"],
                "ledger": ledger,
                "ledger_uid": rm["uid"],
            }
        )
    if journal is not None:
        if "services" not in journal:
            journal["services"] = patches
            _save(journal_path, journal)
        patches = journal["services"]
    for recorded in patches:
        live = _get(cluster, "service", recorded["name"])
        if live is None or live["metadata"].get("uid") != recorded["uid"]:
            raise ValueError("native Service UID changed during restoration")
        meta = live["metadata"]
        spec = recorded["spec"]
        reference = meta.get("annotations", {}).get(ledger_key)
        if reference not in (None, recorded["ledger"]):
            raise ValueError(
                "native Service routing ownership changed during restoration"
            )
        patch = [
            {"op": "test", "path": "/metadata/uid", "value": meta["uid"]},
            {
                "op": "test",
                "path": "/metadata/resourceVersion",
                "value": meta["resourceVersion"],
            },
            {"op": "replace", "path": "/spec/selector", "value": spec["selector"]},
            {"op": "replace", "path": "/spec/ports", "value": spec["ports"]},
            {
                "op": "remove",
                "path": "/metadata/annotations/ioc.cisco.com~1openshell-service-ledger",
            },
        ]
        if reference:
            cluster.kubectl(
                "-n",
                NAMESPACE,
                "patch",
                "service/" + meta["name"],
                "--type=json",
                "--patch",
                json.dumps(patch),
            )
        elif (
            live["spec"].get("selector") != spec["selector"]
            or live["spec"].get("ports") != spec["ports"]
        ):
            raise ValueError(
                "restored native Service changed before transition completed"
            )
        # A future adapter can change this Service while preserving its UID.
        # Retire only this exact old immutable ledger so native return can record
        # the new original, without replacing gateway/PVC/trust ownership.
        ledger = _get(cluster, "configmap", recorded["ledger"])
        if ledger is not None:
            lm = ledger["metadata"]
            if lm.get("uid") != recorded["ledger_uid"]:
                raise ValueError("native Service ledger UID changed during restoration")
            options = {
                "apiVersion": "v1",
                "kind": "DeleteOptions",
                "preconditions": {
                    "uid": lm["uid"],
                    "resourceVersion": lm["resourceVersion"],
                },
            }
            cluster.kubectl(
                "delete",
                "--raw",
                f'/api/v1/namespaces/{NAMESPACE}/configmaps/{lm["name"]}',
                "-f",
                "-",
                data=json.dumps(options),
            )
