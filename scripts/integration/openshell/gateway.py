# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Owner fixture for an authenticated pinned NVIDIA gateway; no demo imports."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import time

ROOT = Path(__file__).resolve().parents[3]
PINS = json.loads(Path(__file__).with_name('upstream.json').read_text())


def run(*args, timeout=120, check=True):
    env = {k: v for k, v in os.environ.items() if not k.startswith('COMPOSE_') and k != 'DOCKER_DEFAULT_PLATFORM'}
    result = subprocess.run([str(a) for a in args], cwd=ROOT, env=env, text=True,
                            capture_output=True, timeout=timeout)
    if check and result.returncode:
        raise RuntimeError(f'{args[0]} failed: {result.stderr[-2000:]}')
    return result


def write(path, value, mode=0o600):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(value)
    path.chmod(mode)


class Gateway:
    def __init__(self, directory, project, operator, ports):
        self.directory, self.project, self.operator = directory, project, operator
        self.port, self.health_port, self.middleware_port = ports
        self.name = project
        self.endpoint = 'https://host.docker.internal:' + str(self.port)
        self.images = {}
        self.prepared = False
        self.available = False

    def compose(self, *args, check=True):
        return run('docker', 'compose', '-p', self.project + '-gateway', '-f',
                   self.directory / 'gateway.json', *args, check=check)

    def tool(self, entrypoint, *args, image=None, user=None):
        return run('docker', 'run', '--rm', '--user', user or f'{os.getuid()}:{os.getgid()}',
                   '-v', f'{self.directory}:{self.directory}', '--entrypoint', entrypoint,
                   image or self.operator, *args)

    def cli(self, *args, check=True):
        return run('docker', 'run', '--rm', '--user', f'{os.getuid()}:{os.getgid()}',
                   '--network', self.project + '_default', '--add-host', 'host.docker.internal:host-gateway',
                   '-v', f'{self.directory / "cli"}:/run/openshell-cli',
                   '-e', 'XDG_CONFIG_HOME=/run/openshell-cli', '--entrypoint', 'openshell', self.operator,
                   *(() if args[:2] == ('gateway', 'add') else ('--gateway', self.name)), *args, check=check)

    def prepare(self):
        arch = run('docker', 'info', '--format', '{{.Architecture}}').stdout.strip()
        arch = {'aarch64': 'arm64', 'x86_64': 'amd64'}.get(arch, arch)
        assert arch in ('amd64', 'arm64'), 'Unsupported native Docker architecture'
        self.directory.mkdir(parents=True, exist_ok=True)
        for key in ('gateway', 'supervisor', 'sandbox'):
            manifest = json.loads(run('docker', 'buildx', 'imagetools', 'inspect', PINS[key],
                                      '--format', '{{json .Manifest}}').stdout)
            children = [m['digest'] for m in manifest['manifests']
                        if m.get('platform', {}).get('architecture') == arch and m['platform'].get('os') == 'linux']
            assert len(children) == 1, 'Pinned index has no unique native image'
            self.images[key] = PINS[key].split('@')[0] + '@' + children[0]
            run('docker', 'pull', self.images[key])
        tls = self.directory / 'tls'
        self.tool('openshell-gateway', 'generate-certs', '--output-dir', tls,
                  '--server-san', 'host.docker.internal', '--server-san', 'host.openshell.internal',
                  image=self.images['gateway'])
        leaf = self.directory / 'middleware-tls'
        leaf.mkdir(mode=0o700)
        shutil.copyfile(tls / 'ca.crt', leaf / 'ca.crt')
        write(leaf / 'extensions.cnf', '[leaf]\nbasicConstraints=critical,CA:FALSE\n'
              'keyUsage=critical,digitalSignature,keyEncipherment\nsubjectKeyIdentifier=hash\n'
              'authorityKeyIdentifier=keyid,issuer\nextendedKeyUsage=serverAuth\n'
              'subjectAltName=DNS:host.docker.internal,DNS:localhost,DNS:openshell-middleware,IP:127.0.0.1\n')
        self.tool('openssl', 'req', '-new', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=host.docker.internal',
                  '-keyout', leaf / 'tls.key', '-out', leaf / 'request.csr')
        self.tool('openssl', 'x509', '-req', '-in', leaf / 'request.csr', '-CA', tls / 'ca.crt',
                  '-CAkey', tls / 'ca.key', '-set_serial', '1', '-days', '1',
                  '-extfile', leaf / 'extensions.cnf', '-extensions', 'leaf', '-out', leaf / 'tls.crt')
        (leaf / 'tls.key').chmod(0o600)
        mtls = self.directory / 'cli/openshell/gateways' / self.name / 'mtls'
        mtls.mkdir(parents=True, mode=0o700)
        for source, name in [(tls / 'ca.crt', 'ca.crt'), (tls / 'client/tls.crt', 'tls.crt'),
                             (tls / 'client/tls.key', 'tls.key')]:
            shutil.copyfile(source, mtls / name)
            (mtls / name).chmod(0o600)
        quote = lambda value: json.dumps(str(value))
        config = f'''[openshell]
version = 2
[openshell.gateway]
compute_driver = "docker"
[openshell.gateway.auth]
allow_unauthenticated_users = false
[openshell.gateway.mtls_auth]
enabled = true
operator_enabled = false
[openshell.gateway.gateway_jwt]
signing_key_path = {quote(tls / 'jwt/signing.pem')}
public_key_path = {quote(tls / 'jwt/public.pem')}
kid_path = {quote(tls / 'jwt/kid')}
gateway_id = "{self.name}"
[[openshell.supervisor.middleware]]
name = "ioc-mediation"
grpc_endpoint = "https://host.docker.internal:{self.middleware_port}"
tls_ca_cert_path = {quote(tls / 'ca.crt')}
audience = "urn:ioc:openshell:mediation"
binding_policy = "exact"
bindings = ["http_request_pre_credentials", "http_response_pre_return"]
timeout = "4s"
max_payload_bytes = 65536
[openshell.drivers.docker]
sandbox_runtime_image = "{self.images['sandbox']}"
supervisor_image = "{self.images['supervisor']}"
image_pull_policy = "if_not_present"
supervisor_network_mode = "bridge"
grpc_endpoint = "{self.endpoint}"
sandbox_label = "{self.name}"
app_armor_profile = "Unconfined"
'''
        write(self.directory / 'gateway.toml', config)
        gateway = {'image': self.images['gateway'], 'user': '0',
                   'command': ['--bind-address', '0.0.0.0', '--port', '18820', '--health-port', '18821'],
                   'ports': [f'0.0.0.0:{self.port}:18820', f'127.0.0.1:{self.health_port}:18821'],
                   'extra_hosts': ['host.docker.internal:host-gateway'],
                   'volumes': ['/var/run/docker.sock:/var/run/docker.sock', f'{self.directory}:{self.directory}'],
                   'environment': {'OPENSHELL_GATEWAY_CONFIG': str(self.directory / 'gateway.toml'),
                                   'OPENSHELL_DB_URL': f'sqlite:{self.directory}/gateway.db?mode=rwc',
                                   'OPENSHELL_LOCAL_TLS_DIR': str(tls), 'HOME': str(self.directory),
                                   'XDG_DATA_HOME': str(self.directory / 'data')}}
        write(self.directory / 'gateway.json', json.dumps({'services': {'gateway': gateway},
              'networks': {'default': {'external': True, 'name': self.project + '_default'}}}))
        self.prepared = True

    def start(self):
        self.compose('up', '-d', '--no-build', '--pull', 'never')
        self.cli('gateway', 'add', self.endpoint, '--local', '--name', self.name)
        deadline = time.monotonic() + 60
        while True:
            result = self.cli('sandbox', 'list', '--output', 'json', check=False)
            if not result.returncode:
                break
            assert time.monotonic() < deadline, 'Authenticated native gateway did not become ready'
            time.sleep(1)
        self.available = True

    def inventory(self):
        value = json.loads(self.cli('sandbox', 'list', '--output', 'json', '--page-size', '1000').stdout)
        assert not value.get('next_page_token'), 'Incomplete native sandbox inventory'
        return value.get('sandboxes', [])

    def settings(self):
        return {'OPENSHELL_GATEWAY': self.name, 'OPENSHELL_GATEWAY_ENDPOINT': self.endpoint,
                'OPENSHELL_GATEWAY_ID': self.name, 'OPENSHELL_MIDDLEWARE_PORT': str(self.middleware_port),
                'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY': str(self.directory / 'middleware-tls'),
                'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE': str(self.directory / 'tls/jwt/public.pem'),
                'OPENSHELL_CLI_CONFIG_DIRECTORY': str(self.directory / 'cli'),
                'OPENSHELL_MIDDLEWARE_AUDIENCE': 'urn:ioc:openshell:mediation',
                'OPENSHELL_MIDDLEWARE_NAME': 'ioc-mediation', 'OPENSHELL_MIDDLEWARE_TIMEOUT': '3s'}
