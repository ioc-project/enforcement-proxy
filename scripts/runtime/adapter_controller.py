#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Own a deployment's host adapter controller without exposing environment data."""
import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import fcntl
import hashlib
import json
import os
from pathlib import Path
import signal
import re
import shutil
import subprocess
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'lib'))
from literal_dotenv import load as load_environment

IMAGE_VARIABLES = ('SIDECAR_IMAGE', 'TRACEPARENT_WASM_IMAGE',
                   'SHADI_VERIFIER_IMAGE', 'SHADI_HOST_IMAGE', 'SLIM_MCP_HOST_IMAGE', 'OPERATOR_IMAGE', 'MCP_GUARD_IMAGE', 'OPENSHELL_MIDDLEWARE_IMAGE')


def image_policy_environment(repo, environment_file):
    """Use the trusted shared resolver without inheriting derived image policy."""
    environment = {key: value for key, value in os.environ.items()
        if key not in (*IMAGE_VARIABLES, 'CF_REGISTRY', 'ENFORCEMENT_REGISTRY', 'GITHUB_TOKEN')
        and not (key.startswith('ENFORCEMENT_') and key.endswith('_TAG'))
        and not (key.startswith('DEMO_') and key.endswith('_IMAGE'))}
    environment['PYTHON'] = sys.executable
    script = '''set -euo pipefail
source "$1"
ENFORCEMENT_ENV_FILES=("$2")
ENFORCEMENT_LOCAL_ENV_FILES=("$2")
ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
mode="$(enforcement_dotenv RUNTIME_IMAGES "$2")"
enforcement_resolve_images "${mode:-local}"
"$PYTHON" -c 'import json,os,sys;print(json.dumps({key:os.environ[key] for key in sys.argv[1:]}))' "${@:3}"
'''
    result = subprocess.run(['bash', '-c', script, 'ioc-image-policy', str(repo / 'scripts/lib/enforcement-images.sh'),
        str(environment_file), *IMAGE_VARIABLES], env=environment, capture_output=True, text=True, timeout=15)
    if result.returncode:
        raise ValueError('installation image policy is invalid')
    values = json.loads(result.stdout)
    if not isinstance(values, dict) or set(values) != set(IMAGE_VARIABLES) or not all(isinstance(value, str) for value in values.values()):
        raise ValueError('image resolver returned an invalid projection')
    return values


def atomic_document(path, value):
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    temporary = path.with_suffix('.pending.json')
    with open(temporary, 'w', opener=lambda name, flags: os.open(name, flags, 0o600)) as output:
        json.dump(value, output, indent=2)
        output.write('\n')
        output.flush()
        os.fsync(output.fileno())
    os.chmod(temporary, 0o600)
    os.replace(temporary, path)
    descriptor = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)



def envoy_ingress_peers(owner):
    """Explicit installation capabilities; never infer trust from shared networks."""
    value = owner.get('RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS', '{}') or '{}'
    try:
        peers = json.loads(value)
    except (ValueError, TypeError):
        raise ValueError('invalid RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS') from None
    if not isinstance(peers, dict) or len(peers) > 128:
        raise ValueError('invalid RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS')
    service = re.compile(r'^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$')
    if any(not isinstance(key, str) or not service.fullmatch(key)
           or not isinstance(items, list) or not items or len(items) > 128
           or any(not isinstance(item, str) or not service.fullmatch(item) for item in items)
           or len(items) != len(set(items)) for key, items in peers.items()):
        raise ValueError('invalid RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS')
    if peers and owner.get('RUNTIME_ADAPTER') != 'envoy':
        raise ValueError('trusted Envoy ingress peers require the Envoy adapter')
    return peers


