"""Helm lifecycle for the isolated demo; credentials remain outside release values."""
import json
from copy import deepcopy
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
CHART = Path(__file__).resolve().parents[1] / "helm"
RELEASE = "noa-demo"
NAMESPACE = "ioc-noa-demo"
OPERATOR_NAMESPACE = "ioc-noa-operator"
ISTIO_VERSION = "1.30.2"


def operator_crd_create(cluster):
    """Do not claim a pre-provisioned or another release's binding CRD."""
    raw = cluster.kubectl('get', 'crd', 'mediationbindings.ioc.cisco.com', '-o', 'json', '--ignore-not-found')
    if not raw.strip():
        return True
    annotations = json.loads(raw)['metadata'].get('annotations', {})
    return (annotations.get('meta.helm.sh/release-name') == 'noa' and
            annotations.get('meta.helm.sh/release-namespace') == OPERATOR_NAMESPACE)


def upgrade_flags(command):
    # Helm 4 defaults to SSA, conflicting with this harness's existing field
    # managers. Do not force ownership; use the Helm 3-compatible update path.
    version = command("helm", "version", "--template", "{{.Version}}").strip()
    return ["--server-side=false"] if int(version.lstrip("v").split(".")[0]) >= 4 else []


def documents(raw):
    # Our demo chart emits JSON documents, which Helm accepts as YAML. Keep the
    # stdlib-only launcher; do not require PyYAML for rendering or migration.
    return [json.loads(part[part.index("{"):]) for part in raw.split("\n---") if "{" in part]


def json_stream(raw):
    decoder, objects = json.JSONDecoder(), []
    raw = raw.lstrip()
    while raw:
        value, end = decoder.raw_decode(raw)
        objects.extend(value.get("items", [value]))
        raw = raw[end:].lstrip()
    return objects


def render(command, images=None, mas_id="", registry=True, stack=True, activate=True):
    from chart_values import values as demo_values
    values = demo_values(images, mas_id, registry, stack, activate=activate)
    raw = command("helm", "template", RELEASE, CHART, "--namespace", NAMESPACE,
                  "--values", "-", data=json.dumps(release_values(values)))
    return raw, documents(raw)


def release_values(values):
    # Helm merges omitted keys back from chart defaults. Explicit null deletes
    # the former standalone MCP deployment/service instead of resurrecting it.
    result = deepcopy(values)
    if "noa-mcp" not in result["workloads"]:
        result["workloads"]["noa-mcp"] = None
    return result


def claim_demo_resources(cluster, objects):
    """Adopt only named resources of this demo; reject any other Helm owner."""
    for desired in objects:
        meta = desired["metadata"]
        namespace, name = meta["namespace"], meta["name"]
        if namespace not in (NAMESPACE, OPERATOR_NAMESPACE):
            raise ValueError("demo chart crossed namespace boundary")
        if namespace == OPERATOR_NAMESPACE and name != "demo-registry":
            raise ValueError("demo chart attempted to own operator resources")
        raw = cluster.kubectl("-n", namespace, "get", desired["kind"], name, "-o", "json", "--ignore-not-found")
        if not raw.strip():
            continue
        live = json.loads(raw)
        annotations = live["metadata"].get("annotations", {})
        owner = annotations.get("meta.helm.sh/release-name")
        if owner and (owner != RELEASE or annotations.get("meta.helm.sh/release-namespace") != NAMESPACE):
            raise ValueError("refusing to take a resource from another Helm release: " + name)
        label = live["metadata"].get("labels", {}).get("ioc.cisco.com/demo")
        if label and label != "noa-minikube":
            raise ValueError("refusing to take another demo's resource: " + name)
        patch = {"metadata": {"labels": {"app.kubernetes.io/managed-by": "Helm"}, "annotations": {
            "meta.helm.sh/release-name": RELEASE, "meta.helm.sh/release-namespace": NAMESPACE}}}
        if desired["kind"] == "PersistentVolumeClaim":
            patch["metadata"]["annotations"]["helm.sh/resource-policy"] = "keep"
        cluster.kubectl("-n", namespace, "patch", desired["kind"], name, "--type=merge", "--patch", json.dumps(patch))


