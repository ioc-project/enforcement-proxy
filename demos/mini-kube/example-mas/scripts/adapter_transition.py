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
    onboarding.provisioner.atomic_write(path, (json.dumps(value, sort_keys=True) + "\n").encode())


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
            "-n", NAMESPACE, "get", "mediationbindings", "-o", "json", "--request-timeout=5s"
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
                "-n", NAMESPACE, "get", "deployments", "-o", "json", "--request-timeout=5s"
            )
        )["items"]
    }
    expected = {x["workload_ref"].split("/Deployment:", 1)[1] for x in supplied["workloads"]}
    if (
        previous == "envoy"
        and {b["spec"].get("workloadName") for b in bindings.values()} != expected
        or previous == "shadi"
        and (
            len(bindings) != 1
            or next(iter(bindings.values()))["spec"].get("workloadName") != SOURCE
        )
    ):
        raise ValueError("adapter transition binding scope does not match the canonical owner")
    result = {}
    for name in sorted(expected):
        dep = live.get(name)
        if not dep:
            raise ValueError("adapter transition native deployment ownership unavailable")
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
            or owner not in bindings
        ):
            raise ValueError("adapter transition requires exact native Helm and binding ownership")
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
            or dep["metadata"].get("labels", {}).get("ioc.cisco.com/shadi-role") != "verifier"
            or dep["spec"]["template"]["metadata"].get("labels", {}).get(OWNER) != binding
        ):
            raise ValueError("adapter transition generated verifier ownership unavailable")
        result[name] = dep["metadata"]["uid"]
    return result


def _old_pods(cluster, journal, journal_path=None):
    objects = json.loads(
        cluster.kubectl(
            "-n", NAMESPACE, "get", "pods,replicasets", "-o", "json", "--request-timeout=5s"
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
            or o["metadata"].get("labels", {}).get(OWNER) in journal["bindings"]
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
    if journal_path is not None and before != (journal["replica_uids"], journal["pod_uids"]):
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


def prepare(cluster, supplied, target, journal_path, *, timeout=180):
    """Retire old admission, drain old physical owners, then delete by exact UID.

    The journal resumes only this source UID and unchanged owner identity. Source
    adapter stays old and members stay empty until the normal target enrollment.
    Services, PVCs, canonical owner YAML and the source ConfigMap are retained.
    """
    if target not in ("envoy", "shadi"):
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
    observed = yaml.load(source["data"]["identity.yaml"], Loader=identity._IdentityLoader)
    if pending:
        if (
            journal.get("version") != 1
            or journal.get("context") != cluster.context
            or journal.get("source_uid") != source["metadata"]["uid"]
            or journal.get("target_adapter") != target
            or journal.get("identity") != supplied
        ):
            raise ValueError("another adapter transition is pending; explicit recovery required")
        # A process may stop after target publication but before its final
        # readiness check. Resume that target; never retire it a second time.
        if journal.get("phase") == "retired" and previous == target and observed == supplied:
            return False
        if (
            journal.get("phase") == "retiring"
            and previous == journal["previous_adapter"]
            and observed == supplied
        ):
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
        if (
            previous not in ("envoy", "shadi")
            or observed != supplied
            or not supplied.get("workloads")
        ):
            raise ValueError("adapter transition requires the same complete canonical identity")
        bindings = _bindings(cluster, source["metadata"]["uid"])
        if not bindings or any(
            b["spec"].get("masID") != supplied["mas_id"] or not b["metadata"].get("uid")
            for b in bindings.values()
        ):
            raise ValueError("adapter transition binding ownership unavailable")
        deployments = _owned_deployments(cluster, supplied, bindings, previous)
        retired = copy.deepcopy(supplied)
        retired["workloads"] = []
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
            "pod_uids": sorted(
                {
                    uid
                    for b in bindings.values()
                    for uid in b.get("status", {}).get("runtimeGate", {}).get("pods", {})
                }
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
        lambda: all(_get(cluster, "deployment", name) is None for name in journal["deployments"]),
        "old Deployment deletion",
    )
    # Removing only retired exact bindings lets their existing finalizers perform
    # guard cleanup after Pods and Deployment owners are gone.
    wait(lambda: not _old_pods(cluster, journal, path), "zero old Pods")
    for name, uid in journal["bindings"].items():
        _assert_retirement_source(cluster, journal)
        _delete(cluster, "mediationbinding", name, uid)
    wait(
        lambda: all(
            _get(cluster, "mediationbinding", name) is None for name in journal["bindings"]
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
        or yaml.load(source["data"]["identity.yaml"], Loader=identity._IdentityLoader) != supplied
    ):
        raise ValueError("adapter transition target did not commit the same canonical owner")
    journal["phase"] = "complete"
    _save(path, journal)
