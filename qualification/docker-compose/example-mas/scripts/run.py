#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Install an independent application using the published automatic adapter runtime."""

import argparse
import importlib.util
import json
import os
import platform
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import unicodedata
from urllib.parse import urlsplit, urlunsplit

import yaml

ROOT = Path(__file__).resolve().parents[4]
DEMO = ROOT / "qualification/docker-compose/example-mas"
PROJECT = "ioc-scale-demo-example-mas"
ROLES = {"coordinator": "agent", "worker": "agent", "mcp": "mcp_server"}
sys.path.insert(0, str(ROOT / "scripts/lib"))
from literal_dotenv import load
from demo_cli import operation_lock, require_installed


class IdentityLoader(yaml.SafeLoader):
    def compose_node(self, parent, index):
        if self.check_event(yaml.AliasEvent):
            raise ValueError("Identity aliases are not supported")
        return super().compose_node(parent, index)


def mapping(loader, node):
    result = {}
    for k, v in node.value:
        key = loader.construct_object(k)
        if key in result:
            raise ValueError("Duplicate identity field")
        result[key] = loader.construct_object(v)
    return result


IdentityLoader.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, mapping)


def identifier(value):
    return (
        isinstance(value, str)
        and bool(value)
        and value == value.strip()
        and "${" not in value
        and not any(unicodedata.category(c) == "Cc" for c in value)
    )


def identities(path):
    """Bind the owner's IDs to exact workload references; never query CFN."""
    if (
        not path.is_absolute()
        or not path.is_file()
        or path.stat().st_size > 1024 * 1024
    ):
        raise ValueError(
            "Select an absolute, existing complete identity YAML (maximum 1 MiB)"
        )
    value = yaml.load(path.read_text(), Loader=IdentityLoader)
    if not isinstance(value, dict) or set(value) - {
        "workspace",
        "mas_id",
        "workloads",
        "external_destinations",
    }:
        raise ValueError("Invalid identity document")
    if (
        value.get("workspace") != "default"
        or not identifier(value.get("mas_id"))
        or value.get("external_destinations") not in (None, [])
    ):
        raise ValueError(
            "Supply workspace default and canonical MAS ID; this example has no external provider"
        )
    members = value.get("workloads")
    if not isinstance(members, list) or len(members) != len(ROLES):
        raise ValueError("Supply coordinator, worker and MCP identities")
    observed, resources = set(), set()
    for member in members:
        if not isinstance(member, dict):
            raise ValueError("Invalid workload identity")
        reference = member.get("workload_ref")
        role = next(
            (r for r in ROLES if reference == f"compose:{PROJECT}/service:{r}"), None
        )
        kind = ROLES.get(role)
        key = "agent_id" if kind == "agent" else "mcp_server_id"
        if (
            role is None
            or role in observed
            or set(member) != {"workload_ref", "kind", key}
            or member["kind"] != kind
            or not identifier(member.get(key))
        ):
            raise ValueError(
                "Each exact workload reference requires its matching canonical resource ID"
            )
        resource = (kind, member[key])
        if resource in resources:
            raise ValueError(
                "This example requires two distinct agents and a real MCP identity"
            )
        resources.add(resource)
        observed.add(role)
    return value


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    sys.modules[name] = result
    spec.loader.exec_module(result)
    return result


def url(value):
    parsed = urlsplit(value)
    if (
        parsed.scheme not in ("http", "https")
        or not parsed.hostname
        or parsed.username
        or parsed.password
        or parsed.fragment
    ):
        raise ValueError("Configure an HTTP(S) endpoint without embedded credentials")
    return parsed


