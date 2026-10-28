"""Helm lifecycle for the isolated demo; credentials remain outside release values."""
import json
import yaml
from copy import deepcopy
import tempfile
import re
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
    return [document for document in yaml.safe_load_all(raw) if document]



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


def validate_resources(cluster, objects):
    """Validate intended objects without relying on kubectl client-apply ownership."""
    for desired in objects:
        meta = desired['metadata']
        namespace, name = meta['namespace'], meta['name']
        live = cluster.kubectl('-n', namespace, 'get', desired['kind'], name,
                               '-o', 'name', '--ignore-not-found', '--request-timeout=10s')
        if live.strip():
            # JSON merge replaces declared arrays (notably container env) and
            # retains unspecified API defaults such as a bound PVC's volumeName.
            with tempfile.NamedTemporaryFile(mode='w', suffix='.json', prefix='ioc-noa-preflight-') as patch:
                json.dump(desired, patch)
                patch.flush()
                cluster.kubectl('-n', namespace, 'patch', desired['kind'], name, '--type=merge',
                                '--dry-run=server', '--patch-file', patch.name)
        else:
            cluster.kubectl('create', '--dry-run=server', '-f', '-', data=json.dumps(desired))


def retry_failed_initializers(cluster, objects):
    """An explicit deployment may retry its own terminal failed initialization Jobs."""
    for desired in objects:
        meta = desired['metadata']
        name, namespace = meta['name'], meta.get('namespace')
        if desired['kind'] != 'Job' or not re.fullmatch(r'(demo-postgres|oxp-(clickhouse|rabbitmq))-init-[a-f0-9]{10}', name):
            continue
        if namespace != NAMESPACE:
            raise ValueError('initialization Job crossed namespace boundary')
        raw = cluster.kubectl('-n', namespace, 'get', 'job', name, '-o', 'json', '--ignore-not-found', '--request-timeout=10s')
        if not raw.strip():
            continue
        live = json.loads(raw)
        if not any(c.get('type') == 'Failed' and c.get('status') == 'True'
                   for c in live.get('status', {}).get('conditions', [])):
            continue
        metadata = live['metadata']
        labels, annotations = metadata.get('labels', {}), metadata.get('annotations', {})
        owned = (metadata.get('name') == name and metadata.get('namespace') == namespace and
                 annotations.get('meta.helm.sh/release-name') == RELEASE and
                 annotations.get('meta.helm.sh/release-namespace') == NAMESPACE and
                 labels.get('ioc.cisco.com/demo') == 'noa-minikube' and
                 labels.get('app.kubernetes.io/managed-by') == 'Helm')
        if not owned or not metadata.get('uid') or not metadata.get('resourceVersion'):
            raise ValueError('refusing to retry a failed initialization Job without this demo release ownership: ' + name)
        # A replacement or changed Job must not be deleted after this observation.
        options = {'apiVersion': 'v1', 'kind': 'DeleteOptions', 'propagationPolicy': 'Foreground',
                   'preconditions': {'uid': metadata['uid'], 'resourceVersion': metadata['resourceVersion']}}
        cluster.kubectl('delete', '--raw', f'/apis/batch/v1/namespaces/{namespace}/jobs/{name}',
                        '-f', '-', '--request-timeout=15s', data=json.dumps(options))
        cluster.kubectl('-n', namespace, 'wait', '--for=delete', 'job/' + name, '--timeout=60s')


def install(cluster, command, images=None, mas_id="", stack=True, activate=True):
    _, objects = render(command, images, mas_id, stack=stack, activate=activate)
    # Validation precedes retry/ownership changes. Only selected, failed init
    # Jobs already owned by this release can be removed for an explicit retry.
    validate_resources(cluster, objects)
    retry_failed_initializers(cluster, objects)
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