def capture_context(repo, environment_file, invocation_directory, state_directory=None, components=None):
    """Capture native Compose provenance; do not publish rendered environments."""
    repo, environment_file = repo.resolve(), environment_file.resolve(strict=True)
    invocation_directory = invocation_directory.resolve(strict=True)
    owner = load_environment([environment_file])
    adapter = owner.get('RUNTIME_ADAPTER', '')
    if adapter not in ('envoy', 'shadi', 'openshell'):
        raise ValueError('RUNTIME_ADAPTER must explicitly select envoy, shadi or openshell in the installation env')
    settings = load_environment([invocation_directory / '.env', environment_file])
    def native(key, default=''):
        return owner.get(key, os.environ.get(key, settings.get(key, default)))
    def paths(value, separator):
        result = []
        for item in value.split(separator):
            if not item:
                raise ValueError('empty native Compose input path')
            path = Path(item)
            path = (invocation_directory / path).resolve(strict=True) if not path.is_absolute() else path.resolve(strict=True)
            if not path.is_file():
                raise ValueError('native Compose input must be a file')
            if str(path) not in result:
                result.append(str(path))
        return result
    files_value = native('COMPOSE_FILE')
    if 'COMPOSE_FILE' in owner and not files_value:
        raise ValueError('an explicit COMPOSE_FILE cannot be empty')
    if files_value:
        separator = native('COMPOSE_PATH_SEPARATOR', os.pathsep) or os.pathsep
        if len(separator) != 1:
            raise ValueError('COMPOSE_PATH_SEPARATOR must be one character')
        files = paths(files_value, separator)
    else:
        files = []
        for parent in (invocation_directory, *invocation_directory.parents):
            selected = next((parent / name for name in ('compose.yaml', 'compose.yml', 'docker-compose.yaml', 'docker-compose.yml') if (parent / name).is_file()), None)
            if selected is not None:
                files = [str(selected)]
                prefix = 'docker-compose' if selected.name.startswith('docker-compose') else 'compose'
                override = next((parent / (prefix + '.override' + suffix) for suffix in ('.yaml', '.yml') if (parent / (prefix + '.override' + suffix)).is_file()), None)
                if override is not None:
                    files.append(str(override))
                break
        if not files:
            raise ValueError('no native Compose file; set COMPOSE_FILE or run from the application directory')
    recipe = str(repo / 'deployments/compose/enforcement-proxy-runtime/compose.yaml')
    files = [path for path in files if path != recipe]
    if not files:
        raise ValueError('an application Compose file is required')
    project_directory = Path(files[0]).parent
    env_value = native('COMPOSE_ENV_FILES')
    env_files = paths(env_value, ',') if env_value else ([] if 'COMPOSE_ENV_FILES' in owner else [str(path) for path in dict.fromkeys((project_directory / '.env', invocation_directory / '.env')) if path.is_file()])
    env_files = [path for path in env_files if path != str(environment_file)]
    command = ['docker', 'compose', '--project-directory', str(project_directory), '--profile', adapter]
    project = native('COMPOSE_PROJECT_NAME')
    if 'COMPOSE_PROJECT_NAME' in owner and not project:
        raise ValueError('an explicit COMPOSE_PROJECT_NAME cannot be empty')
    if project:
        command += ['--project-name', project]
    for path in (*files, recipe):
        command += ['-f', path]
    for path in (*env_files, str(environment_file)):
        command += ['--env-file', path]
    interpolation = {key: value for key, value in owner.items()
        if not key.startswith('DOCKER_') and key not in ('PATH', 'HOME', 'GITHUB_TOKEN')}
    capture_environment = os.environ | interpolation | image_policy_environment(repo, environment_file)
    capture_environment.pop('GITHUB_TOKEN', None)
    result = subprocess.run([*command, 'config', '--format', 'json'], cwd=invocation_directory,
                            text=True, capture_output=True, timeout=15, env=capture_environment)
    if result.returncode:
        raise ValueError('native Compose configuration is invalid; no deployment was changed')
    try:
        model = json.loads(result.stdout)
        project = model['name']
    except (ValueError, KeyError, TypeError):
        raise ValueError('Compose did not resolve an authoritative project') from None
    if not isinstance(project, str) or not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', project):
        raise ValueError('Compose resolved an invalid project')
    if components is not None:
        components['native_mcp'] = any(bool(service.get('environment', {}).get('SHADI_MCP_HOST_SERVICE'))
            or service.get('environment', {}).get('HOST_ROLE') in ('client', 'server')
            for service in model.get('services', {}).values())
    key = 'compose-' + hashlib.sha256((str(project_directory) + '\0' + str(environment_file)).encode()).hexdigest()[:20]
    installation = owner.get('RUNTIME_INSTALLATION_ID') or key
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', installation) or installation in ('.', '..'):
        raise ValueError('RUNTIME_INSTALLATION_ID must be a safe stable component')
    root = Path(state_directory or owner.get('RUNTIME_STATE_DIRECTORY') or environment_file.parent / '.ioc-runtime').resolve()
    if root == Path('/'):
        raise ValueError('runtime state must use a private directory')
    identity = Path(owner.get('RUNTIME_IDENTITY_FILE') or 'identities.yaml')
    identity = (environment_file.parent / identity).resolve(strict=True) if not identity.is_absolute() else identity.resolve(strict=True)
    if not identity.is_file():
        raise ValueError('RUNTIME_IDENTITY_FILE must select the canonical identity artifact')
    entry = {'version': 1, 'installation': installation, 'project': project,
        'project_directory': str(project_directory), 'invocation_directory': str(invocation_directory),
        'files': [*files, recipe], 'env_files': env_files, 'environment_file': str(environment_file),
        'identity_file': str(identity), 'output_directory': str(root / 'installations' / key / installation)}
    peers = envoy_ingress_peers(owner)
    if peers:
        entry['envoy_trusted_ingress_peers'] = peers
    return root, entry