def context(owner, adapter, selected=None, *, require_identity=True):
    if adapter not in ("envoy", "openshell"):
        raise ValueError("adapter must be envoy or openshell")
    values = load([owner])
    mode = values.get("EXAMPLE_PLATFORM", "managed")
    if mode not in ("managed", "external"):
        raise ValueError("EXAMPLE_PLATFORM must be managed or external")
    automatic = DEMO / ".local/automatic/identities.json"
    raw = selected or values.get("RUNTIME_IDENTITY_FILE") or str(automatic)
    identity = Path(raw).expanduser()
    if not identity.is_absolute():
        raise ValueError("Select an absolute canonical identity file")
    identity = identity.resolve()
    automatic = automatic.resolve()
    supplied = (
        bool(selected or values.get("RUNTIME_IDENTITY_FILE")) and identity != automatic
    )
    ids = (
        identities(identity)
        if require_identity or supplied or identity.exists()
        else None
    )
    cf = None
    if mode == "managed":
        # Earlier owner files used host-published ports for these Compose services.
        if values.get("CF_ENFORCEMENT_ADDRESS") == "host.docker.internal:9003":
            values["CF_ENFORCEMENT_ADDRESS"] = "ioc-scale-cfn-svc:9003"
        if values.get("OTLP_HTTP_ENDPOINT") == "http://host.docker.internal:4318":
            values["OTLP_HTTP_ENDPOINT"] = "http://otel-collector:4318"
        common = Path(
            run(
                "git",
                "-C",
                ROOT,
                "rev-parse",
                "--path-format=absolute",
                "--git-common-dir",
            ).strip()
        )
        cf = Path(
            os.environ.get("DEMO_CFN_DEPLOYMENT_ROOT")
            or values.get("DEMO_CFN_DEPLOYMENT_ROOT")
            or common.parent.parent / "cognition-fabric"
        ).resolve()
        cf_compose = cf / "deploy/docker-compose.yml" if (cf / "deploy/docker-compose.yml").is_file() else cf / "docker-compose.yml"
        if not cf_compose.is_file() or not (cf / ".env").is_file():
            raise ValueError(
                "Configure the sibling cognition-fabric checkout and its .env, or set DEMO_CFN_DEPLOYMENT_ROOT"
            )
    files = (
        [cf_compose, DEMO / "compose/compose.platform.yaml"]
        if cf
        else []
    ) + [
        DEMO / f"compose/compose.{adapter}.yaml",
    ]
    directory = automatic.parent if identity == automatic else DEMO / ".local/external"

    if not values.get("CF_ENFORCEMENT_ADDRESS") or values.get(
        "CF_ENFORCEMENT_ALLOW_PLAINTEXT"
    ) not in ("true", "false"):
        raise ValueError("Configure the real CF endpoint and explicit plaintext policy")
    url(values.get("OTLP_HTTP_ENDPOINT", ""))
    if values.get("RUNTIME_IMAGES", "pull") not in ("pull", "local"):
        raise ValueError("RUNTIME_IMAGES must be pull or local")
    endpoint = urlsplit("tcp://" + values["CF_ENFORCEMENT_ADDRESS"])
    if (
        not endpoint.hostname
        or endpoint.username
        or endpoint.password
        or endpoint.path
        or endpoint.query
        or endpoint.fragment
        or not endpoint.port
        or not 0 < endpoint.port < 65536
    ):
        raise ValueError("CF_ENFORCEMENT_ADDRESS must be host:port without credentials")
    port = int(values.get("EXAMPLE_HTTP_PORT", "18100"))
    if not 1024 <= port <= 65535:
        raise ValueError("EXAMPLE_HTTP_PORT must be 1024..65535")
    settings = {
        "RUNTIME_ADAPTER": adapter,
        "RUNTIME_IDENTITY_FILE": str(identity.resolve()),
        "RUNTIME_IDENTITY_RECEIPT": (
            str(automatic.with_name("provisioning-receipt.json"))
            if identity == automatic and automatic.with_name("provisioning-receipt.json").is_file()
            else ""
        ),
        "RUNTIME_IDENTITY_PROJECTION": "{}",
        "RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS": (
            '{"coordinator":["example-ingress"]}' if adapter == "envoy" else "{}"
        ),
        "RUNTIME_IMAGES": values.get("RUNTIME_IMAGES", "pull"),
        "EXAMPLE_PLATFORM": mode,
        "DEMO_ROOT": str(DEMO),
        "DEMO_CFN_DEPLOYMENT_ROOT": str(cf) if cf else "",
        "DEMO_IDENTITY_DIRECTORY": str(directory),
        "DEMO_CE_CONFIG_FILE": str(directory / "ce-config.json"),
        "DEMO_CE_INPUT_DIGEST": values.get("DEMO_CE_INPUT_DIGEST", "unconfigured"),
        "DEMO_CE_NAME": "example-mas-demo-ce",
        "EXAMPLE_EVENT_SERVICE": ids["mas_id"] if ids else "example-mas-unconfigured",
        "EXAMPLE_EVENT_RULES_FILE": values.get("EXAMPLE_EVENT_RULES_FILE")
        or str(DEMO / "config/telemetry/event-rules.yaml"),
        "RUNTIME_STATE_DIRECTORY": str(DEMO / ".local/runtime"),
        "RUNTIME_CONTROLLER_NAME": values.get("RUNTIME_CONTROLLER_NAME") or "ioc-example-mas-enforcement-operator",
        "RUNTIME_CONTROLLER_PROJECT": PROJECT,
        "COMPOSE_PROJECT_NAME": PROJECT,
        "COMPOSE_PROJECT_DIRECTORY": str(cf_compose.parent if cf else DEMO),
        "COMPOSE_ENV_FILES": ",".join(
            map(str, ([cf / ".env"] if cf else []) + [owner])
        ),
        "COMPOSE_FILE": os.pathsep.join(map(str, files)),
        "COMPOSE_PROFILES": ",".join((adapter, "demo-ce", "ui")) if cf else adapter,
        "EXAMPLE_RUNTIME_UID": str(os.getuid()),
        "EXAMPLE_RUNTIME_GID": str(os.getgid()),
        "EXAMPLE_HTTP_PORT": str(port),
        "EXAMPLE_IMAGE": values.get("EXAMPLE_IMAGE") or "ioc-example-mas:dev",
        "DEMO_PLATFORM": values.get("DEMO_PLATFORM")
        or (
            "linux/arm64"
            if platform.machine() in ("arm64", "aarch64")
            else "linux/amd64"
        ),
    }
    settings["A2A_RESPONSE_ENABLED"] = (values.get("A2A_RESPONSE_ENABLED") or "false") if adapter == "envoy" else "false"
    if adapter == "openshell":
        native = module("example_native_installation", DEMO / "openshell/setup.py")
        settings.update(native.installation_settings(values, DEMO / ".local/openshell"))
        endpoint = url(values["OTLP_HTTP_ENDPOINT"])
        host = (
            "host.openshell.internal"
            if endpoint.hostname == "host.docker.internal"
            or (mode == "managed" and endpoint.hostname == "otel-collector")
            else endpoint.hostname
        )
        authority = ("[" + host + "]" if ":" in host else host) + (
            ":" + str(endpoint.port) if endpoint.port else ""
        )
        settings["EXAMPLE_OPENSHELL_OTLP_HTTP_ENDPOINT"] = urlunsplit(
            endpoint._replace(netloc=authority)
        )
    return values | settings, ids


