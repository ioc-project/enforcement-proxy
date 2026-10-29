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


def render(command, images=None, mas_id="", registry=True, stack=True, activate=True, *, resolved=None):
    if resolved is None:
        from chart_values import values as demo_values
        resolved = release_values(demo_values(images, mas_id, registry, stack, activate=activate))
    raw = command("helm", "template", RELEASE, CHART, "--namespace", NAMESPACE,
                  "--values", "-", data=json.dumps(resolved))
    return raw, documents(raw)


def release_values(values):
    # Helm merges omitted keys back from chart defaults. Explicit null deletes
    # the former standalone MCP deployment/service instead of resurrecting it.
    result = deepcopy(values)
    if "noa-mcp" not in result["workloads"]:
        result["workloads"]["noa-mcp"] = None
    return result


def legacy_adoptions(cluster, objects):
    """Check the whole release before changing any resource ownership."""
    migrations = []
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
        metadata = live['metadata']
        annotations = metadata.get("annotations", {})
        owner = annotations.get("meta.helm.sh/release-name")
        owner_namespace = annotations.get('meta.helm.sh/release-namespace')
        if owner not in (None, RELEASE) or owner_namespace not in (None, NAMESPACE):
            raise ValueError("refusing to take a resource from another Helm release: " + name)
        labels = metadata.get('labels', {})
        label = labels.get("ioc.cisco.com/demo")
        if label and label != "noa-minikube":
            raise ValueError("refusing to take another demo's resource: " + name)
        manager = labels.get('app.kubernetes.io/managed-by')
        if owner == RELEASE and owner_namespace == NAMESPACE and manager == 'Helm':
            continue
        if label != 'noa-minikube' or manager not in (None, 'Helm'):
            raise ValueError('refusing a resource without this demo ownership: ' + name)
        if (metadata.get('name') != name or metadata.get('namespace') != namespace
                or not metadata.get('uid') or not metadata.get('resourceVersion')):
            raise ValueError('legacy demo resource lacks an observed identity: ' + name)
        patch = {"metadata": {'uid': metadata['uid'], 'resourceVersion': metadata['resourceVersion'],
                             "labels": {"app.kubernetes.io/managed-by": "Helm"}, "annotations": {
            "meta.helm.sh/release-name": RELEASE, "meta.helm.sh/release-namespace": NAMESPACE}}}
        if desired["kind"] == "PersistentVolumeClaim":
            patch["metadata"]["annotations"]["helm.sh/resource-policy"] = "keep"
        migrations.append((desired['kind'], namespace, name, patch))
    return migrations


def adopt_legacy_resources(cluster, migrations):
    # UID and resourceVersion prevent a concurrent replacement or ownership edit
    # from being relabelled based on an earlier observation.
    for kind, namespace, name, patch in migrations:
        cluster.kubectl('-n', namespace, 'patch', kind, name, '--type=merge', '--patch', json.dumps(patch))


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
    from chart_values import values as demo_values
    values = release_values(demo_values(images, mas_id, stack=stack, activate=activate))
    _, objects = render(command, resolved=values)
    migrations = legacy_adoptions(cluster, objects)
    retry_failed_initializers(cluster, objects)
    adopt_legacy_resources(cluster, migrations)
    # Helm owns update validation and three-way merging. A separate JSON merge
    # simulation drops operator-owned volumes while retaining its init containers.
    with tempfile.TemporaryDirectory(prefix="ioc-noa-helm-") as temporary:
        path = Path(temporary) / "values.json"
        path.write_text(json.dumps(values))
        command("helm", "upgrade", "--install", RELEASE, CHART, "--kube-context", cluster.context,
                "--namespace", NAMESPACE, "-f", path, "--timeout=5m", *upgrade_flags(command))


def install_istio(cluster, command):
    """Use official pinned charts; preserve shared CRDs from an existing mesh."""
    chart_base = f"https://istio-release.storage.googleapis.com/charts/base-{ISTIO_VERSION}.tgz"
    chart_pilot = f"https://istio-release.storage.googleapis.com/charts/istiod-{ISTIO_VERSION}.tgz"
    if not cluster.kubectl("get", "crd", "proxyconfigs.networking.istio.io", "-o", "name", "--ignore-not-found").strip():
        command("helm", "upgrade", "--install", "istio-base", chart_base, "--kube-context", cluster.context,
                "--namespace", "istio-system", "--create-namespace", "--set", "defaultRevision=noa", "--wait", "--timeout=5m", *upgrade_flags(command))
    import protected
    import settings
    local = protected.enabled(settings.environment())
    values = {"revision": "noa", "autoscaleEnabled": False, "resources": {"requests": {"cpu": "100m", "memory": "256Mi"}},
              "meshConfig": {"extensionProviders": [{"name": "noa-otel", "opentelemetry": {
                  "service": f"otel-collector.{NAMESPACE}.svc.cluster.local", "port": 4317}}]},
              "cni": {"enabled": local},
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

    if not local:
        return
    # CNI owns Pod redirection; application Pods never receive NET_ADMIN.
    command("helm", "upgrade", "--install", "istio-cni",
            f"https://istio-release.storage.googleapis.com/charts/cni-{ISTIO_VERSION}.tgz",
            "--kube-context", cluster.context, "--namespace", "istio-system",
            "--set", "cni.cniBinDir=/opt/cni/bin", "--set", "cni.cniConfDir=/etc/cni/net.d",
            "--wait", "--timeout=5m", *upgrade_flags(command))
