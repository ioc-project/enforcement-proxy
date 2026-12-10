# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Helm lifecycle for the isolated demo; credentials remain outside release values."""

import json
import ipaddress
import yaml
from copy import deepcopy
import tempfile
import re
from pathlib import Path
from cli_runtime import runtime as cli_runtime

ROOT = Path(__file__).resolve().parents[4]
CHART = Path(__file__).resolve().parents[1] / "helm"
RELEASE = "example-mas-demo"
NAMESPACE = "ioc-example-mas-demo"
OPERATOR_NAMESPACE = "ioc-example-mas-operator"
ISTIO_VERSION = "1.30.2"


def operator_crd_create(cluster):
    """Do not claim a pre-provisioned or another release's binding CRD."""
    raw = cluster.kubectl(
        "get",
        "crd",
        "mediationbindings.ioc.cisco.com",
        "-o",
        "json",
        "--ignore-not-found",
    )
    if not raw.strip():
        return True
    annotations = json.loads(raw)["metadata"].get("annotations", {})
    return (
        annotations.get("meta.helm.sh/release-name") == "example-mas"
        and annotations.get("meta.helm.sh/release-namespace") == OPERATOR_NAMESPACE
    )


def upgrade_flags(command):
    # Helm 4 defaults to SSA, conflicting with this harness's existing field
    # managers. Do not force ownership; use the Helm 3-compatible update path.
    version = command("helm", "version", "--template", "{{.Version}}").strip()
    return (
        ["--server-side=false"] if int(version.lstrip("v").split(".")[0]) >= 4 else []
    )


def documents(raw):
    return [document for document in yaml.safe_load_all(raw) if document]


def json_stream(raw):
    decoder, objects = json.JSONDecoder(), []
    raw = raw.lstrip()
    while raw:
        value, end = decoder.raw_decode(raw)
        objects.extend(value.get("items", [value]))
        raw = raw[end:].lstrip()
    return objects


def render(
    command,
    images=None,
    mas_id="",
    registry=True,
    stack=True,
    activate=True,
    *,
    resolved=None,
):
    if resolved is None:
        from chart_values import values as demo_values

        resolved = release_values(
            demo_values(images, mas_id, registry, stack, activate=activate)
        )
    raw = command(
        "helm",
        "template",
        RELEASE,
        CHART,
        "--namespace",
        NAMESPACE,
        "--values",
        "-",
        data=json.dumps(resolved),
    )
    return raw, documents(raw)


def release_values(values):
    """Keep the single resolved native values snapshot stable across Helm calls."""
    return deepcopy(values)


def check_ownership(cluster, objects):
    """Reject every existing object that is not owned by this exact Helm release."""
    legacy_storage = {'ioc-db': 'ioc-scale-db', 'ioc-clickhouse': 'ioc-scale-oxp-clickhouse',
                      'ioc-neo4j': 'ioc-scale-oxp-neo4j', 'ioc-redis': 'ioc-scale-oxp-redis',
                      'ioc-demo-registry': 'demo-registry'}
    for desired in objects:
        meta = desired["metadata"]
        namespace, name = meta["namespace"], meta["name"]
        if namespace not in (NAMESPACE, OPERATOR_NAMESPACE):
            raise ValueError("demo chart crossed namespace boundary")
        if namespace == OPERATOR_NAMESPACE and name != ("demo-registry" if desired["kind"] == "PersistentVolumeClaim" else "ioc-demo-registry"):
            raise ValueError("demo chart attempted to own operator resources")
        if desired['kind'] == 'Deployment' and name in legacy_storage:
            previous = legacy_storage[name]
            if cluster.kubectl('-n', namespace, 'get', 'deployment', previous, '-o', 'name', '--ignore-not-found').strip():
                raise ValueError('Retire the existing Example MAS Deployment before applying its new name: ' + previous)
        raw = cluster.kubectl(
            "-n",
            namespace,
            "get",
            desired["kind"],
            name,
            "-o",
            "json",
            "--ignore-not-found",
        )
        if not raw.strip():
            continue
        live = json.loads(raw)["metadata"]
        annotations = live.get("annotations", {})
        labels = live.get("labels", {})
        if (
            annotations.get("meta.helm.sh/release-name") != RELEASE
            or annotations.get("meta.helm.sh/release-namespace") != NAMESPACE
            or labels.get("app.kubernetes.io/managed-by") != "Helm"
            or labels.get("ioc.cisco.com/demo") not in (None, "example-mas-minikube")
        ):
            raise ValueError(
                "refusing a resource without this exact demo Helm ownership: " + name
            )