@contextmanager
def enrollment_lock(root):
    if not root.is_absolute() or root == Path('/'):
        raise ValueError('enrollment state must use a private absolute directory')
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(root, 0o700)
    with (root / 'enrollment.lock').open('a') as lock:
        os.chmod(root / 'enrollment.lock', 0o600)
        fcntl.flock(lock, fcntl.LOCK_EX)
        try:
            yield
        finally:
            fcntl.flock(lock, fcntl.LOCK_UN)


def enrollment_key(entry):
    return entry['project_directory'], entry['environment_file']


def update_enrollment(root, entry, remove=False):
    """Called under enrollment_lock; preserve every unrelated desired context."""
    path = root / 'deployments.json'
    manifest = json.loads(path.read_text()) if path.exists() else {'version': 1, 'state_directory': str(root / 'supervisor'), 'deployments': []}
    if set(manifest) != {'version', 'state_directory', 'deployments'} or manifest['version'] != 1 or not isinstance(manifest['deployments'], list) or manifest['state_directory'] != str(root / 'supervisor'):
        raise ValueError('invalid private enrollment inventory; recover it before modifying deployment scope')
    previous = manifest['deployments']
    selected = [item for item in previous if enrollment_key(item) == enrollment_key(entry)]
    desired = [item for item in previous if enrollment_key(item) != enrollment_key(entry)]
    if not remove:
        if any(item['project'] == entry['project'] for item in desired):
            raise ValueError('another enrolled context already owns the Compose project')
        desired.append(entry)
    desired.sort(key=lambda item: enrollment_key(item))
    manifest['deployments'] = desired
    if desired != previous or not path.exists():
        atomic_document(path, manifest)
    return path, selected


def is_owned_process(receipt):
    pid = receipt.get("pid")
    argv = receipt.get("argv")
    if not isinstance(pid, int) or pid <= 1 or not isinstance(argv, list) or len(argv) != 3:
        raise ValueError("invalid controller process receipt")
    if argv[1] != "--platform=docker" or not argv[2].startswith("--setup=/") or not Path(argv[0]).is_absolute():
        raise ValueError("invalid controller process command")
    result = subprocess.run(["ps", "-p", str(pid), "-o", "command="], capture_output=True, text=True)
    if result.returncode != 0 or not result.stdout.strip():
        return False
    if result.stdout.strip() != " ".join(argv):
        raise ValueError("controller PID belongs to a different process; refusing to signal it")
    return True


def stop(directory):
    receipt_path = directory / "controller-process.json"
    if not receipt_path.exists():
        return
    receipt = json.loads(receipt_path.read_text())
    if is_owned_process(receipt):
        os.kill(receipt["pid"], signal.SIGTERM)
        deadline = time.monotonic() + 12
        while time.monotonic() < deadline:
            if not is_owned_process(receipt):
                break
            time.sleep(0.2)
        else:
            raise RuntimeError("controller did not stop; its lease will expire without renewal")
    receipt_path.unlink(missing_ok=True)