def install(cluster, command, images=None, mas_id="", stack=True, activate=True):
    raw, objects = render(command, images, mas_id, stack=stack, activate=activate)
    # Validation precedes ownership metadata changes. There is no force, delete,
    # replace, uninstall or take-ownership over unrelated cluster objects.
    cluster.kubectl("apply", "--dry-run=server", "-f", "-", data=raw)
    claim_demo_resources(cluster, objects)
    from chart_values import values as demo_values
    values = demo_values(images, mas_id, stack=stack, activate=activate)
    with tempfile.TemporaryDirectory(prefix="ioc-noa-helm-") as temporary:
        path = Path(temporary) / "values.json"
        path.write_text(json.dumps(release_values(values)))
        command("helm", "upgrade", "--install", RELEASE, CHART, "--kube-context", cluster.context,
                "--namespace", NAMESPACE, "-f", path, "--timeout=5m", *upgrade_flags(command))


def install_istio(cluster, command):
    """Use official pinned charts; preserve shared CRDs from an existing mesh."""
    chart_base = f"https://istio-release.storage.googleapis.com/charts/base-{ISTIO_VERSION}.tgz"
    chart_pilot = f"https://istio-release.storage.googleapis.com/charts/istiod-{ISTIO_VERSION}.tgz"
    if not cluster.kubectl("get", "crd", "proxyconfigs.networking.istio.io", "-o", "name", "--ignore-not-found").strip():
        command("helm", "upgrade", "--install", "istio-base", chart_base, "--kube-context", cluster.context,
                "--namespace", "istio-system", "--create-namespace", "--set", "defaultRevision=noa", "--wait", "--timeout=5m", *upgrade_flags(command))
    values = {"revision": "noa", "autoscaleEnabled": False, "resources": {"requests": {"cpu": "100m", "memory": "256Mi"}},
              "meshConfig": {"extensionProviders": [{"name": "noa-otel", "opentelemetry": {
                  "service": f"otel-collector.{NAMESPACE}.svc.cluster.local", "port": 4317}}]},
              "global": {"proxy": {"resources": {"requests": {"cpu": "100m", "memory": "128Mi"}, "limits": {"cpu": "2", "memory": "1Gi"}}}}}
    with tempfile.TemporaryDirectory(prefix="ioc-noa-istio-") as temporary:
        path = Path(temporary) / "values.json"
        path.write_text(json.dumps(values))
        # These official templates are YAML; let kubectl convert each object to
        # JSON locally. The conversion is read-only and does not print Secrets.
        raw = command("helm", "template", "istio-noa", chart_pilot, "--namespace", "istio-system", "-f", path)
        converted = cluster.kubectl("create", "--dry-run=client", "--validate=false", "-f", "-", "-o", "json", data=raw)
        objects = json_stream(converted)
        for desired in objects:
            meta = desired["metadata"]
            namespace = meta.get("namespace")
            args = ["-n", namespace] if namespace else []
            live = cluster.kubectl(*args, "get", desired["kind"], meta["name"], "-o", "json", "--ignore-not-found")
            if not live.strip():
                continue
            live_meta = json.loads(live)["metadata"]
            annotations = live_meta.get("annotations", {})
            if annotations.get("meta.helm.sh/release-name") not in (None, "istio-noa"):
                raise ValueError("noa Istio object belongs to another Helm release")
            if annotations.get("meta.helm.sh/release-name") == "istio-noa":
                if (annotations.get("meta.helm.sh/release-namespace") != "istio-system" or
                        live_meta.get("labels", {}).get("app.kubernetes.io/managed-by") != "Helm"):
                    raise ValueError("noa Istio object has incompatible Helm ownership")
                # Official chart objects such as ServiceAccounts need not carry
                # istio.io/rev. Already-owned objects require no adoption patch.
                continue
            if live_meta.get("labels", {}).get("istio.io/rev") != "noa":
                raise ValueError("refusing to adopt a non-noa mesh resource: " + meta["name"])
            patch = {"metadata": {"labels": {"app.kubernetes.io/managed-by": "Helm"}, "annotations": {
                "meta.helm.sh/release-name": "istio-noa", "meta.helm.sh/release-namespace": "istio-system"}}}
            cluster.kubectl(*args, "patch", desired["kind"], meta["name"], "--type=merge", "--patch", json.dumps(patch))
        command("helm", "upgrade", "--install", "istio-noa", chart_pilot, "--kube-context", cluster.context,
                "--namespace", "istio-system", "--create-namespace", "-f", path, "--wait", "--timeout=5m", *upgrade_flags(command))