def persist(owner, values):
    # Serialize literal values, never source or interpolate owner input as shell code.
    data = "".join(
        k + "='" + str(v).replace("'", "\\'") + "'\n" for k, v in values.items()
    )
    fd, name = tempfile.mkstemp(prefix="." + owner.name, dir=owner.parent)
    try:
        with os.fdopen(fd, "w") as stream:
            os.fchmod(stream.fileno(), 0o600)
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(name, owner)
    finally:
        Path(name).unlink(missing_ok=True)


def run(*args, env=None, capture=True, timeout=600):
    with subprocess.Popen(list(map(str, args)), env=env, text=True, start_new_session=True,
                          stdout=subprocess.PIPE if capture else None,
                          stderr=subprocess.PIPE if capture else None) as process:
        try:
            stdout, stderr = process.communicate(timeout=timeout)
        except BaseException as error:
            # Killing only the shell leaves its Docker/build descendants running.
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            process.communicate()
            if isinstance(error, subprocess.TimeoutExpired):
                raise RuntimeError(f'Command timed out after {timeout}s: {Path(args[0]).name}; '
                                   'child processes stopped; installation state retained') from None
            raise
    if process.returncode:
        # Do not print a rendered Compose document or environment on failure.
        raise RuntimeError(
            "Command failed: "
            + str(args[0])
            + (": " + stderr[-1500:] if capture else "")
        )
    return stdout if capture else ""