def installations(setup):
    if 'deployments' in setup:
        if setup.get('version') != 1 or not isinstance(setup['deployments'], list):
            raise ValueError('invalid private deployment inventory')
        result = []
        for captured in setup['deployments']:
            try:
                owner = load_environment([captured['environment_file']])
            except (OSError, ValueError):
                owner = {}
            installation = owner.get('RUNTIME_INSTALLATION_ID') or captured['installation']
            if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', installation) or installation in ('.', '..'):
                # This leaf is invalid; startup/readiness must not prevent the
                # backend from resuming unrelated healthy contexts.
                owner, installation = {}, captured['installation']
            result.append({'installation': installation, 'adapter': owner.get('RUNTIME_ADAPTER'),
                'identity_binary': owner.get('SHADI_IDENTITY_BINARY'),
                'output_directory': str(Path(captured['output_directory']).parent / installation)})
        return result
    if "installations" in setup:
        if setup.get("version") != 1 or not isinstance(setup["installations"], list):
            raise ValueError("invalid installation manifest")
        return setup["installations"]
    return [setup]


def active(setup, minimum_revision=0, read_json=None):
    if "installations" in setup or 'deployments' in setup:
        try:
            configs = installations(setup)
        except (OSError, ValueError, KeyError, TypeError):
            return False
        # Empty desired state needs a fresh supervisor retirement receipt.
        # It must never inherit an old installation's Active lease.
        return bool(configs) and all(active(item, (minimum_revision.get(item["installation"], 0)
            if isinstance(minimum_revision, dict) else minimum_revision), read_json) for item in configs)
    try:
        read_json = read_json or (lambda path: json.loads(path.read_text()))
        root = Path(setup["output_directory"])
        state = read_json(root / "state.json")
        control = read_json(root / "control" / "control.json")
        expiry = datetime.fromisoformat(control["expires_at"].replace("Z", "+00:00"))
        return (state["phase"] == "Active" and not control["revoked"]
                and control["revision"] > minimum_revision
                and state["generation"] == control["generation"]
                and state["epoch"] == control["epoch"]
                and expiry > datetime.now(timezone.utc))
    except (OSError, ValueError, KeyError, TypeError):
        return False


def prepare_identity_tool(repo, directory):
    installed = shutil.which('ioc-shadi-identity')
    if installed:
        return installed
    target = directory / 'shadi-tools'
    identity = target / 'release/ioc-shadi-identity'
    if not identity.is_file():
        subprocess.run(['cargo', 'build', '--locked', '--release', '-p', 'ioc-shadi-identity',
                        '--target-dir', str(target)], cwd=repo, check=True)
    return str(identity)


def build_controller(repo, directory):
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(directory, 0o700)
    binary, candidate = directory / 'ioc-operator', directory / 'ioc-operator.pending'
    try:
        subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', '-o', str(candidate), './cmd/ioc-operator'], cwd=repo / 'backend', check=True)
        digest = hashlib.sha256(candidate.read_bytes()).hexdigest()
        if binary.is_file() and hashlib.sha256(binary.read_bytes()).hexdigest() == digest:
            candidate.unlink()
        else:
            os.replace(candidate, binary)
        return digest
    finally:
        candidate.unlink(missing_ok=True)


def docker_engine_id():
    result = subprocess.run(['docker', 'info', '--format', '{{.ID}}'], capture_output=True, text=True, check=True, timeout=15)
    value = result.stdout.strip()
    if not value or len(value) > 256 or any(char.isspace() for char in value):
        raise ValueError('Docker did not return an authoritative engine identity')
    return value


def controller_environment(directory):
    environment = os.environ | {'PATH': str(directory / 'shadi-tools' / 'release') + os.pathsep + os.environ.get('PATH', '')}
    environment.pop('GITHUB_TOKEN', None)
    if not environment.get('DOCKER_CONTEXT') and not environment.get('DOCKER_HOST'):
        selected = subprocess.run(['docker', 'context', 'show'], capture_output=True, text=True, check=True, timeout=15).stdout.strip()
        if not selected or any(char.isspace() for char in selected):
            raise ValueError('Docker did not resolve a stable context')
        environment['DOCKER_CONTEXT'] = selected
    return environment