def retry_failed_initializers(cluster, objects):
    """An explicit deployment may retry its own terminal failed initialization Jobs."""
    for desired in objects:
        meta = desired["metadata"]
        name, namespace = meta["name"], meta.get("namespace")
        if desired["kind"] != "Job" or not re.fullmatch(
            r"ioc-(db|scope-(clickhouse|rabbitmq))-init-[a-f0-9]{10}", name
        ):
            continue
        if namespace != NAMESPACE:
            raise ValueError("initialization Job crossed namespace boundary")
        raw = cluster.kubectl(
            "-n",
            namespace,
            "get",
            "job",
            name,
            "-o",
            "json",
            "--ignore-not-found",
            "--request-timeout=10s",
        )
        if not raw.strip():
            continue
        live = json.loads(raw)
        if not any(
            c.get("type") == "Failed" and c.get("status") == "True"
            for c in live.get("status", {}).get("conditions", [])
        ):
            continue
        metadata = live["metadata"]
        labels, annotations = metadata.get("labels", {}), metadata.get(
            "annotations", {}
        )
        owned = (
            metadata.get("name") == name
            and metadata.get("namespace") == namespace
            and annotations.get("meta.helm.sh/release-name") == RELEASE
            and annotations.get("meta.helm.sh/release-namespace") == NAMESPACE
            and labels.get("ioc.cisco.com/demo") == "example-mas-minikube"
            and labels.get("app.kubernetes.io/managed-by") == "Helm"
        )
        if not owned or not metadata.get("uid") or not metadata.get("resourceVersion"):
            raise ValueError(
                "refusing to retry a failed initialization Job without this demo release ownership: "
                + name
            )
        # A replacement or changed Job must not be deleted after this observation.
        options = {
            "apiVersion": "v1",
            "kind": "DeleteOptions",
            "propagationPolicy": "Foreground",
            "preconditions": {
                "uid": metadata["uid"],
                "resourceVersion": metadata["resourceVersion"],
            },
        }
        cluster.kubectl(
            "delete",
            "--raw",
            f"/apis/batch/v1/namespaces/{namespace}/jobs/{name}",
            "-f",
            "-",
            "--request-timeout=15s",
            data=json.dumps(options),
        )
        cluster.kubectl(
            "-n", namespace, "wait", "--for=delete", "job/" + name, "--timeout=60s"
        )


def api_server_egress(service, slices):
    """Derive exact pre/post-DNAT API destinations from the selected cluster."""

    def cidr(value, version=None):
        if not isinstance(value, str):
            raise ValueError()
        address = ipaddress.ip_address(value)
        if (
            address.is_unspecified
            or address.is_loopback
            or address.is_multicast
            or address.is_link_local
            or (version and address.version != version)
        ):
            raise ValueError()
        return str(address) + "/" + str(address.max_prefixlen)

    try:
        metadata, spec = service["metadata"], service["spec"]
        ports = spec["ports"]
        if (
            metadata.get("name") != "kubernetes"
            or metadata.get("namespace") != "default"
            or len(ports) != 1
        ):
            raise ValueError()
        port = ports[0]
        target = port.get("targetPort", port["port"])
        if (
            port["port"] != 443
            or port.get("protocol", "TCP") != "TCP"
            or not isinstance(port.get("name"), str)
            or not port["name"]
            or type(target) is not int
            or not 1 <= target <= 65535
        ):
            raise ValueError()
        cluster_ips = spec.get("clusterIPs") or [spec["clusterIP"]]
        if not isinstance(cluster_ips, list) or spec["clusterIP"] != cluster_ips[0]:
            raise ValueError()
        destinations = {(cidr(address), 443) for address in cluster_ips}
        backends = set()
        for item in slices["items"]:
            meta = item["metadata"]
            version = {"IPv4": 4, "IPv6": 6}.get(item["addressType"])
            matching = [
                entry for entry in item["ports"] if entry.get("name") == port["name"]
            ]
            if (
                meta.get("namespace") != "default"
                or meta.get("deletionTimestamp")
                or meta.get("labels", {}).get("kubernetes.io/service-name")
                != "kubernetes"
                or not version
                or len(matching) != 1
                or matching[0].get("protocol", "TCP") != "TCP"
                or type(matching[0].get("port")) is not int
                or matching[0]["port"] != target
            ):
                raise ValueError()
            for endpoint in item["endpoints"]:
                conditions = endpoint.get("conditions", {})
                if (
                    conditions.get("ready") is not True
                    or conditions.get("terminating") is True
                    or conditions.get("serving") is False
                ):
                    continue
                if (
                    not isinstance(endpoint["addresses"], list)
                    or not endpoint["addresses"]
                ):
                    raise ValueError()
                backends.update(
                    (cidr(address, version), target)
                    for address in endpoint["addresses"]
                )
        if not backends:
            raise ValueError()
        return [
            {"cidr": address, "port": port}
            for address, port in sorted(destinations | backends)
        ]
    except (ValueError, KeyError, TypeError, AttributeError, IndexError):
        raise ValueError(
            "selected cluster API server Service and ready endpoints are missing or invalid"
        ) from None


