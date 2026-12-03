# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Own Minikube environment and the public enforcement image policy."""

import base64
import json
import os
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[4]
DEMO = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts/lib"))
from literal_dotenv import load

ENFORCEMENT_IMAGES = {
    "plugin": "SIDECAR_IMAGE",
    "wasm": "TRACEPARENT_WASM_IMAGE",
    "operator": "OPERATOR_IMAGE",
    "node-guard": "NODE_GUARD_IMAGE",
    "envoy-runtime": "ENVOY_RUNTIME_IMAGE",
    "openshell-middleware": "OPENSHELL_MIDDLEWARE_IMAGE",
    "shadi-verifier": "SHADI_VERIFIER_IMAGE",
    "shadi-host": "SHADI_HOST_IMAGE",
    "slim-mcp-host": "SLIM_MCP_HOST_IMAGE",
    "mcp-guard": "MCP_GUARD_IMAGE",
}


def environment(path=None, environ=None):
    shell = dict(os.environ if environ is None else environ)
    owner = Path(path or shell.get("EXAMPLE_K8S_ENV") or DEMO / "config/.env").resolve()
    result = load([owner])
    result.update(
        {key: value for key, value in shell.items() if value or key not in result}
    )
    result["_enforcement_files"] = [str(owner)]
    result["_enforcement_shell"] = shell | {"PYTHON": sys.executable}
    result.setdefault("EXAMPLE_K8S_PROFILE", "ioc-example-mas")
    if result.get("DEMO_IDENTITY_FILE"):
        result["ADAPTER_IDENTITY_CONFIG"] = result["DEMO_IDENTITY_FILE"]
    return result


def images(base, env):
    values = expand(base, env)
    result = {
        key: (
            value
            if isinstance(value, str)
            else value["repository"] + ":" + (value.get("tag") or "latest")
        )
        for key, value in values.items()
    }
    from cf_platform import image_sources

    result.update(image_sources(env))
    scope_registry = (env.get('SCOPE_REGISTRY') or 'ghcr.io/ioc-project/container-images').rstrip('/')
    result['oxp'] = env.get('SCOPE_API_IMAGE') or env.get('SCOPE_ANALYTICS_API_IMAGE') or env.get('OXP_API_IMAGE') or (
        scope_registry + '/scope-cognition-fabric-ioc-analytics-api:' + (env.get('SCOPE_API_IMG_TAG') or 'latest'))
    result['event-exporter'] = env.get('SCOPE_EVENT_EXPORTER_IMAGE') or env.get('DEMO_EVENT_EXPORTER_IMAGE') or (
        scope_registry + '/scope-cognition-fabric-event-exporter:' + (env.get('SCOPE_EVENT_EXPORTER_IMG_TAG') or 'latest'))
    _, native = enforcement_selection(env)
    result.update(native)
    result["example-mas"] = env.get("EXAMPLE_IMAGE") or "ioc-example-mas-minikube:dev"
    for key in result:
        result[key] = (
            env.get("EXAMPLE_K8S_IMAGE_" + key.upper().replace("-", "_")) or result[key]
        )
    return result


def runtime(env, adapter="envoy"):
    defaults = {
        "CF_ENFORCEMENT_TIMEOUT": "2s",
        "AUDIT_QUEUE_CAPACITY": "256",
        "AUDIT_RPC_TIMEOUT": "2s",
        "MAX_MEDIATED_BODY_BYTES": "65536",
        "AUDIT_CAPTURE_MAX_BYTES": "4096",
        "AUDIT_REDACT_PATTERNS": "[]",
        "LOG_FORMAT": "json",
        "LOG_LEVEL": "info",
        "ENFORCEMENT_FAILURE_POSTURE": "fail_closed",
    }
    publication = {
        "A2A_RESPONSE_ENABLED": "false",
        "BOUNDARY_ACTIVITY_ENABLED": "true",
        "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL": "true",
        "BOUNDARY_HOLD_TIMEOUT": "5s",
        "BOUNDARY_EXPORT_TIMEOUT": "1s",
        "BOUNDARY_DECISION_RESERVE": "1s",
        "BOUNDARY_MAX_CONCURRENT": "32",
        "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":
            "http://otel-collector.ioc-example-mas-demo.svc.cluster.local:4318/v1/traces",
    }
    publication = {key: str(env.get(key) or value) for key, value in publication.items()}
    if adapter != "envoy":
        publication = {"A2A_RESPONSE_ENABLED": "false", "BOUNDARY_ACTIVITY_ENABLED": "false"}
    return publication | {key: str(env.get(key) or value) for key, value in defaults.items()} | {
        "CF_ENFORCEMENT_ADDRESS": "ioc-scale-cfn-svc.ioc-example-mas-demo.svc.cluster.local:9003",
        "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true",
    }