def start(repo, directory, setup_path, timeout, readiness=None, success_label=None, preserve_on_failure=False, binary_sha=None, engine_id=None, selected=None, prepare_identity=True):
    directory.mkdir(parents=True, exist_ok=True)
    os.chmod(directory, 0o700)
    setup = json.loads(setup_path.read_text())
    configs = installations(setup)
    previous_revision = {}
    for item in configs:
        try:
            previous_revision[item["installation"]] = json.loads((Path(item["output_directory"]) / "control" / "control.json").read_text())["revision"]
        except (OSError, ValueError, KeyError, TypeError):
            previous_revision[item["installation"]] = 0
    binary = directory / "ioc-operator"
    binary_sha = binary_sha or build_controller(repo, directory)
    relevant = configs if selected is None else [item for item in configs if Path(item['output_directory']).parent == Path(selected['output_directory']).parent]
    tool_error = None
    if prepare_identity:
        try:
            missing_identity = [item for item in relevant if item.get('adapter') == 'shadi' and not item.get('identity_binary')]
            if missing_identity:
                identity = prepare_identity_tool(repo, directory)
                for item in missing_identity:
                    item['identity_binary'] = identity
                if 'deployments' not in setup:
                    atomic_document(setup_path, setup)
            for item in relevant:
                if item.get('adapter') == 'shadi' and not Path(item['identity_binary']).is_file():
                    raise ValueError('trusted host identity helper is unavailable')
        except (OSError, ValueError, subprocess.SubprocessError):
            if not preserve_on_failure:
                raise
            tool_error = 'Selected trusted identity helper is unavailable; shared controller continues reconciling healthy installations'
    engine_id = engine_id or docker_engine_id()
    environment = controller_environment(directory)
    stop(directory)
    argv = [str(binary), "--platform=docker", "--setup=" + str(setup_path)]
    log_path = directory / "controller.log"
    with log_path.open("ab") as log:
        log_offset = log.tell()
        os.chmod(log_path, 0o600)
        process = subprocess.Popen(argv, cwd=repo, stdin=subprocess.DEVNULL, stdout=log,
                                   stderr=subprocess.STDOUT, start_new_session=True, env=environment)
    receipt_path = directory / "controller-process.json"
    receipt_path.write_text(json.dumps({"pid": process.pid, "argv": argv, "installations": configs,
        'binary_sha256': binary_sha, 'docker_engine_id': engine_id}))
    os.chmod(receipt_path, 0o600)
    deadline = time.monotonic() + timeout
    try:
        if tool_error is not None:
            raise RuntimeError(tool_error)
        while time.monotonic() < deadline:
            if process.poll() is not None:
                raise RuntimeError(f"controller exited; see {log_path}")
            ready = active(setup, previous_revision if "installations" in setup or 'deployments' in setup else previous_revision.get(setup["installation"], 0))
            if not configs:
                with log_path.open("rb") as log:
                    log.seek(log_offset)
                    output = log.read()
                    ready = b"phase=Retired" in output or b'"phase":"Retired"' in output
            if readiness is not None:
                ready = readiness()
            if ready:
                print("Adapter setup " + (success_label or ("Active" if configs else "Retired")) + "; controller watches deployment IDs and connections")
                return
            time.sleep(0.5)
        raise RuntimeError(f"controller did not activate before timeout; see {log_path}")
    except BaseException:
        if preserve_on_failure and process.poll() is None:
            # A selected MAS can remain Pending while unrelated workers are
            # healthy. The shared supervisor keeps reconciling both.
            raise
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=12)
            except subprocess.TimeoutExpired:
                pass
        if process.poll() is not None:
            receipt_path.unlink(missing_ok=True)
        raise


def process_running(directory, manifest):
    receipt_path = directory / 'controller-process.json'
    if not receipt_path.exists():
        return False
    receipt = json.loads(receipt_path.read_text())
    argv = receipt.get('argv')
    if not isinstance(argv, list) or len(argv) != 3 or argv[2] != '--setup=' + str(manifest):
        raise ValueError('controller receipt belongs to another enrollment inventory')
    return is_owned_process(receipt)