def discover_api_server_egress(cluster):
    service = json.loads(
        cluster.kubectl(
            "-n",
            "default",
            "get",
            "service/kubernetes",
            "-o",
            "json",
            "--request-timeout=5s",
        )
    )
    slices = json.loads(
        cluster.kubectl(
            "-n",
            "default",
            "get",
            "endpointslices",
            "-l",
            "kubernetes.io/service-name=kubernetes",
            "-o",
            "json",
            "--request-timeout=5s",
        )
    )
    return api_server_egress(service, slices)


def install(
    cluster, command, images=None, mas_id="", stack=True, activate=True, ce_active=False
):
    from chart_values import values as demo_values

    resolved = demo_values(
        images, mas_id, stack=stack, activate=activate, ce_active=ce_active
    )
    return install_resolved(cluster, command, resolved)


def install_resolved(cluster, command, resolved):
    cli_runtime.demo_cli.require_installed()
    values = release_values(resolved)
    if values.get("adapter") == "openshell" and values.get("stack", {}).get("enabled"):
        from openshell_services import prepare_values

        prepare_values(cluster, values)
    if values.get("protectedLocal") and values.get("stack", {}).get("enabled"):
        values["apiServerEgress"] = discover_api_server_egress(cluster)
    _, objects = render(command, resolved=values)
    check_ownership(cluster, objects)
    retry_failed_initializers(cluster, objects)
    cli_runtime.apply_platform(cluster, values, CHART, RELEASE, namespace=NAMESPACE,
        server_side=False if '--server-side=false' in upgrade_flags(command) else None)
    return objects