def enforcement_selection(env):
    """Use the shared deployment resolver; never acquire images during rendering."""
    script = """source "$1"
file_count="$2"
shift 2
ENFORCEMENT_ENV_FILES=("${@:1:file_count}")
ENFORCEMENT_LOCAL_ENV_FILES=("${ENFORCEMENT_ENV_FILES[@]}")
shift "$file_count"
ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
mode="$(enforcement_setting DEMO_IMAGES)"
enforcement_resolve_images "${mode:-pull}" || exit $?
printf '%s\\n' "$ENFORCEMENT_IMAGE_MODE"
for key in "$@"; do printf '%s\\n' "${!key}"; done
"""
    shell = env.get("_enforcement_shell", env)
    files = env.get("_enforcement_files", [])
    # environment(environ=...) and direct callers supply the whole shell scope;
    # never reintroduce process image overrides that were deliberately omitted.
    process_env = {"PATH": os.environ.get("PATH", os.defpath)} | {
        k: str(v) for k, v in shell.items() if isinstance(v, (str, int))
    }
    result = subprocess.run(
        [
            "bash",
            "-c",
            script,
            "image-resolver",
            str(ROOT / "scripts/lib/enforcement-images.sh"),
            str(len(files)),
            *files,
            *ENFORCEMENT_IMAGES.values(),
        ],
        env=process_env,
        capture_output=True,
        text=True,
        check=True,
    )
    lines = result.stdout.splitlines()
    return lines[0], dict(zip(ENFORCEMENT_IMAGES, lines[1:], strict=True))


def expand(value, env):
    """Resolve Compose-style public ${VAR:-default} expressions as data."""
    if isinstance(value, dict):
        return {key: expand(item, env) for key, item in value.items()}
    if isinstance(value, list):
        return [expand(item, env) for item in value]
    if not isinstance(value, str):
        return value
    pattern = re.compile(r"\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:-|-|:\?)([^{}]*))?\}")

    def replace(match):
        name, operator, fallback = match.groups()
        if (
            re.search(r"(PASSWORD|TOKEN|SECRET|API_KEY|PRIVATE_KEY)", name)
            or name == "RABBITMQ_URL"
        ):
            raise ValueError(
                "Sensitive environment setting must use a Kubernetes Secret: " + name
            )
        present = name in env and (operator == "-" or bool(env[name]))
        if present:
            return str(env[name])
        if operator == ":?":
            raise ValueError("Required public environment setting: " + name)
        return fallback or ""

    for _ in range(12):
        rendered = pattern.sub(replace, value)
        if rendered == value:
            if re.search(r"\$\{(?!env:)", value):
                raise ValueError("Unresolved public environment expression")
            return value
        value = rendered
    raise ValueError("Public environment interpolation is recursive")


def valid_guard_authority(image, public):
    try:
        return bool(re.fullmatch(r"[^\s@]+@sha256:[a-f0-9]{64}", image)) and len(base64.b64decode(public, validate=True)) == 32
    except (ValueError, TypeError):
        return False


def node_guard_values(images, env, adapter):
    image, public = images['node-guard'], env.get('EXAMPLE_K8S_NODE_GUARD_PUBLIC_KEY', '')
    if not valid_guard_authority(image, public):
        raise ValueError('native contained adapters require an immutable node guard image and public signing key')
    secret, conflist = env.get('EXAMPLE_K8S_NODE_GUARD_SIGNING_SECRET', ''), env.get('EXAMPLE_K8S_NODE_GUARD_CONFLIST', '')
    if not secret or not conflist:
        raise ValueError('native node guard requires an existing signing Secret and exact CNI conflist')
    try:
        dns = json.loads(env.get('EXAMPLE_K8S_NODE_GUARD_DNS_IPS', '[]'))
        if not isinstance(dns, list) or not all(isinstance(ip, str) for ip in dns): raise ValueError()
    except (ValueError, TypeError):
        raise ValueError('EXAMPLE_K8S_NODE_GUARD_DNS_IPS must be a JSON IP array') from None
    transports = [images['envoy-runtime']] if adapter == 'envoy' else [images['shadi-host'], images['slim-mcp-host'], images['shadi-verifier']]
    return {'enabled': True, 'image': image, 'signingSecret': secret, 'conflist': conflist, 'dnsIPs': dns,
            'transportImages': transports, 'installerImages': [image] + ([images['plugin'], images['wasm'], images['mcp-guard']] if adapter == 'envoy' else [])}