def await_condition(directory, manifest, condition, timeout):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if not process_running(directory, manifest):
            raise RuntimeError('shared controller exited; inspect its private log')
        if condition():
            return
        time.sleep(.2)
    raise RuntimeError('deployment did not reach verified state before timeout; inspect private controller log')


def current_revision(entry, read_json=None):
    try:
        read_json = read_json or (lambda path: json.loads(path.read_text()))
        effective = installations({'version': 1, 'deployments': [entry]})[0]
        return read_json(Path(effective['output_directory']) / 'control/control.json')['revision']
    except (OSError, ValueError, KeyError, TypeError):
        return 0


def enrollment_ready(root, entry, minimum, read_json=None):
    """Require the desired compiled context before accepting its Active lease."""
    try:
        read_json = read_json or (lambda path: json.loads(path.read_text()))
        owner = load_environment([entry['environment_file']])
        current = installations({'version': 1, 'deployments': [entry]})[0]
        adapter = owner.get('RUNTIME_ADAPTER')
        if adapter not in ('envoy', 'shadi', 'openshell'):
            return False
        invocation = Path(entry.get('invocation_directory', entry['project_directory']))
        def resolve(value, base):
            path = Path(value)
            return os.path.normpath(str(path if path.is_absolute() else base / path))
        files = entry['files']
        recipe = files[-1]
        if 'COMPOSE_FILE' in owner:
            separator = owner.get('COMPOSE_PATH_SEPARATOR') or os.pathsep
            if len(separator) != 1 or not owner['COMPOSE_FILE']:
                return False
            files = [resolve(value, invocation) for value in owner['COMPOSE_FILE'].split(separator)]
        files = [value for value in files if value != recipe] + [recipe]
        env_files = entry['env_files']
        if 'COMPOSE_ENV_FILES' in owner:
            env_files = [resolve(value, invocation) for value in owner['COMPOSE_ENV_FILES'].split(',')] if owner['COMPOSE_ENV_FILES'] else []
        env_files = [value for value in env_files if value != entry['environment_file']] + [entry['environment_file']]
        identity = resolve(owner['RUNTIME_IDENTITY_FILE'], Path(entry['environment_file']).parent) if owner.get('RUNTIME_IDENTITY_FILE') else entry['identity_file']
        expected = {'installation': current['installation'], 'adapter': adapter,
            'project': owner.get('COMPOSE_PROJECT_NAME', entry['project']), 'project_directory': entry['project_directory'],
            'files': files, 'env_files': env_files, 'identity_file': identity, 'output_directory': current['output_directory']}
        peers = envoy_ingress_peers(owner)
        if peers:
            expected['envoy_trusted_ingress_peers'] = peers
        journal = read_json(root / 'supervisor/installations.json')
        if journal.get('version') != 1 or not any(all(record.get(key) == value for key, value in expected.items())
                for record in (journal.get('configurations') or [])):
            return False
        return active(current, minimum, read_json)
    except (OSError, ValueError, KeyError, TypeError):
        return False


def enroll(repo, root, entry, timeout):
    directory = root / 'controller'
    with enrollment_lock(root):
        manifest = root / 'deployments.json'
        running = process_running(directory, manifest)
        engine = docker_engine_id()
        receipt = json.loads((directory / 'controller-process.json').read_text()) if running else {}
        if running and receipt.get('docker_engine_id') not in (None, engine):
            raise ValueError('this private state belongs to another Docker engine')
        # Compilation failure leaves the old desired inventory and process intact.
        digest = build_controller(repo, directory)
        minimum = current_revision(entry)
        manifest, _ = update_enrollment(root, entry)
        condition = lambda: enrollment_ready(root, entry, minimum)
        if not running or receipt.get('binary_sha256') != digest or receipt.get('docker_engine_id') != engine:
            start(repo, directory, manifest, timeout, readiness=condition, preserve_on_failure=True, binary_sha=digest, engine_id=engine, selected=entry)
            return
        # Existing supervisors watch the atomic inventory. Do not interrupt
        # healthy, unrelated MAS workers simply to enroll another deployment.
        if load_environment([entry['environment_file']]).get('RUNTIME_ADAPTER') == 'shadi':
            if not load_environment([entry['environment_file']]).get('SHADI_IDENTITY_BINARY'):
                prepare_identity_tool(repo, directory)
    await_condition(directory, manifest, condition, timeout)
    print('Adapter setup Active; existing installation workers retained')