def install_istio(cluster, command, env=None):
    """Use official pinned charts; preserve shared CRDs from an existing mesh."""
    chart_base = (
        f"oci://gcr.io/istio-release/charts/base:{ISTIO_VERSION}"
    )
    chart_pilot = f"oci://gcr.io/istio-release/charts/istiod:{ISTIO_VERSION}"
    if not cluster.kubectl(
        "get",
        "crd",
        "proxyconfigs.networking.istio.io",
        "-o",
        "name",
        "--ignore-not-found",
    ).strip():
        command(
            "helm",
            "upgrade",
            "--install",
            "istio-base",
            chart_base,
            "--kube-context",
            cluster.context,
            "--namespace",
            "istio-system",
            "--create-namespace",
            "--set",
            "defaultRevision=example",
            "--wait",
            "--timeout=5m",
            *upgrade_flags(command),
        )
    import settings

    local = (settings.environment() if env is None else env).get(
        "DEMO_ADAPTER", "envoy"
    ) == "envoy"
    values = {
        "revision": "example",
        # The Go response gate cannot intercept informational response headers.
        "env": {"ENABLE_100_CONTINUE_HEADERS": "false"},
        "autoscaleEnabled": False,
        "resources": {"requests": {"cpu": "100m", "memory": "256Mi"}},
        "meshConfig": {
            "extensionProviders": [
                {
                    "name": "example-otel",
                    "opentelemetry": {
                        "service": f"ioc-otel-collector.{NAMESPACE}.svc.cluster.local",
                        "port": 4317,
                    },
                }
            ]
        },
        "cni": {"enabled": local},
        "global": {
            "proxy": {
                "resources": {
                    "requests": {"cpu": "100m", "memory": "128Mi"},
                    "limits": {"cpu": "2", "memory": "1Gi"},
                }
            }
        },
    }
    with tempfile.TemporaryDirectory(prefix="ioc-example-istio-") as temporary:
        path = Path(temporary) / "values.json"
        path.write_text(json.dumps(values))
        # Render the downloaded archive so OCI pull metadata cannot enter the manifest stream.
        command("helm", "pull", chart_pilot, "--destination", temporary)
        chart_pilot = Path(temporary) / f"istiod-{ISTIO_VERSION}.tgz"
        # These official templates are YAML; let kubectl convert each object to
        # JSON locally. The conversion is read-only and does not print Secrets.
        raw = command(
            "helm",
            "template",
            "istio-example",
            chart_pilot,
            "--namespace",
            "istio-system",
            "-f",
            path,
        )
        converted = cluster.kubectl(
            "create",
            "--dry-run=client",
            "--validate=false",
            "-f",
            "-",
            "-o",
            "json",
            data=raw,
        )
        objects = json_stream(converted)
        for desired in objects:
            meta = desired["metadata"]
            namespace = meta.get("namespace")
            args = ["-n", namespace] if namespace else []
            live = cluster.kubectl(
                *args,
                "get",
                desired["kind"],
                meta["name"],
                "-o",
                "json",
                "--ignore-not-found",
            )
            if not live.strip():
                continue
            live_meta = json.loads(live)["metadata"]
            annotations = live_meta.get("annotations", {})
            if annotations.get("meta.helm.sh/release-name") not in (
                None,
                "istio-example",
            ):
                raise ValueError("example Istio object belongs to another Helm release")
            if annotations.get("meta.helm.sh/release-name") == "istio-example":
                if (
                    annotations.get("meta.helm.sh/release-namespace") != "istio-system"
                    or live_meta.get("labels", {}).get("app.kubernetes.io/managed-by")
                    != "Helm"
                ):
                    raise ValueError(
                        "example Istio object has incompatible Helm ownership"
                    )
                # Official chart objects such as ServiceAccounts need not carry
                # istio.io/rev. Already-owned objects require no adoption patch.
                continue
            if live_meta.get("labels", {}).get("istio.io/rev") != "example":
                raise ValueError(
                    "refusing to adopt a non-example mesh resource: " + meta["name"]
                )
            patch = {
                "metadata": {
                    "labels": {"app.kubernetes.io/managed-by": "Helm"},
                    "annotations": {
                        "meta.helm.sh/release-name": "istio-example",
                        "meta.helm.sh/release-namespace": "istio-system",
                    },
                }
            }
            cluster.kubectl(
                *args,
                "patch",
                desired["kind"],
                meta["name"],
                "--type=merge",
                "--patch",
                json.dumps(patch),
            )
        command(
            "helm",
            "upgrade",
            "--install",
            "istio-example",
            chart_pilot,
            "--kube-context",
            cluster.context,
            "--namespace",
            "istio-system",
            "--create-namespace",
            "-f",
            path,
            "--wait",
            "--timeout=5m",
            *upgrade_flags(command),
        )

    if not local:
        return
    # CNI owns Pod redirection; application Pods never receive NET_ADMIN.
    command(
        "helm",
        "upgrade",
        "--install",
        "istio-cni",
        f"oci://gcr.io/istio-release/charts/cni:{ISTIO_VERSION}",
        "--kube-context",
        cluster.context,
        "--namespace",
        "istio-system",
        "--set",
        "cni.cniBinDir=/opt/cni/bin",
        "--set",
        "cni.cniConfDir=/etc/cni/net.d",
        "--wait",
        "--timeout=5m",
        *upgrade_flags(command),
    )