def build_timeout(values):
    try:
        value = int(values.get('DEMO_BUILD_TIMEOUT') or 1800)
    except (TypeError, ValueError):
        raise ValueError('DEMO_BUILD_TIMEOUT must be a positive number of seconds') from None
    if value <= 0:
        raise ValueError('DEMO_BUILD_TIMEOUT must be a positive number of seconds')
    return value


def environment(values):
    runtime = module(
        "example_public_runtime", ROOT / "scripts/runtime/adapter_controller.py"
    )
    # Resolve exactly the protected owner's policy, not an inherited other demo.
    policy = (
        load([Path(values["DEMO_CFN_DEPLOYMENT_ROOT"]) / ".env"])
        if values.get("DEMO_CFN_DEPLOYMENT_ROOT")
        else {}
    )
    result = dict(os.environ)
    referenced = set(policy) | set(values)
    for filename in values["COMPOSE_FILE"].split(os.pathsep):
        referenced.update(
            re.findall(r"\$\{([A-Za-z_][A-Za-z0-9_]*)", Path(filename).read_text())
        )
    for key in referenced:
        result.pop(key, None)
    return (
        result
        | policy
        | values
        | runtime.image_policy_environment(ROOT, OWNER)
        | {"PYTHON": sys.executable, "DEV_BUILD": "false"}
    )


def controller_environment(env):
    """CF's published-image architecture must not select native helper images."""
    return {
        key: value
        for key, value in env.items()
        if key != "DOCKER_DEFAULT_PLATFORM" and not key.startswith("COMPOSE_")
    }