def contexts_retired(root, anchors, read_json=None):
    try:
        read_json = read_json or (lambda path: json.loads(path.read_text()))
        journal = read_json(root / 'supervisor/installations.json')
        if journal.get('version') != 1 or not isinstance(journal.get('configurations'), (list, type(None))) or not isinstance(journal.get('pending_retirement'), (list, type(None))):
            return False
        if 'configurations' not in journal or 'pending_retirement' not in journal:
            return False
        records = [*(journal['configurations'] or []), *(journal['pending_retirement'] or [])]
        return all(Path(item['output_directory']).parent not in anchors for item in records)
    except (OSError, ValueError, KeyError, TypeError):
        return False


def unenroll(repo, root, environment_file, invocation_directory, timeout):
    directory = root / 'controller'
    with enrollment_lock(root):
        path = root / 'deployments.json'
        inventory = json.loads(path.read_text()) if path.exists() else {'deployments': []}
        candidates = [entry for entry in inventory['deployments'] if entry['environment_file'] == str(environment_file.resolve())]
        cwd = invocation_directory.resolve()
        try:
            owner = load_environment([environment_file])
        except (OSError, ValueError):
            owner = {}
        native_file = owner.get('COMPOSE_FILE', os.environ.get('COMPOSE_FILE', ''))
        if native_file:
            separator = owner.get('COMPOSE_PATH_SEPARATOR') or os.environ.get('COMPOSE_PATH_SEPARATOR') or os.pathsep
            if len(separator) != 1:
                raise ValueError('invalid native Compose file selector')
            first = Path(native_file.split(separator)[0])
            project = (first if first.is_absolute() else cwd / first).resolve().parent
        else:
            project = cwd
        exact = [entry for entry in candidates if Path(entry['project_directory']) == project]
        scoped = [entry for entry in candidates if cwd.is_relative_to(Path(entry['project_directory']))]
        if len(exact) == 1:
            selected = exact[0]
        elif len(scoped) == 1:
            selected = scoped[0]
        elif len(candidates) == 1:
            selected = candidates[0]
        elif not candidates:
            print('Deployment is not enrolled; unrelated installations retained')
            return
        else:
            raise ValueError('several enrolled projects use this env; run down from the exact application directory')
        manifest, removed = update_enrollment(root, selected, remove=True)
        if not removed:
            print('Deployment is not enrolled; unrelated installations retained')
            return
        anchors = {Path(entry['output_directory']).parent for entry in removed}
        condition = lambda: contexts_retired(root, anchors)
        if not process_running(directory, manifest):
            start(repo, directory, manifest, timeout, readiness=condition, success_label='Retired', preserve_on_failure=True, prepare_identity=False)
            return
    await_condition(directory, manifest, condition, timeout)
    print('Deployment retired; unrelated installations and application data retained')


