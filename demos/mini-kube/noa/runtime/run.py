#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Opt-in, isolated Minikube NOA demo. No writes to the Compose stack.

Uses published native NOA processes and demo-ce, with real CFN/SCOPE.
The controller generates native adapters from protected canonical identity input.
"""
import argparse
import base64
import contextlib
import hashlib
import json
import yaml
import os
import re
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
DEMO_ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(Path(__file__).resolve().parent))
sys.path.append(str(ROOT / "scripts/lib"))
import helm_deploy
import node_guard_transition
import settings
import cf_platform
import protected
import names
import native_images

ENV = settings.environment()
ADAPTER = ENV.get("DEMO_ADAPTER", "envoy")
IMAGE_MODE = settings.enforcement_selection(ENV)[0]
NAMESPACE = "ioc-noa-demo"
OPERATOR_NAMESPACE = "ioc-noa-operator"
WORKLOADS = ("noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent")
LOCAL_IMAGES = ("chat", "plugin", "operator", "wasm", "mcp-guard", "node-guard", "envoy-runtime")
def image_reference(value):
    if isinstance(value, str):
        return value
    return value["repository"] + ":" + (value.get("tag") or "latest")


IMAGE_SOURCES = settings.images(yaml.safe_load((DEMO_ROOT / "helm/values.yaml").read_text())["images"], ENV)
IMAGE_SOURCES.update(cf_platform.image_sources(ENV))
for key, legacy in (("node-guard", "NOA_K8S_NODE_GUARD_IMAGE"), ("envoy-runtime", "NOA_K8S_ENVOY_RUNTIME_IMAGE")):
    if ENV.get(legacy) and not ENV.get(settings.ENFORCEMENT_IMAGES[key]):
        IMAGE_SOURCES[key] = ENV[legacy]
if ADAPTER == "shadi":
    import shadi
    LOCAL_IMAGES = ("chat", "operator", "node-guard", *shadi.IMAGES)
    IMAGE_SOURCES["shadi-mas"] = ENV.get("NOA_K8S_IMAGE_SHADI_MAS") or shadi.IMAGES["shadi-mas"]
elif ADAPTER == "openshell":
    import openshell_runtime as openshell
    LOCAL_IMAGES = ("chat", "operator", "openshell-middleware", "openshell-mas")
    IMAGE_SOURCES["openshell-mas"] = ENV.get("NOA_K8S_IMAGE_OPENSHELL_MAS") or openshell.IMAGES["openshell-mas"]


def obj(kind, name, namespace=NAMESPACE, **values):
    return {"apiVersion": "v1", "kind": kind, "metadata": {"name": name, "namespace": namespace}, **values}


def infrastructure(images):
    return helm_deploy.render(command, images, registry=False)[1]



def command(*args, data=None, check=True):
    result = subprocess.run([str(arg) for arg in args], input=data, text=True, capture_output=True)
    if check and result.returncode:
        # Never print stdin: it may contain a Secret. Avoid logging pod contents.
        raise RuntimeError(f"command failed ({args[0]}): {result.stderr[-2000:]}")
    return result.stdout


class Cluster:
    def __init__(self, context):
        selected = ENV.get("NOA_K8S_PROFILE") or "ioc-istio-qualification"
        if (context != selected or (selected != "ioc-istio-qualification" and
                not re.fullmatch(r"ioc-noa-[a-z0-9][a-z0-9-]{0,39}", selected))):
            raise ValueError("select an isolated ioc-noa-* profile explicitly with NOA_K8S_PROFILE; the current context is never used")
        self.context = context

    def kubectl(self, *args, **kwargs):
        return command("kubectl", "--context", self.context, *args, **kwargs)

    def apply(self, objects):
        return self.kubectl("apply", "--server-side", "--field-manager=ioc-noa-demo", "-f", "-", data=json.dumps({"apiVersion": "v1", "kind": "List", "items": objects}))

    def wait(self, name, namespace=NAMESPACE):
        # A SHADi sender can enter kubelet's 300s restart backoff before its
        # downstream receiver becomes Ready. Keep waiting for actual readiness.
        timeout = 600 if ADAPTER == "shadi" and names.role(name, ENV) in ("noa", "noa-moderator", *WORKLOADS, "noa-mcp") else 240
        physical = names.deployment(name, ENV)
        self.kubectl("-n", namespace, "rollout", "status", "deployment/" + physical, f"--timeout={timeout}s")
        print("ready:", namespace + "/" + physical, flush=True)

    @contextlib.contextmanager
    def forward(self, service, port, namespace=NAMESPACE):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            local = sock.getsockname()[1]
        process = subprocess.Popen(["kubectl", "--context", self.context, "-n", namespace, "port-forward", "--address=127.0.0.1", "service/" + service, f"{local}:{port}"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            for _ in range(100):
                if process.poll() is not None:
                    raise RuntimeError("port-forward failed for " + service)
                try:
                    with socket.create_connection(("127.0.0.1", local), timeout=0.1):
                        break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("port-forward readiness expired")
            yield f"http://127.0.0.1:{local}"
        finally:
            process.terminate()
            process.wait(timeout=5)


def request(url, body=None, headers=None):
    req = urllib.request.Request(url, body, headers or {})
    try:
        response = urllib.request.urlopen(req, timeout=300)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        raw = response.read()
        try:
            value = json.loads(raw) if raw else {}
        except json.JSONDecodeError:
            value = {"text": raw.decode(errors="replace")}
        return response.status, value


def credentials(path=None):
    llm = settings.environment(path)
    if not all(llm.get(key) for key in ("AI_GATEWAY_BASE_URL", "AI_GATEWAY_API_KEY", "NOA_LLM_MODEL")):
        raise ValueError("set AI_GATEWAY_BASE_URL, AI_GATEWAY_API_KEY and NOA_LLM_MODEL in the native config/.env, NOA_K8S_LLM_ENV file or shell")
    password = secrets.token_urlsafe(24)
    neo = secrets.token_urlsafe(24)
    return {"db-user": "postgres", "db-password": password, "admin-password": secrets.token_urlsafe(24), "jwt-key": secrets.token_urlsafe(32),
            "ch-user": "demo", "ch-password": secrets.token_urlsafe(24), "neo4j-password": neo, "neo4j-auth": "neo4j/" + neo,
            "rabbitmq-user": "noa", "rabbitmq-password": secrets.token_urlsafe(24), "nextauth-secret": secrets.token_urlsafe(32),
            "llm-base": llm["AI_GATEWAY_BASE_URL"], "llm-key": llm["AI_GATEWAY_API_KEY"], "llm-model": llm["NOA_LLM_MODEL"]}


def registry(cluster):
    ns = OPERATOR_NAMESPACE
    cluster.apply([obj("Namespace", ns, namespace=ns)])
    cluster.apply([obj("Namespace", NAMESPACE, namespace=NAMESPACE)])
    # Never downgrade a full existing release to a registry-only release.
    if not cluster.kubectl("-n", ns, "get", "deployment", "demo-registry", "-o", "name", "--ignore-not-found").strip():
        helm_deploy.install(cluster, command, stack=False)
    cluster.wait("demo-registry", ns)


def build_binaries(directory):
    directory = directory.resolve()
    module_cache = Path(command("go", "env", "GOMODCACHE").strip())
    if not module_cache.is_dir():
        raise ValueError("Go module cache missing; run go mod download from backend first")
    directory.mkdir(parents=True, exist_ok=True)
    commands = "CGO_ENABLED=0 go build -trimpath -o /out/ioc-operator ./cmd/ioc-operator"
    if ADAPTER == "envoy":
        commands += "; go build -tags envoy -buildmode=c-shared -o /out/ioc_sidecar_core.so ./cmd/ioc-sidecar-core"
    elif ADAPTER == "shadi":
        commands += "; CGO_ENABLED=0 go build -trimpath -o /out/ioc-shadi-verifier ./cmd/ioc-shadi-verifier"
    elif ADAPTER == "openshell":
        commands += "; CGO_ENABLED=0 go build -trimpath -o /out/ioc-openshell-middleware ./cmd/ioc-openshell-middleware"
    print("Building current-checkout Linux artifacts (cached Go modules, no network)", flush=True)
    command("docker", "run", "--rm", "--network", "none",
        "--mount", f"type=bind,src={ROOT / 'backend'},dst=/src,readonly",
        "--mount", f"type=bind,src={module_cache},dst=/go/pkg/mod,readonly",
        "--mount", f"type=bind,src={directory},dst=/out",
        "--workdir", "/src", "--env", "GOTOOLCHAIN=local", "--env", "GOCACHE=/out/go-cache",
        "--env", "GOPROXY=off", "--env", "GOSUMDB=off", "golang:1.26.11-bookworm", "sh", "-ec",
        commands)
    print("Linux artifacts ready:", directory, flush=True)


CONTAINERD_REQUIRED = ("native NOA requires containerd for protected Pod identity; select a separate "
                       "ioc-noa-* profile with NOA_K8S_PROFILE; existing profiles are not migrated or deleted")


def require_containerd(cluster):
    if native_images.node_runtime(cluster) != 'containerd':
        raise ValueError(CONTAINERD_REQUIRED)


def cluster_up(cluster):
    # Inspect saved configuration even for stopped profiles. Starting a Docker
    # profile with a different runtime must never become an implicit migration.
    raw_profiles = command('minikube', 'profile', 'list', '--light', '-o', 'json', check=False)
    profiles = json.loads(raw_profiles) if raw_profiles.strip() else {}
    for profile in (profiles.get('valid') or []) + (profiles.get('invalid') or []):
        if profile.get('Name') == cluster.context:
            runtime = (profile.get('Config') or {}).get('KubernetesConfig', {}).get('ContainerRuntime')
            if runtime != 'containerd':
                raise ValueError(CONTAINERD_REQUIRED)
    raw = command("minikube", "status", "-p", cluster.context, "-o", "json", check=False)
    try:
        status = json.loads(raw)
    except (ValueError, TypeError):
        status = {}
    healthy = isinstance(status, dict) and all(status.get(key) == expected for key, expected in {
        "Host": "Running", "Kubelet": "Running", "APIServer": "Running", "Kubeconfig": "Configured"}.items())
    # Starting an already running Docker profile can restart containerd, Docker
    # and the control plane. Reuse it during a demo upgrade or adapter switch.
    if not healthy:
        extra = ("--container-runtime=containerd", "--kubernetes-version=v1.35.1")
        command("minikube", "start", "-p", cluster.context, "--keep-context", "--driver=docker", "--cpus=8", "--memory=10240", "--cni=calico", *extra)
    require_containerd(cluster)
    # minikube start keeps the old resource limits when a profile already exists.
    limits = json.loads(command("docker", "inspect", cluster.context, "--format", '{"memory":{{.HostConfig.Memory}},"cpus":{{.HostConfig.NanoCpus}}}'))
    update = ["docker", "update"]
    if 0 < limits["memory"] < 10 * 1024**3:
        update.extend(["--memory", "10g", "--memory-swap", "10g"])
    if 0 < limits["cpus"] < 8 * 10**9:
        update.extend(["--cpus", "8"])
    if len(update) > 2:
        command(*update, cluster.context)
    if ADAPTER == "envoy":
        helm_deploy.install_istio(cluster, command)
    if ADAPTER == "openshell":
        import openshell_runtime as openshell
        openshell.require_strict_runtime(cluster)
        openshell.install_agent_sandbox(cluster)
    print("Minikube ready:", cluster.context, "(active kubectl context preserved)", flush=True)


def require_network_policy(cluster):
    """Only the containerd/Calico profile is eligible for native admission."""
    require_containerd(cluster)
    raw = cluster.kubectl('-n', 'kube-system', 'get', 'daemonset/calico-node', '-o', 'json',
                          '--ignore-not-found', '--request-timeout=3s')
    if not raw.strip():
        raise ValueError('native adapters require the isolated Calico NetworkPolicy profile')
    daemon = json.loads(raw)
    status = daemon.get('status', {})
    desired = status.get('desiredNumberScheduled', 0)
    if (desired <= 0 or status.get('numberReady') != desired
            or status.get('observedGeneration', 0) < daemon.get('metadata', {}).get('generation', 1)):
        raise ValueError('Calico NetworkPolicy installation is not ready; native admission remains stopped')
    # Readiness identifies the installed substrate. The live qualification suite
    # separately establishes its actual deny/isolation behavior.


def build_apps():
    # The MAS and CE are published artifacts; only the NOA chat UI is built here.
    command("docker", "build", "-t", IMAGE_SOURCES["chat"], DEMO_ROOT / "ui")


def build_identity_binary(directory):
    """Extract only the pinned helper from the authoritative public build target."""
    image = command("docker", "build", "--quiet", "-f", ROOT / "deployments/docker/Dockerfile.ioc-operator",
                    "--target", "identity-build", ROOT).strip()
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", image):
        raise ValueError("identity build did not return an immutable image ID")
    container = command("docker", "create", "--entrypoint", "/bin/true", image).strip()
    if not re.fullmatch(r"[0-9a-f]{64}", container):
        raise ValueError("identity build extraction did not return a container ID")
    try:
        command("docker", "cp", container + ":/out/ioc-shadi-identity", directory / "ioc-shadi-identity")
    finally:
        command("docker", "rm", "--force", container)


def build_local(directory):
    if ADAPTER in ("envoy", "shadi"):
        command("docker", "build",
                "-f", ROOT / "deployments/docker/Dockerfile.ioc-node-guard",
                "-t", IMAGE_SOURCES["node-guard"], ROOT)
    if ADAPTER == "envoy":
        command("docker", "build", "-f", ROOT / "deployments/docker/Dockerfile.ioc-envoy-runtime",
                "-t", IMAGE_SOURCES["envoy-runtime"], ROOT)
    build_binaries(directory)
    build_identity_binary(directory)
    if ADAPTER == "shadi":
        command("docker", "build", "-f", ROOT / "deployments/docker/Dockerfile.ioc-shadi-host", "-t", IMAGE_SOURCES["shadi-host"], ROOT)
    if ADAPTER == "envoy":
        command("docker", "build", "-f", ROOT / "deployments/docker/Dockerfile.mcp-ingress-guard",
                "-t", IMAGE_SOURCES["mcp-guard"], ROOT)
    directory = directory.resolve()
    with tempfile.TemporaryDirectory(prefix="ioc-noa-binaries-") as temporary:
        binaries = {"envoy": ("ioc_sidecar_core.so", "ioc-operator", "ioc-shadi-identity"),
                    "shadi": ("ioc-operator", "ioc-shadi-identity", "ioc-shadi-verifier"),
                    "openshell": ("ioc-operator", "ioc-shadi-identity", "ioc-openshell-middleware")}[ADAPTER]
        for helper in ("install_openshell_cli.py", "openshell_tunnels.py"):
            shutil.copy2(ROOT / "scripts/runtime" / helper, Path(temporary) / helper)
        for name in binaries:
            shutil.copy2(directory / name, Path(temporary) / name)
        for target in {"envoy": ("plugin", "operator"), "shadi": ("operator", "shadi-verifier"),
                       "openshell": ("operator", "openshell-middleware")}[ADAPTER]:
            command("docker", "build", "-f", ROOT / "demos/mini-kube/noa/images/Dockerfile.artifacts", "--target", target, "-t", IMAGE_SOURCES[target], temporary)
    build_apps()
    if ADAPTER == "openshell":
        build_openshell_app()
    if ADAPTER == "envoy":
        command("docker", "build", "-f", ROOT / "deployments/docker/Dockerfile.traceparent-wasm", "-t", IMAGE_SOURCES["wasm"], ROOT)
    if ADAPTER == "shadi":
        import shadi
        for key, inputs in shadi.build_inputs(IMAGE_SOURCES["noa"]).items():
            if key in ("shadi-verifier", "shadi-host"):
                continue  # Packaged from the current Linux binary above.
            extra = ["--platform", "linux/amd64"] if key == "shadi-mas" else []
            command("docker", "build", *extra, *inputs["args"], "-f", inputs["dockerfile"], "-t", IMAGE_SOURCES[key], inputs["context"])


def build_openshell_app():
    selected_platform = ENV.get("DEMO_PLATFORM") or ENV.get("ENFORCEMENT_PLATFORM")
    platform = ("--platform", selected_platform) if selected_platform else ()
    command("docker", "build", *platform, "--target", "openshell",
            "--build-arg", "MAS_IMAGE=" + IMAGE_SOURCES["noa"], "-f",
            DEMO_ROOT / "application/Dockerfile", "-t", IMAGE_SOURCES["openshell-mas"], DEMO_ROOT / "application")


def enforcement_keys():
    if ADAPTER == "openshell":
        return ("operator", "openshell-middleware")
    shared = ("node-guard",)
    return shared + (("plugin", "wasm", "operator", "mcp-guard", "envoy-runtime") if ADAPTER == "envoy" else
                     ("operator", "shadi-verifier", "shadi-host", "slim-mcp-host"))


def deployment_image_keys():
    inactive = set(settings.ENFORCEMENT_IMAGES) - set(enforcement_keys())
    if ADAPTER == 'openshell':
        inactive.add('noa')  # Build input; native workload owners run openshell-mas.
    if not cf_platform.analysis_workers_enabled(ENV):
        inactive.update('scope-' + name for name in cf_platform.WORKERS)
    return set(IMAGE_SOURCES) - inactive


def prepare_images(directory, force=False):
    should_build = force or ENV.get("DEMO_BUILD", "true") == "true"
    if IMAGE_MODE == "pull":
        # Pull even with build=false. Stop before builds or cluster changes on failure.
        for key in enforcement_keys():
            command("docker", "pull", IMAGE_SOURCES[key])
        if should_build:
            build_apps()
            if ADAPTER == "openshell":
                build_openshell_app()
            if ADAPTER == "shadi":
                import shadi
                inputs = shadi.build_inputs(IMAGE_SOURCES["noa"])["shadi-mas"]
                command("docker", "build", "--platform", "linux/amd64", *inputs["args"], "-f", inputs["dockerfile"],
                        "-t", IMAGE_SOURCES["shadi-mas"], inputs["context"])
    elif should_build:
        for key in (*enforcement_keys(), "chat", *(("shadi-mas",) if ADAPTER == "shadi" else ("openshell-mas",) if ADAPTER == "openshell" else ())):
            if "@" in IMAGE_SOURCES[key]:
                raise ValueError("cannot build a digest-pinned image; use images=pull or build=false")
        build_local(directory)


def build(directory):
    prepare_images(directory, force=True)


def build_qualification_fixture(directory):
    """Pinned container toolchain; never add test executables to app build outputs."""
    cache = ENV.get('NOA_K8S_GO_MODULE_CACHE') or ENV.get('GOMODCACHE')
    module_cache = Path(cache) if cache else Path(ENV.get('GOPATH') or Path.home() / 'go') / 'pkg/mod'
    if not module_cache.is_dir():
        raise ValueError('isolated Envoy ABI qualification requires cached private Go modules; set NOA_K8S_GO_MODULE_CACHE')
    directory.mkdir(parents=True, exist_ok=True)
    command('docker', 'run', '--rm', '--network', 'none',
            '--mount', f'type=bind,src={ROOT / "backend"},dst=/src,readonly',
            '--mount', f'type=bind,src={module_cache},dst=/go/pkg/mod,readonly',
            '--mount', f'type=bind,src={directory.resolve()},dst=/out',
            '--workdir', '/src', '--env', 'GOTOOLCHAIN=local', '--env', 'GOCACHE=/out/go-cache',
            '--env', 'GOPROXY=off', '--env', 'GOSUMDB=off', 'golang:1.26.11-bookworm', 'sh', '-ec',
            'CGO_ENABLED=0 go build -trimpath -o /out/boundaryfixture ./tests/fixtures/boundaryfixture')


def prepare_qualification(directory):
    directory.mkdir(parents=True, exist_ok=True)
    container = command("docker", "create", IMAGE_SOURCES["plugin"]).strip()
    if not container:
        raise RuntimeError("cannot extract selected Envoy plugin for ABI qualification")
    try:
        command("docker", "cp", container + ":/ioc_sidecar_core.so", directory / "ioc_sidecar_core.so")
    finally:
        command("docker", "rm", container)
    # Qualification needs only the cached-module fixture, never a rebuild of a pulled filter.
    build_qualification_fixture(directory)


def up(cluster, directory, llm_env=None):
    names.prefix(ENV)
    resolve_identity(cluster)
    if ENV.get('DEMO_CONTENT_CONFIG'):
        raise ValueError('DEMO_CONTENT_CONFIG cannot override the native canonical identity policy')
    if ENV.get('ADAPTER_IDENTITY_CONFIG'):
        import identity
        identity.demo_config(env=ENV)
    else:
        require_fresh_installation(cluster)
    require_network_policy(cluster)
    directory = directory.resolve()
    local_images = LOCAL_IMAGES
    if ADAPTER == "openshell":
        import openshell_runtime as openshell
        openshell.require_strict_runtime(cluster)
        openshell.install_agent_sandbox(cluster)
    command("minikube", "image", "load", "-p", cluster.context, "registry:2")
    registry(cluster)
    images = dict(IMAGE_SOURCES)
    with cluster.forward("demo-registry", 5000, OPERATOR_NAMESPACE) as url:
        for name in local_images:
            images[name] = native_images.push_local(cluster, command, name, images[name], url)
        print("Loading CF/SCOPE infrastructure images into the demo profile", flush=True)
        for key in sorted(deployment_image_keys() - set(local_images)):
            image = images[key]
            # Use the same immutable, explicit-platform import for every adapter.
            # minikube image load silently skips cached foreign-architecture CF
            # artifacts on ARM64 containerd.
            metadata = command("docker", "image", "inspect", image, check=False)
            if not metadata.strip() or metadata.strip() == '[]':
                command("docker", "pull", image)
            images[key] = native_images.push_local(cluster, command, key, image, url)
    namespace = obj("Namespace", NAMESPACE, namespace=NAMESPACE)
    cluster.apply([namespace])
    existing = cluster.kubectl("-n", NAMESPACE, "get", "secret", "demo-credentials", "-o", "json", "--ignore-not-found")
    desired = credentials(llm_env)
    if existing.strip():
        import base64
        retained = json.loads(existing)["data"]
        desired.update({key: base64.b64decode(value).decode() for key, value in retained.items() if not key.startswith("llm-")})
    cluster.apply([obj("Secret", "demo-credentials", type="Opaque", stringData=desired)])
    worker = {key: ENV[key] for key in ("AI_GATEWAY_BASE_URL", "AI_GATEWAY_API_KEY", "OPENAI_API_KEY", "LLM_BASE_MODEL_URL_MCE", "LLM_MODEL_NAME", "MLFLOW_HOST", "MLFLOW_PORT", "RABBITMQ_URL") if ENV.get(key)}
    worker.setdefault("OPENAI_API_KEY", desired["llm-key"])
    worker.setdefault("AI_GATEWAY_API_KEY", desired["llm-key"])
    worker.setdefault("AI_GATEWAY_BASE_URL", desired["llm-base"])
    worker.setdefault("LLM_BASE_MODEL_URL_MCE", desired["llm-base"])
    worker.setdefault("LLM_MODEL_NAME", desired["llm-model"])
    cluster.apply([obj("Secret", "demo-worker-env", type="Opaque", stringData=worker)])
    state = cluster.kubectl("-n", NAMESPACE, "get", "configmap", "demo-state", "-o", "json", "--ignore-not-found")
    if ENV.get("ADAPTER_IDENTITY_CONFIG"):
        import identity
        mas_id = identity.config(env=ENV)["mas_id"]
    else:
        mas_id = json.loads(state)["data"]["mas-id"] if state.strip() else ""
    if ENV.get("ADAPTER_IDENTITY_CONFIG"):
        import identity
        prepare_adapter_transition(cluster, identity.demo_config(env=ENV))
    helm_deploy.install(cluster, command, images, mas_id, activate=False)
    print("demo Helm release installed", flush=True)
    configure(cluster, directory, images)


def artifact_checksum(output, filename):
    # minikube ssh may merge Docker platform diagnostics into stdout. Accept
    # exactly one sha256sum result for the requested artifact, never a warning.
    hashes = re.findall(r'(?m)^([a-f0-9]{64})  ' + re.escape(filename) + r'\r?$', output)
    if len(hashes) != 1:
        raise RuntimeError('artifact checksum output is missing or ambiguous')
    return hashes[0]


def valid_guard_authority(image, public):
    try:
        return bool(re.fullmatch(r"[^\s@]+@sha256:[a-f0-9]{64}", image)) and len(base64.b64decode(public, validate=True)) == 32
    except (ValueError, TypeError):
        return False


def node_guard_values(images):
    image, public = images['node-guard'], ENV.get('NOA_K8S_NODE_GUARD_PUBLIC_KEY', '')
    if not valid_guard_authority(image, public):
        raise ValueError('native contained adapters require an immutable node guard image and public signing key')
    secret, conflist = ENV.get('NOA_K8S_NODE_GUARD_SIGNING_SECRET', ''), ENV.get('NOA_K8S_NODE_GUARD_CONFLIST', '')
    if not secret or not conflist:
        raise ValueError('native node guard requires an existing signing Secret and exact CNI conflist')
    try:
        dns = json.loads(ENV.get('NOA_K8S_NODE_GUARD_DNS_IPS', '[]'))
        if not isinstance(dns, list) or not all(isinstance(ip, str) for ip in dns): raise ValueError()
    except (ValueError, TypeError):
        raise ValueError('NOA_K8S_NODE_GUARD_DNS_IPS must be a JSON IP array') from None
    transports = [images['envoy-runtime']] if ADAPTER == 'envoy' else [images['shadi-host'], images['slim-mcp-host'], images['shadi-verifier']]
    return {'enabled': True, 'image': image, 'signingSecret': secret, 'conflist': conflist, 'dnsIPs': dns,
            'transportImages': transports, 'installerImages': [image] + ([images['plugin'], images['wasm'], images['mcp-guard']] if ADAPTER == 'envoy' else [])}


def require_release_bundle(cluster, images):
    """Use existing digest qualification; startup cannot certify its own artifacts."""
    raw = cluster.kubectl('-n', OPERATOR_NAMESPACE, 'get', 'configmap/demo-release', '-o', 'json',
                          '--ignore-not-found', '--request-timeout=3s')
    try:
        bundle = json.loads(json.loads(raw)['data']['bundle.json'])
        if (not isinstance(bundle.get('id'), str) or not re.fullmatch(r'noa-qualified-v2-[a-f0-9]{20}', bundle['id'])
                or bundle.get('istioVersion') != helm_deploy.ISTIO_VERSION
                or bundle.get('envoyVersion') != '1.38.3-dev'
                or bundle.get('abiQualified') is not True or bundle.get('proxyImage') != images['envoy-runtime']
                or bundle.get('nodeGuardImage') != images['node-guard']
                or bundle.get('nodeGuardPublicKey') != ENV.get('NOA_K8S_NODE_GUARD_PUBLIC_KEY')
                or not valid_guard_authority(bundle.get('nodeGuardImage', ''), bundle.get('nodeGuardPublicKey', ''))
                or bundle.get('goImage') != images['plugin'] or bundle.get('wasmImage') != images['wasm']
                or not re.fullmatch(r'[^\s]+@sha256:[a-f0-9]{64}', bundle.get('goImage', ''))
                or not re.fullmatch(r'[^\s]+@sha256:[a-f0-9]{64}', bundle.get('wasmImage', ''))
                or not re.fullmatch(r'[a-f0-9]{64}', bundle.get('wasmSHA256', ''))):
            raise ValueError()
    except (ValueError, TypeError, KeyError):
        raise ValueError('Envoy requires measured qualification matching the exact loaded native digests') from None
    return bundle


def ensure_release_bundle(cluster, images):
    try:
        return require_release_bundle(cluster, images)
    except ValueError:
        qualify_release(cluster, images)
        return require_release_bundle(cluster, images)


def qualify_release(cluster, images=None):
    """Isolated ABI test phase, separate from enrollment and application builds."""
    images = attached_images(cluster) if images is None else images
    guard_image,guard_public=images['node-guard'],ENV.get('NOA_K8S_NODE_GUARD_PUBLIC_KEY','')
    if not valid_guard_authority(guard_image,guard_public):
        raise ValueError('qualification requires the explicit node guard authority and derivative proxy image; ABI-only evidence is insufficient')
    proxy_image, proxy_platform = native_images.qualification_source(
        cluster, command, IMAGE_SOURCES['envoy-runtime'], images['envoy-runtime'], OPERATOR_NAMESPACE)
    directory = Path(ENV.get('NOA_K8S_LINUX_DIR') or ROOT / 'integration-results/noa-mini-kube-build') / 'qualification'
    prepare_qualification(directory)
    print(command(sys.executable, ROOT / 'scripts/integration/boundary_envoy_e2e.py',
                  '--plugin', directory / 'ioc_sidecar_core.so', '--fixture-binary', directory / 'boundaryfixture',
                  '--envoy-image', proxy_image, '--envoy-platform', proxy_platform), flush=True)
    for name in ('plugin', 'wasm'):
        if not re.fullmatch(r'[^\s]+@sha256:[a-f0-9]{64}', images.get(name, '')):
            raise ValueError('explicit qualification requires the exact loaded immutable native artifacts')
    actual = artifact_checksum(native_images.checksum(cluster, command, images['plugin'], '/ioc_sidecar_core.so'), '/ioc_sidecar_core.so')
    if actual != hashlib.sha256((directory / 'ioc_sidecar_core.so').read_bytes()).hexdigest():
        raise ValueError('loaded filter differs from the explicitly measured ABI artifact')
    wasm = artifact_checksum(native_images.checksum(cluster, command, images['wasm'], '/ioc_traceparent.wasm'), '/ioc_traceparent.wasm')
    measured = json.dumps({'proxy': images['envoy-runtime'], 'go': images['plugin'], 'wasm': images['wasm'], 'filterSHA256': actual, 'wasmSHA256': wasm}, sort_keys=True)
    bundle = {'id': 'noa-qualified-v2-' + hashlib.sha256(measured.encode()).hexdigest()[:20], 'istioVersion': helm_deploy.ISTIO_VERSION, 'envoyVersion': '1.38.3-dev',
              'proxyImage': images['envoy-runtime'], 'goImage': images['plugin'], 'wasmImage': images['wasm'],
              'wasmSHA256': wasm, 'abiQualified': True, 'nodeGuardImage':guard_image, 'nodeGuardPublicKey':guard_public}
    cluster.apply([obj('ConfigMap', 'demo-release', namespace=OPERATOR_NAMESPACE, data={'bundle.json': json.dumps(bundle)})])


def configure(cluster, directory, images=None):
    if images is None:
        images = dict(IMAGE_SOURCES)
        with cluster.forward("demo-registry", 5000, OPERATOR_NAMESPACE) as url:
            for name in LOCAL_IMAGES:
                digest = command("crane", "digest", "--insecure", url.removeprefix("http://") + "/" + name + ":demo").strip()
                images[name] = "localhost:5000/" + name + "@" + digest
    for name in ("ioc-scale-db", "clickhouse-server", "neo4j", "redis"):
        cluster.wait(name)
    # Helm-owned Jobs create databases and repair the existing OTLP schema.
    # Init containers gate dependent processes on those explicit prerequisites.
    cf_platform.initialize(cluster, infrastructure(images))
    for name in ("ioc-scale-cf-mgmt-svc", "ioc-scale-cfn-svc", "ioc-analytics-api", "event-exporter", "otel-collector"):
        cluster.wait(name)
    # Persist only public run metadata; credential material stays in Kubernetes.
    if ADAPTER == 'envoy':
        ensure_release_bundle(cluster, images)
    if ENV.get("DEMO_BOOTSTRAP", "yes") == "no":
        import onboarding
        onboarding.bind(cluster, NAMESPACE)
        print("Platform ready (bootstrap=no). Supply ADAPTER_IDENTITY_CONFIG with canonical MAS/member IDs, then action=attach.", flush=True)
    else:
        adopt(cluster, images)


def refresh(cluster):
    import identity
    identity.config(env=ENV)
    images = dict(IMAGE_SOURCES)
    # The release catalogue includes helpers used only by init containers. They
    # cannot be recovered from the first application image of each Deployment.
    catalogue = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "configmap", "demo-images", "-o", "json"))
    images.update(catalogue["data"])
    sources = dict(images)
    live = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "deployments", "-o", "json"))["items"]
    desired = infrastructure(images)
    for item in live:
        original = next((obj for obj in desired if obj["kind"] == "Deployment" and obj["metadata"]["name"] == item["metadata"]["name"]), None)
        if original is None:
            if item["metadata"].get("labels", {}).get("ioc.cisco.com/binding"):
                continue
            raise ValueError("unowned workload is outside the declared demo release: " + item["metadata"]["name"])
        old_image = original["spec"]["template"]["spec"]["containers"][0]["image"]
        key = next(key for key, value in sources.items() if value == old_image)
        images[key] = item["spec"]["template"]["spec"]["containers"][0]["image"]
    for name in ("ioc-scale-db", "clickhouse-server", "neo4j"):
        # The API-server owns defaulted rollingUpdate fields; an explicit
        # targeted merge patch removes them before the SSA manifest update.
        cluster.kubectl("-n", NAMESPACE, "patch", "deployment/" + names.deployment(name), "--type=merge", "--patch", json.dumps({"spec": {"strategy": {"type": "Recreate", "rollingUpdate": None}}}))
    state = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "configmap", "demo-state", "-o", "json"))
    activate(cluster, images, identity.config(env=ENV)["mas_id"])


def provisioning_output(cluster):
    configured = ENV.get("DEMO_IDENTITY_DIRECTORY")
    if configured:
        result = Path(configured)
        if not result.is_absolute():
            raise ValueError("DEMO_IDENTITY_DIRECTORY must be absolute")
        return result
    return DEMO_ROOT / ".local" / "provisioning" / cluster.context


def select_artifacts(directory):
    """Use generated canonical identity bytes; policy is derived from those IDs."""
    value = str((Path(directory) / 'identities.json').resolve())
    ENV['ADAPTER_IDENTITY_CONFIG'] = value
    os.environ['ADAPTER_IDENTITY_CONFIG'] = value


def selection_file(cluster):
    return DEMO_ROOT / '.local' / 'selections' / (cluster.context + '.json')


def resolve_identity(cluster):
    """Read selection only for identity-dependent actions; never publish on reads."""
    if ENV.get('ADAPTER_IDENTITY_CONFIG'):
        return True
    selected = selection_file(cluster)
    if selected.exists():
        try:
            value = json.loads(selected.read_text())
            expected = {'version': 2, 'context': cluster.context, 'namespace': NAMESPACE}
            if (not isinstance(value, dict) or set(value) != {*expected, 'identityFile'}
                    or any(value.get(key) != item for key, item in expected.items())
                    or not isinstance(value['identityFile'], str) or not Path(value['identityFile']).is_absolute()):
                raise ValueError()
        except (OSError, ValueError, TypeError):
            raise ValueError('saved canonical identity selection is invalid; provide the complete owner artifact explicitly') from None
        ENV['ADAPTER_IDENTITY_CONFIG'] = value['identityFile']
        os.environ['ADAPTER_IDENTITY_CONFIG'] = value['identityFile']
        return True
    return False


def require_fresh_installation(cluster):
    """Allow fresh provisioning or resume this exact, receipt-backed installation."""
    raw = cluster.kubectl('-n', OPERATOR_NAMESPACE, 'get', 'configmap/noa-identities',
                          '-o', 'json', '--ignore-not-found', '--request-timeout=3s')
    if not raw.strip():
        return False
    import identity
    import onboarding
    output = provisioning_output(cluster)
    try:
        live = json.loads(raw)
        metadata = live['metadata']
        annotations, labels = metadata.get('annotations', {}), metadata.get('labels', {})
        if (metadata.get('name') != 'noa-identities' or metadata.get('namespace') != OPERATOR_NAMESPACE
                or labels.get('app.kubernetes.io/managed-by') != 'Helm'
                or labels.get('ioc.cisco.com/identity-config') != 'true'
                or annotations.get('meta.helm.sh/release-name') != 'noa'
                or annotations.get('meta.helm.sh/release-namespace') != OPERATOR_NAMESPACE):
            raise ValueError()
        supplied = onboarding.provisioner.validate_local_artifacts(
            onboarding.config(), NAMESPACE, output,
            cfn_name=ENV.get('CFN_NAME') or 'noa-minikube', adapter=ADAPTER,
            ce_template_path=DEMO_ROOT / 'helm/files' / ('provision-policy.json'),
            management_origin='kubernetes:' + cluster.context + '/namespace:' + NAMESPACE + '/service:ioc-scale-cf-mgmt-svc:9000')
        owner = {'ADAPTER_IDENTITY_CONFIG': str((output / 'identities.json').resolve()),
                 'DEMO_ADAPTER': ADAPTER, 'DEMO_CONTAINER_PREFIX': names.prefix(ENV)}
        if identity.demo_config(env=owner) != supplied:
            raise ValueError()
        expected = {'namespace': NAMESPACE, 'adapter': ADAPTER}
        data = live['data']
        if (set(data) != {*expected, 'identity.yaml'}
                or any(data.get(key) != value for key, value in expected.items())
                or yaml.load(data['identity.yaml'], Loader=identity._IdentityLoader) != identity.projection(supplied, ADAPTER, ENV)):
            raise ValueError()
    except (OSError, ValueError, KeyError, TypeError, AttributeError, yaml.YAMLError,
            onboarding.provisioner.ProvisioningError):
        raise ValueError('existing canonical installation requires its complete owner identity artifact; refusing unrelated provisioning') from None
    # This is process-local recovery, not a committed owner selection. The
    # successful activation path remains the only publisher of that selection.
    select_artifacts(output)
    return True


def remember_identity(cluster):
    """Publish the exact owner artifact only after a successful activation."""
    import identity
    identity.config(env=ENV)
    import onboarding
    value = {'version': 2, 'context': cluster.context, 'namespace': NAMESPACE,
             'identityFile': str(Path(ENV['ADAPTER_IDENTITY_CONFIG']).resolve())}
    target = selection_file(cluster)
    target.parent.mkdir(parents=True, exist_ok=True)
    onboarding.provisioner._atomic_write(target, (json.dumps(value, sort_keys=True) + '\n').encode())


def transition_file(cluster):
    return DEMO_ROOT / '.local' / 'transitions' / (cluster.context + '.json')


def prepare_adapter_transition(cluster, supplied):
    from adapter_transition import prepare
    return prepare(cluster, supplied, ADAPTER, transition_file(cluster))


def complete_adapter_transition(cluster, supplied):
    from adapter_transition import complete
    complete(cluster, supplied, ADAPTER, transition_file(cluster))


def adopt(cluster, images=None):
    if ENV.get('DEMO_CONTENT_CONFIG'):
        raise ValueError('DEMO_CONTENT_CONFIG cannot override the native canonical identity policy')
    if images is None:
        images = attached_images(cluster)
    import identity
    import onboarding
    resolve_identity(cluster)
    if not ENV.get("ADAPTER_IDENTITY_CONFIG") and not require_fresh_installation(cluster):
        output = provisioning_output(cluster)
        onboarding.prepare(cluster, NAMESPACE, output, ADAPTER, ENV)
        select_artifacts(output)
    supplied = identity.demo_config(env=ENV)
    prepare_adapter_transition(cluster, supplied)
    # Register the real CE with the exact canonical policy before association.
    helm_deploy.install(cluster, command, images, supplied["mas_id"], activate=False, ce_active=True)
    # SCOPE initializes its PostgreSQL connector lazily. Its real owner-scoped
    # findings probe must finish before CF can call the CE's bounded query.
    cluster.wait("ioc-analytics-api")
    cluster.wait("ioc-scale-cf-demo-ce")
    if ENV.get("DEMO_BOOTSTRAP", "yes") != "no":
        onboarding.associate(cluster, NAMESPACE, supplied["mas_id"], ENV)
    activate(cluster, images, supplied["mas_id"])


def activate(cluster, images, mas_id):
    import identity
    supplied=identity.demo_config(mas_id,ENV)
    required = {"envoy": ("operator", "mcp-guard"), "shadi": ("operator", "shadi-host", "slim-mcp-host", "shadi-verifier"),
                "openshell": ("operator", "openshell-middleware", "openshell-mas")}[ADAPTER]
    for name in required:
        if not re.fullmatch(r"[^\s]+@sha256:[a-f0-9]{64}", images.get(name, "")):
            raise ValueError("native adapter activation requires an immutable qualified image: " + name)
    require_network_policy(cluster)
    if prepare_adapter_transition(cluster, supplied):
        # A direct refresh also needs new stopped native templates before the
        # operator can stage its target integration. Old Pods are already gone.
        helm_deploy.install(cluster, command, images, mas_id, activate=False, ce_active=True)
    if not ENV.get("AI_GATEWAY_BASE_URL"):
        import base64
        secret = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "secret", "demo-credentials", "-o", "json"))
        os.environ["AI_GATEWAY_BASE_URL"] = base64.b64decode(secret["data"]["llm-base"]).decode()
    import identity
    declaration = identity.entry(mas_id, ENV, adapter=ADAPTER)
    operator_tag = images["operator"].split("@sha256:")[1][:16]
    operator_values = {"enabled": True, "installationID": "noa-minikube",
        "crd": {"create": helm_deploy.operator_crd_create(cluster)},
        "image": {"repository": "localhost:5000/operator", "tag": operator_tag, "pullPolicy": "IfNotPresent"},
        "workloadNamespaces": [NAMESPACE], "release": {"bundleConfigMap": "demo-release"},
        "istio": {"telemetryProvider": "noa-otel"}, "development": {"allowInsecure": True},
        "runtime": settings.runtime(ENV, ADAPTER),
        "identities": {"noa-identities": declaration}}
    if ADAPTER == "envoy":
        operator_values["runtime"]["MCP_GUARD_IMAGE"] = images["mcp-guard"]
    if ADAPTER == "shadi":
        operator_values["runtime"].update(SHADI_HOST_IMAGE=images["shadi-host"], SHADI_MCP_HOST_IMAGE=images["slim-mcp-host"], SHADI_VERIFIER_IMAGE=images["shadi-verifier"])
    values = {"fullnameOverride": names.prefix(ENV) + "-enforcement", "operator": operator_values}
    if ADAPTER in ('envoy','shadi'):
        values['nodeGuard']=node_guard_values(images)
        operator_values['runtime'].update(IOC_NODE_GUARD_IMAGE=values['nodeGuard']['image'], IOC_NODE_GUARD_PUBLIC_KEY=ENV['NOA_K8S_NODE_GUARD_PUBLIC_KEY'])
    if ADAPTER == "openshell":
        import openshell_runtime as openshell
        openshell.require_strict_runtime(cluster)
        node_guard_transition.retire(cluster, command, NAMESPACE, OPERATOR_NAMESPACE, "noa")
        openshell.install_agent_sandbox(cluster)
        openshell.qualify_cni(cluster, images["operator"])
        operator_values["runtime"].update(OPENSHELL_CLIENT_IMAGE=images["operator"],
            OPENSHELL_MIDDLEWARE_IMAGE=images["openshell-middleware"])
        operator_values["release"]["bundleConfigMap"] = ""
        operator_values["istio"]["telemetryProvider"] = ""
        values["openshell"] = {"enabled": True, "cniQualified": True, "agentSandboxInstalled": True}
    native_images.tag(cluster, command, images["operator"], "localhost:5000/operator:" + operator_tag)
    with tempfile.TemporaryDirectory(prefix="ioc-noa-values-") as temp:
        file = Path(temp) / "values.json"
        file.write_text(json.dumps(values))
        chart = ROOT / "deployments/helm/ioc-enforcement-proxy"
        command("helm", "lint", chart, "-f", file)
        rendered = command("helm", "template", "noa", chart, "--namespace", OPERATOR_NAMESPACE, "-f", file, "--include-crds")
        cluster.kubectl("apply", "--dry-run=server", "-f", "-", data=rendered)
        command("helm", "upgrade", "--install", "noa", chart, "--kube-context", cluster.context, "--namespace", OPERATOR_NAMESPACE, "-f", file, *helm_deploy.upgrade_flags(command))
    cluster.wait(names.deployment("operator", ENV), OPERATOR_NAMESPACE)
    if ADAPTER != "openshell":
        wait_prepared_config(cluster,supplied)
    elif supplied["workloads"]:
        # The five source Deployments remain stopped. Release routing helpers
        # only after the controller admits the actual native sandbox generation.
        wait_runtime_grants(cluster, supplied)
    else:
        import openshell_runtime as openshell
        openshell.down(cluster, supplied, ENV)
    helm_deploy.install(cluster, command, images, mas_id,activate=bool(supplied["workloads"]))
    if not supplied["workloads"]:
        remember_identity(cluster)
        print("Canonical bindings retired; application data retained.",flush=True)
        return
    if ADAPTER == "openshell":
        cluster.wait("noa")
    else:
        for item in identity.config(mas_id, ENV)['workloads']:
            cluster.wait(item['workload_ref'].split('/Deployment:', 1)[1])
    cluster.wait("noa-ui")
    if ADAPTER == "envoy":
        wait_proxies(cluster)
    wait_runtime_grants(cluster, supplied)
    complete_adapter_transition(cluster, supplied)
    remember_identity(cluster)
    print("Canonical MAS bindings prepared:", mas_id,
          "(inspect coverage; HTTP ingress and opaque HTTPS remain unmediated)", flush=True)


def wait_runtime_grants(cluster, supplied):
    """Commit an owner selection only after current participants have fresh grants."""
    from activation import grants_ready, local_projections_ready
    deadline = time.monotonic() + 240
    while time.monotonic() < deadline:
        source = json.loads(cluster.kubectl('-n', OPERATOR_NAMESPACE, 'get',
                                           'configmap/noa-identities', '-o', 'json'))
        snapshot = json.loads(cluster.kubectl('-n', NAMESPACE, 'get',
                                             'mediationbindings,pods,replicasets,deployments,configmaps',
                                             '-o', 'json'))
        if grants_ready(source, snapshot['items'], supplied, ADAPTER):
            if ADAPTER != 'envoy' or local_projections_ready(
                    snapshot['items'], supplied,
                    lambda pod: cluster.kubectl('-n', NAMESPACE, 'exec', pod,
                        '-c', 'istio-proxy', '--request-timeout=5s', '--',
                        'cat', '/etc/sidecar/profile/local-workload.json')):
                return
        time.sleep(2)
    raise RuntimeError('current identity-bound runtime grants or local projections did not activate; owner selection not committed')


def wait_prepared_config(cluster,supplied):
    """Stage every protected template while applications remain stopped."""
    expected={item['workload_ref'].split('/Deployment:',1)[1]:item for item in supplied['workloads']}
    deadline=time.monotonic()+180
    while time.monotonic()<deadline:
        source=json.loads(cluster.kubectl('-n',OPERATOR_NAMESPACE,'get','configmap/noa-identities','-o','json'))
        bindings=json.loads(cluster.kubectl('-n',NAMESPACE,'get','mediationbindings','-o','json'))['items']
        selected=[b for b in bindings if b['metadata'].get('annotations',{}).get('ioc.cisco.com/identity-source')=='noa-identities'
                  and b['spec'].get('masUID')==source['metadata']['uid']]
        if not expected:
            if all(b.get('status',{}).get('runtimeGate',{}).get('revoked') for b in selected):
                return
        else:
            prepared={b['spec']['workloadName'] for b in selected if any(c['type']=='DeploymentPatched' and c['status']=='True'
                and c.get('observedGeneration')==b['metadata']['generation'] for c in b.get('status',{}).get('conditions',[]))}
            staged=bool(prepared) if ADAPTER=='shadi' else expected.keys()<=prepared
            if staged:
                for name,member in expected.items():
                    deployment=json.loads(cluster.kubectl('-n',NAMESPACE,'get','deployment/'+names.deployment(name),'-o','json'))
                    apps=[c for c in deployment['spec']['template']['spec']['containers'] if c['name']=='app']
                    identity_values={'MAS_ID':supplied['mas_id'],'WORKSPACE':'default'}
                    key='agent_id' if member['kind']=='agent' else 'mcp_server_id'
                    identity_values['AGENT_ID' if member['kind']=='agent' else 'MCP_SERVER_ID']=member[key]
                    if len(apps)!=1 or any([e.get('value') for e in apps[0].get('env',[]) if e['name']==key]!=[value]
                                         for key,value in identity_values.items()):
                        staged=False
                        break
                if staged:
                    return
        time.sleep(1)
    raise RuntimeError('canonical workload templates did not stage; inspect identity/binding conditions before starting applications')


def wait_proxies(cluster):
    # The controller qualifies each admitted Pod and its protected activation
    # reference. ProxyReady records native artifact/filter observations.
    for _ in range(120):
        bindings = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "mediationbindings", "-o", "json"))["items"]
        bindings = [b for b in bindings if not (b["metadata"].get("annotations", {}).get("ioc.cisco.com/openshell-source") == "true"
                    and b.get("status", {}).get("phase") == "Retired"
                    and b.get("status", {}).get("runtimeGate", {}).get("revoked") is True)]
        expected = {names.deployment(role, ENV) for role in protected.WORKLOADS}
        if len(bindings) == len(expected) and {b["spec"]["workloadName"] for b in bindings} == expected:
            if all(all(any(c["type"] == kind and c["status"] == "True"
                           and c.get("observedGeneration") == b["metadata"]["generation"]
                           for c in b.get("status", {}).get("conditions", []))
                       for kind in ("DeploymentPatched", "ProxyReady")) for b in bindings):
                return bindings
        time.sleep(2)
    raise AssertionError("current injected filter bindings did not become ProxyReady; no requests sent")


def verify(cluster):
    import identity
    sys.path.insert(0, str(DEMO_ROOT))
    if ADAPTER == "openshell":
        wait_runtime_grants(cluster, identity.demo_config(env=ENV))
        from verification.openshell import verify as verify_openshell
        return verify_openshell(cluster, ROOT, NAMESPACE, request, ENV)
    if ADAPTER == "shadi":
        wait_runtime_grants(cluster, identity.demo_config(env=ENV))
        from verification.shadi import verify as verify_shadi
        verify_shadi(cluster, ROOT, NAMESPACE, request)
        from verification.mcp_shadi import verify as verify_mcp
        result = verify_mcp(cluster, ROOT, NAMESPACE, request)
        receipt_url = ENV.get("NOA_SHADI_PROVIDER_RECEIPT_URL")
        if receipt_url:
            from verification.provider_substitution import verify as verify_substitution
            return verify_substitution(cluster, ROOT, NAMESPACE, request, receipt_url)
        return result
    from verification.verify import verify as verify_noa
    options = {"binding_workloads": protected.WORKLOADS} if protected.enabled(ENV) else {}
    options["runtime_ready"] = lambda: wait_runtime_grants(cluster, identity.demo_config(env=ENV))
    verify_noa(cluster, ROOT, NAMESPACE, WORKLOADS, wait_proxies, request, **options)


def serve(cluster):
    # Keep platform forwards alive during manual onboarding; NOA UI starts after attach.
    ports = (("noa-ui", int(ENV.get("NOA_UI_PORT", 18090)), 80),
             ("ioc-scale-cf-mgmt-svc", int(ENV.get("MGMT_PORT", 9000)), 9000),
             ("ioc-scale-cf-mgmt-plane-ui", int(ENV.get("CF_UI_PORT", 9001)), 9001))
    processes = {}
    try:
        while True:
            for service, local, remote in ports:
                process = processes.get(service)
                if process and process.poll() is None:
                    continue
                raw = cluster.kubectl("-n", NAMESPACE, "get", "endpoints", service, "-o", "json", "--ignore-not-found")
                if not raw.strip() or not any(part.get("addresses") for part in json.loads(raw).get("subsets", [])):
                    continue
                processes[service] = subprocess.Popen(["kubectl", "--context", cluster.context, "-n", NAMESPACE, "port-forward", "--address=127.0.0.1", "service/" + service, f"{local}:{remote}"])
                print(service + ": http://127.0.0.1:" + str(local), flush=True)
            time.sleep(5)
    finally:
        for process in processes.values():
            if process.poll() is None:
                process.terminate()
            process.wait(timeout=5)


def attached_images(cluster):
    return json.loads(cluster.kubectl("-n", NAMESPACE, "get", "configmap", "demo-images", "-o", "json"))["data"]


def workload_names(cluster):
    objects = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "deployments", "-l", "ioc.cisco.com/demo=noa-minikube", "-o", "json"))["items"]
    return [o["metadata"]["name"] for o in objects if names.role(o["metadata"]["name"], ENV).startswith("noa")]


def lifecycle(cluster, action):
    if action == "register-ce":
        cluster.kubectl("-n", NAMESPACE, "scale", "deployment/" + names.deployment("ioc-scale-cf-demo-ce"), "--replicas=1")
        cluster.wait("ioc-scale-cf-demo-ce")
        print("CE registered. Associate it with the MAS in CFN UI, then action=attach with ADAPTER_IDENTITY_CONFIG.")
    elif action == "attach":
        import identity
        supplied=identity.config(env=ENV)
        adopt(cluster, attached_images(cluster))
    elif action == "down":
        from adapter_transition import _source
        source = _source(cluster)
        if source and source["data"].get("adapter") != ADAPTER:
            actual = source["data"].get("adapter")
            raise ValueError(f"down adapter={ADAPTER} differs from the protected source; select adapter={actual}")
        if ADAPTER == "openshell":
            import openshell_runtime as openshell
            import identity
            resolve_identity(cluster)
            openshell.down(cluster, identity.demo_config(env=ENV), ENV)
        for name in workload_names(cluster):
            cluster.kubectl("-n", NAMESPACE, "scale", "deployment/" + names.deployment(name), "--replicas=0")
        print("NOA workload stopped; shared platform, audit records and PVCs retained.")
    elif action in ("cf-stop", "cf-start"):
        cluster.kubectl("-n", NAMESPACE, "scale", "deployment/" + names.deployment("ioc-scale-cfn-svc"), "--replicas=" + ("0" if action == "cf-stop" else "1"))
        if action == "cf-start":
            cluster.wait("ioc-scale-cfn-svc")
    elif action == "reset":
        print("Audit records are owned by CFN; use its administrative lifecycle.")
    elif action == "execution-containers":
        if ADAPTER == "openshell":
            import openshell_runtime as openshell
            _, pods = openshell.physical_pods(cluster)
            print("\n".join("pod/" + pod["metadata"]["name"] for pod in pods))
            return
        pods = json.loads(cluster.kubectl("-n", NAMESPACE, "get", "pods", "-l", "ioc.cisco.com/demo=noa-minikube", "-o", "json"))["items"]
        roles = {"noa", "noa-moderator", "noa-mcp", *WORKLOADS}
        print("\n".join("pod/" + pod["metadata"]["name"] for pod in pods if pod["metadata"].get("labels", {}).get("app") in roles))
    elif action == "images":
        for key, image in sorted(IMAGE_SOURCES.items()):
            print(key + "\t" + image)
    elif action == "test":
        if ADAPTER == 'envoy':
            qualify_release(cluster)
        demo = DEMO_ROOT
        print(command("docker", "build", "--pull", "--platform", "linux/amd64", "--target", "test-" + ADAPTER, "--build-arg", "MAS_IMAGE=" + IMAGE_SOURCES["noa"], "-f", demo / "application/Dockerfile", demo / "application"))
        print(command("docker", "build", "--target", "test", "-t", "ioc-noa-demo-ui:test", demo / "ui"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("build", "prepare", "cluster-up", "up", "refresh", "configure", "adopt", "status", "logs", "template", "verify", "serve", "doctor", "images", "register-ce", "attach", "down", "cf-stop", "cf-start", "reset", "execution-containers", "test", "mcp-verify", "response-verify"))
    parser.add_argument("--context", default=ENV.get("NOA_K8S_PROFILE") or "ioc-istio-qualification")
    parser.add_argument("--linux-dir", type=Path)
    parser.add_argument("--llm-env", type=Path)
    args = parser.parse_args()
    names.prefix(ENV)
    cluster = Cluster(args.context)
    if args.action in ('up', 'configure', 'adopt', 'attach', 'refresh', 'verify', 'mcp-verify', 'response-verify'):
        resolve_identity(cluster)
    if args.action in ("attach", "refresh"):
        import identity
        identity.config(env=ENV)
    if args.action == "doctor":
        required = ("docker", "helm", "kubectl", "minikube", "crane") + (("go",) if IMAGE_MODE == "local" else ())
        missing = [name for name in required if not shutil.which(name)]
        if missing:
            raise ValueError("missing tools: " + ", ".join(missing))
        credentials(args.llm_env)
        infrastructure(IMAGE_SOURCES)
        print("Tools, LLM settings and Helm rendering checked; cluster and ABI not qualified.")
    elif args.action == "build":
        if not args.linux_dir:
            parser.error("build requires --linux-dir")
        build(args.linux_dir)
    elif args.action == "prepare":
        if not args.linux_dir:
            parser.error("prepare requires --linux-dir")
        prepare_images(args.linux_dir)
    elif args.action == "cluster-up":
        cluster_up(cluster)
    elif args.action == "up":
        if not args.linux_dir:
            parser.error("up requires --linux-dir for local artifact staging")
        up(cluster, args.linux_dir, args.llm_env)
    elif args.action == "adopt":
        adopt(cluster)
    elif args.action == "refresh":
        refresh(cluster)
    elif args.action == "configure":
        if not args.linux_dir:
            parser.error("configure requires --linux-dir")
        configure(cluster, args.linux_dir)
    elif args.action == "status":
        print(cluster.kubectl("-n", NAMESPACE, "get", "deployments,pods,mediationbindings"))
        print(cluster.kubectl("-n", OPERATOR_NAMESPACE, "get", "deployments,pods"))
    elif args.action == "logs":
        if ADAPTER == "openshell":
            import openshell_runtime as openshell
            binding, pods = openshell.physical_pods(cluster)
            targets = [(OPERATOR_NAMESPACE, "deployment/" + names.deployment("operator", ENV))]
            if binding:
                targets.extend((NAMESPACE, "deployment/" + binding + "-" + role) for role in ("client", "middleware"))
            targets.extend((NAMESPACE, "pod/" + p["metadata"]["name"]) for p in pods)
            for namespace, target in targets:
                print("==>", namespace + "/" + target, flush=True)
                print(cluster.kubectl("-n", namespace, "logs", target, "--all-containers=true", "--tail=100"))
            return
        # Bounded app/operator logs only; do not dump credentials or database env.
        for name, namespace, container in (
                *((role, NAMESPACE, "app") for role in WORKLOADS),
                *(("operator", OPERATOR_NAMESPACE, None),)):
            print("==>", namespace + "/" + name, flush=True)
            arguments = ["-n", namespace, "logs", "deployment/" + names.deployment(name), "--tail=100"]
            if container:
                arguments.extend(["-c", container])
            print(cluster.kubectl(*arguments))
    elif args.action == "template":
        print(json.dumps({"apiVersion": "v1", "kind": "List", "items": infrastructure(IMAGE_SOURCES)}, indent=2))
    elif args.action == "verify":
        verify(cluster)
    elif args.action == "response-verify":
        if ADAPTER != 'envoy':
            raise ValueError("native response-verify requires adapter=envoy")
        import identity
        wait_runtime_grants(cluster, identity.demo_config(env=ENV))
        sys.path.insert(0, str(DEMO_ROOT))
        from verification.responses import verify as verify_responses
        verify_responses(cluster, ROOT, NAMESPACE, request)
    elif args.action == "mcp-verify":
        if ADAPTER != "openshell":
            raise ValueError("native mcp-verify currently requires adapter=openshell")
        sys.path.insert(0, str(DEMO_ROOT))
        from verification.openshell import verify_mcp
        verify_mcp(cluster, ROOT, NAMESPACE, request, ENV)
    elif args.action == "serve":
        serve(cluster)
    else:
        lifecycle(cluster, args.action)


if __name__ == "__main__":
    main()