def compose(values, env, *args, overlay=None):
    files = [
        part
        for path in values["COMPOSE_FILE"].split(os.pathsep)
        for part in ("-f", path)
    ]
    files += ['-f', str(ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml')]
    if overlay:
        files += ["-f", str(overlay)]
    envfiles = [
        part
        for name in values["COMPOSE_ENV_FILES"].split(",")
        for part in ("--env-file", name)
    ]
    profiles = [
        part
        for name in values["COMPOSE_PROFILES"].split(",")
        for part in ("--profile", name)
    ]
    return run(
        "docker",
        "compose",
        "--project-directory",
        values["COMPOSE_PROJECT_DIRECTORY"],
        *envfiles,
        "-p",
        PROJECT,
        *profiles,
        *files,
        *args,
        env=env,
    )


def validate_platform_services(values, env):
    platform_module = module('example_platform_inputs', DEMO / 'scripts/stack.py')
    available = set(compose(values, env, '--profile', '*', 'config', '--services',
                            overlay=DEMO / 'compose/compose.init.yaml').splitlines())
    required = {service for stage in platform_module.PLATFORM_STAGES for service in stage['services']}
    missing = sorted(required - available)
    if missing:
        raise ValueError('Configured CF/SCOPE Compose is missing required platform services: '
                         + ', '.join(missing) + '. Select the compatible CF deployment before startup.')


def build(values):
    run(
        "docker",
        "build",
        "--platform",
        values["DEMO_PLATFORM"],
        "--target",
        "runtime",
        "-t",
        values["EXAMPLE_IMAGE"],
        ROOT / "demos/example-mas",
        capture=False,
        timeout=build_timeout(values),
    )


def native_installation(values, env):
    native = module("example_native_installation", DEMO / "openshell/setup.py")
    registry = values.get("ENFORCEMENT_REGISTRY") or values.get("CF_REGISTRY") or "ghcr.io/ioc-project"
    default_image = (
        "ioc-operator-docker:" + (values.get("ENFORCEMENT_OPERATOR_TAG") or "dev")
        if values["RUNTIME_IMAGES"] == "local"
        else registry.rstrip("/")
        + "/ioc-operator-docker:"
        + (values.get("ENFORCEMENT_OPERATOR_TAG") or "latest")
    )
    image = values.get("OPERATOR_DOCKER_IMAGE") or default_image
    return native, native.Installation(
        DEMO / ".local/openshell", env, {"OPERATOR_DOCKER_IMAGE": image}
    )


def ensure_network(env):
    network = PROJECT + "_default"
    found = run(
        "docker",
        "network",
        "ls",
        "--filter",
        "name=^" + network + "$",
        "--format",
        "{{.Name}}",
        env=env,
    ).strip()
    if found:
        metadata = json.loads(run("docker", "network", "inspect", network, env=env))[0]
        if metadata.get("Labels", {}).get("com.docker.compose.project") != PROJECT:
            raise ValueError("Existing network is outside this installation ownership")
    else:
        run(
            "docker",
            "network",
            "create",
            "--label",
            "com.docker.compose.project=" + PROJECT,
            "--label",
            "com.docker.compose.network=default",
            network,
            env=env,
        )


def native_platform():
    architecture = run("docker", "info", "--format", "{{.Architecture}}").strip()
    platforms = {
        "aarch64": "linux/arm64",
        "arm64": "linux/arm64",
        "x86_64": "linux/amd64",
        "amd64": "linux/amd64",
    }
    if architecture not in platforms:
        raise ValueError(
            "OpenShell requires a supported native Linux Docker architecture"
        )
    return platforms[architecture]


def native_images(native, selected_platform, env):
    """Keep upstream index pins while selecting native manifests explicitly.

    Emulated supervisors cannot execute Landlock syscalls. Manifest references also
    avoid reusing a Docker Desktop index reference cached for another architecture.
    """
    operating_system, architecture = selected_platform.split("/")
    images = []
    for name in ("gateway", "supervisor", "sandbox"):
        reference = native.PINS[name]
        index = json.loads(
            run(
                "docker", "buildx", "imagetools", "inspect", "--raw", reference, env=env
            )
        )
        matches = [
            item.get("digest", "")
            for item in index.get("manifests", [])
            if item.get("platform", {}).get("os") == operating_system
            and item.get("platform", {}).get("architecture") == architecture
        ]
        if len(matches) != 1 or not re.fullmatch(r"sha256:[a-f0-9]{64}", matches[0]):
            raise ValueError(
                "Pinned OpenShell index has no unique native platform manifest: " + name
            )
        resolved = reference.split("@", 1)[0] + "@" + matches[0]
        native.PINS[name] = resolved
        images.append(resolved)
    return images


def retire_ingress(values):
    """Release the demo-owned Envoy ingress port before another adapter binds it."""
    found = run('docker', 'ps', '-q', '--filter',
                'label=com.docker.compose.project=' + PROJECT,
                '--filter', 'label=com.docker.compose.service=example-ingress').split()
    if not found:
        return
    rows = json.loads(run('docker', 'inspect', *found))
    if len(rows) != len(found):
        raise ValueError('Example ingress ownership could not be verified')
    for row in rows:
        labels = row.get('Config', {}).get('Labels') or {}
        if (labels.get('com.docker.compose.project') != PROJECT
                or labels.get('com.docker.compose.service') != 'example-ingress'
                or str(DEMO / 'compose/compose.envoy.yaml') not in
                labels.get('com.docker.compose.project.config_files', '').split(',')
                or str(OWNER) not in
                labels.get('com.docker.compose.project.environment_file', '').split(',')):
            raise ValueError('Example ingress is outside this installation ownership')
    # The old Envoy generation must not restart its trusted ingress during handover.
    pause_controller(values)
    run('docker', 'stop', '--time', '15', *found)


def pause_controller(values):
    """Bootstrap gateway trust while this controller cannot replace the bootstrap middleware."""
    name = values["RUNTIME_CONTROLLER_NAME"]
    found = run(
        "docker", "ps", "-aq", "--filter", "name=^/" + name + "$", "--format", "{{.ID}}"
    ).strip()
    if not found:
        return
    rows = json.loads(run("docker", "inspect", found))
    if (
        len(rows) != 1
        or rows[0].get("Config", {}).get("Labels", {}).get("com.docker.compose.project")
        != PROJECT
    ):
        raise ValueError("Controller name is outside this installation ownership")
    if rows[0]["State"]["Running"]:
        run("docker", "stop", "--time", "15", found)


OWNER = DEMO / ".env"


def _main():
    global OWNER
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "action",
        choices=(
            "config",
            "doctor",
            "build",
            "up",
            "attach",
            "status",
            "logs",
            "down",
            "verify",
            "smoke",
            "register-ce",
            "runtime-test",
        ),
    )
    parser.add_argument("--adapter", choices=("envoy", "openshell"))
    parser.add_argument("--infra", default="docker")
    args = parser.parse_args()
    if args.infra != "docker":
        raise ValueError("example-mas currently supports Docker only")
    OWNER = Path(os.environ.get("EXAMPLE_ENV_FILE", str(OWNER))).resolve()
    if args.action == "runtime-test":
        run("docker", "build", "--target", "test", ROOT / "demos/example-mas", capture=False,
            timeout=build_timeout(os.environ))
        return
    if not OWNER.is_file():
        raise ValueError(
            "Copy qualification/docker-compose/example-mas/.env.example to .env and configure CFN/OTLP/identity"
        )
    bootstrap = os.environ.get("DEMO_BOOTSTRAP", "yes")
    if bootstrap not in ("yes", "no"):
        raise ValueError("bootstrap must be yes or no")
    if os.environ.get("DEMO_BUILD", "true") not in ("true", "false"):
        raise ValueError("build must be true or false")
    stored = load([OWNER])
    adapter = args.adapter or stored.get("RUNTIME_ADAPTER") or "envoy"
    if adapter not in ("envoy", "openshell"):
        raise ValueError("Invalid stored adapter")
    if (os.environ.get("DEMO_IMAGES") or "pull") not in ("pull", "local"):
        raise ValueError("images must be pull or local")
    if args.action in ("status", "logs", "down"):
        if stored.get("COMPOSE_PROJECT_NAME") != PROJECT or stored.get(
            "RUNTIME_STATE_DIRECTORY"
        ) != str(DEMO / ".local/runtime"):
            raise ValueError("Installation has no captured example-mas scope")
        if adapter != stored.get("RUNTIME_ADAPTER"):
            raise ValueError("Use the adapter stored in the installation owner file")
        run(sys.executable, ROOT / "scripts/qualification/docker_cli.py", "check")
        env = (
            os.environ | stored | {"PYTHON": sys.executable, "RUNTIME_ENV": str(OWNER)}
        )
        run(
            sys.executable,
            ROOT / "scripts/qualification/docker_cli.py",
            args.action,
            "--owner", str(OWNER),
            env=controller_environment(env),
            capture=False,
        )
        if args.action == "down":
            native_installation(stored, controller_environment(env))[1].down()
        return
    selected = os.environ.get("DEMO_IDENTITY_FILE")
    values, ids = context(
        OWNER,
        adapter,
        selected,
        require_identity=args.action in ("attach", "verify", "smoke", "register-ce")
        or stored.get("EXAMPLE_PLATFORM") == "external",
    )
    if os.environ.get("DEMO_IMAGES"):
        values["RUNTIME_IMAGES"] = os.environ["DEMO_IMAGES"]
    if args.action in ("status", "logs", "down", "verify", "smoke") and values.get(
        "RUNTIME_ADAPTER"
    ) != load([OWNER]).get("RUNTIME_ADAPTER", adapter):
        raise ValueError(
            "Select the adapter already stored in the installation owner file"
        )
    if args.action in ("up", "attach", "register-ce"):
        run(sys.executable, ROOT / "scripts/qualification/docker_cli.py", "check")
        if values['EXAMPLE_PLATFORM'] == 'managed':
            validate_platform_services(values, environment(values))
        if adapter == "openshell" and args.action in ("up", "attach"):
            values["OPENSHELL_NATIVE_PLATFORM"] = native_platform()
            if values["DEMO_PLATFORM"] != values["OPENSHELL_NATIVE_PLATFORM"]:
                raise ValueError(
                    "OpenShell application must use the Docker engine native platform: "
                    + values["OPENSHELL_NATIVE_PLATFORM"]
                )
            pause_controller(values)
        if adapter != 'envoy' and args.action in ('up', 'attach'):
            retire_ingress(values)
        persist(OWNER, values)
    env = environment(values)
    if args.action in ("config", "doctor"):
        if args.action == "doctor":
            run(sys.executable, ROOT / "scripts/qualification/docker_cli.py", "check")
        compose(values, env, "config", "--quiet")
        if args.action == 'doctor' and values['EXAMPLE_PLATFORM'] == 'managed':
            validate_platform_services(values, env)
        print(
            f"Validated {adapter}: "
            + (
                "exact IDs for 3 workloads"
                if ids
                else "canonical IDs will be captured by explicit bootstrap"
            )
            + "; no services started"
        )
    elif args.action == "build":
        build(values)
    elif args.action in ("up", "attach", "register-ce"):
        if values["EXAMPLE_PLATFORM"] == "managed":
            platform_module = module("example_platform", DEMO / "scripts/stack.py")
            installation_platform = platform_module.ExamplePlatform(
                values, env, run, lambda *args: compose(values, env, *args), owner=OWNER
            )
            installation_platform.up()
            owned = (
                Path(values["RUNTIME_IDENTITY_FILE"])
                == DEMO / ".local/automatic/identities.json"
            )
            if ids is None or bootstrap == "yes" and owned:
                if ids is None and bootstrap == "no":
                    print(
                        "CFN/SCOPE platform ready. Supply all canonical identities with DEMO_IDENTITY_FILE=/absolute/identities.yaml and app attach"
                    )
                    return
                identity = installation_platform.provision()
                values["RUNTIME_IDENTITY_FILE"] = str(identity)
                ids = identities(identity)
            installation_platform.prepare_ce(ids)
            persist(OWNER, values)
            env.update(values)
            installation_platform.start_ce()
            installation_platform.associate()
        if args.action == "register-ce":
            return
        if os.environ.get("DEMO_BUILD", "true") == "true":
            build(values)
            run(
                "bash",
                ROOT / "scripts/runtime/run-enforcement-proxy-runtime.sh",
                "build",
                env=controller_environment(env) | {"RUNTIME_ENV": str(OWNER)},
                capture=False,
                timeout=build_timeout(values),
            )
        native, installation = native_installation(values, controller_environment(env))
        if adapter == "openshell":
            for image in native_images(
                native, values["OPENSHELL_NATIVE_PLATFORM"], env
            ):
                run(
                    "docker",
                    "pull",
                    "--platform",
                    values["OPENSHELL_NATIVE_PLATFORM"],
                    image,
                    env=env,
                    capture=False,
                )
            ensure_network(env)
            installation.prepare()
            compose(
                values,
                env,
                "up",
                "-d",
                "--no-build",
                "--wait",
                "--pull", "missing" if values["RUNTIME_IMAGES"] == "pull" else "never",
                "openshell-middleware",
                overlay=DEMO / ".local/openshell/bootstrap.compose.json",
            )
            installation.start_gateway()
        run(
            sys.executable,
            ROOT / "scripts/qualification/docker_cli.py",
            "up",
            "--owner", str(OWNER),
            env=controller_environment(env) | {"RUNTIME_ENV": str(OWNER)},
            capture=False,
        )
        if adapter != "openshell":
            installation.down()
        observed = json.loads(
            run(
                sys.executable,
                ROOT / "scripts/qualification/docker_cli.py",
                "status",
                "--owner", str(OWNER),
                env=controller_environment(env) | {"RUNTIME_ENV": str(OWNER)},
            )
        )
        owned = [
            item
            for item in observed.get("deployments", [])
            if item.get("project") == PROJECT
        ]
        if (
            len(owned) != 1
            or owned[0].get("active") is not True
            or owned[0].get("installation_env_valid") is not True
        ):
            raise RuntimeError(
                "Example installation did not confirm its current native Active state"
            )
        print(
            "Example MAS ready at http://127.0.0.1:"
            + values["EXAMPLE_HTTP_PORT"]
            + "/ask"
        )
    elif args.action == "verify":
        verify = module("example_verification", DEMO / "scripts/verify.py")
        verify.verify(values, ids, env, run)
    elif args.action == "smoke":
        native = module("example_native_smoke", DEMO / "scripts/openshell_smoke.py")
        native.smoke(values, ids, env, run)


def main():
    action = sys.argv[1] if len(sys.argv) > 1 else ''
    if action in ('up', 'attach', 'register-ce', 'down', 'build', 'runtime-test'):
        if action not in ('build', 'runtime-test'):
            require_installed()
        with operation_lock(DEMO / '.local'):
            return _main()
    return _main()


if __name__ == "__main__":
    try:
        main()
    except (ValueError, RuntimeError, KeyError, OSError, yaml.YAMLError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(2)