def status_records(root, read_json=None, manifest=None):
    read_json = read_json or (lambda path: json.loads(path.read_text()))
    path = root / 'deployments.json'
    inventory = manifest if manifest is not None else (read_json(path) if path.exists() else {'deployments': []})
    try:
        journal = read_json(root / 'supervisor/installations.json')
        known = journal.get('configurations') or []
    except (OSError, ValueError, TypeError):
        known = []
    result = []
    for entry in inventory['deployments']:
        anchor = Path(entry['output_directory']).parent
        observed = next((record for record in known if Path(record['output_directory']).parent == anchor), None)
        try:
            owner = load_environment([entry['environment_file']])
            valid = Path(entry['environment_file']).is_file() and owner.get('RUNTIME_ADAPTER') in ('envoy', 'shadi', 'openshell')
        except (OSError, ValueError):
            owner, valid = {}, False
        current = observed or entry
        result.append({'project': current['project'], 'installation': current['installation'],
            'desired_project': owner.get('COMPOSE_PROJECT_NAME') or entry['project'],
            'desired_installation': owner.get('RUNTIME_INSTALLATION_ID') or entry['installation'],
            'installation_env_valid': valid, 'active': valid and enrollment_ready(root, entry, 0, read_json)})
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["capture", "enroll", "unenroll", "status", "logs", "start", "stop"])
    parser.add_argument("--repo", required=True, type=Path)
    parser.add_argument("--directory", type=Path)
    parser.add_argument('--environment', type=Path)
    parser.add_argument('--invocation-directory', type=Path, default=Path.cwd())
    parser.add_argument('--state-directory', type=Path)
    parser.add_argument('--context', type=Path)
    parser.add_argument("--setup", type=Path)
    parser.add_argument("--timeout", default=180, type=int)
    args = parser.parse_args()
    try:
        if args.timeout <= 0:
            raise ValueError('timeout must be positive')
        if args.action == 'capture':
            if args.environment is None:
                raise ValueError('installation environment is required')
            components = {}
            root, entry = capture_context(args.repo, args.environment, args.invocation_directory, args.state_directory, components)
            print(json.dumps({'state_directory': str(root), 'deployment': entry, 'components': components}))
        elif args.action == 'enroll':
            if args.context is None:
                raise ValueError('private captured context is required')
            context = json.loads(args.context.read_text())
            from native_storage import NativeController
            root = Path(context['state_directory'])
            NativeController(args.repo.resolve(), root, sys.modules[__name__], recover_virgin=True).enroll(context['deployment'], args.timeout)
        elif args.action in ('unenroll', 'status', 'logs'):
            if args.environment is None:
                raise ValueError('installation environment is required')
            environment = args.environment.resolve()
            try:
                owner = load_environment([environment]) if args.state_directory is None else {}
            except (OSError, ValueError):
                owner = {}
            root = Path(args.state_directory or owner.get('RUNTIME_STATE_DIRECTORY') or environment.parent / '.ioc-runtime').resolve()
            from native_storage import NativeController, StateReader, LOCATOR
            native = (root / LOCATOR).is_file()
            if not native:
                # A lost locator must not turn durable native inventory into an
                # apparently empty host deployment. Inspection checks ownership.
                NativeController(args.repo.resolve(), root, sys.modules[__name__])
            if args.action == 'unenroll':
                if native:
                    NativeController(args.repo.resolve(), root, sys.modules[__name__]).unenroll(environment, args.invocation_directory, args.timeout)
                else:
                    if (root / 'deployments.json').exists() or (root / 'controller/controller-process.json').exists():
                        raise ValueError('host development state requires explicit retirement before native enrollment')
                    print('Deployment is not enrolled; unrelated native installations retained')
            elif args.action == 'logs':
                if native:
                    reader = StateReader(root)
                    reader._inspect()
                    subprocess.run(['docker', 'logs', '--follow', '--tail', '100', reader.locator['container']], env=reader._environment(), check=True)

            else:
                if native:
                    reader = StateReader(root)
                    print(json.dumps({'storage': 'docker-volume', 'controller_running': reader.poll() is None,
                        'deployments': status_records(reader.backend_root, reader.read_json, reader.manifest())}))
                else:
                    print(json.dumps({'storage': 'docker-volume', 'controller_running': False, 'deployments': []}))
        elif args.action == "stop":
            if args.directory is None:
                raise ValueError('private controller directory is required')
            from native_storage import NativeController, LOCATOR
            root = args.directory.resolve().parent
            if (root / LOCATOR).is_file():
                NativeController(args.repo.resolve(), root, sys.modules[__name__]).stop()
            else:
                stop(args.directory.resolve())
        else:
            if not args.setup or args.directory is None:
                raise ValueError("start requires --setup and a positive timeout")
            start(args.repo.resolve(), args.directory.resolve(), args.setup.resolve(), args.timeout)
    except (OSError, ValueError, RuntimeError, KeyError, TypeError, subprocess.SubprocessError) as error:
        print(f"Adapter controller: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
