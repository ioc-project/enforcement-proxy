# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Generate the NOA installation fixture, never business policy or live decisions."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[4]
PINS = json.loads(Path(__file__).with_name('upstream.json').read_text())
GATEWAY = 'noa-demo'
GATEWAY_ID = 'ioc-noa-openshell'
ENDPOINT = 'https://host.docker.internal:18820'
CF_NETWORK = json.loads((ROOT / 'demos/docker-compose/noa/cf-contract.json').read_text())['project'] + '_default'
JOURNAL_SERVER = 'mediation-core'
JOURNAL_WRITER = 'spiffe://ioc-noa-openshell/journal/openshell-middleware'
JOURNAL_SERVER_OWNER = '65532:65532'


def journal_identity(value):
    uri = urlsplit(value.strip())
    return uri._replace(scheme=uri.scheme.lower(), netloc=uri.netloc.lower()).geturl()


def store(path, value, mode=0o600):
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    pending = path.with_suffix('.pending')
    with open(pending, 'w', opener=lambda name, flags: os.open(name, flags, mode)) as output:
        output.write(value)
    pending.chmod(mode)
    pending.replace(path)


def gateway_config(state, max_payload_bytes=65536):
    if type(max_payload_bytes) is not int or not 0 < max_payload_bytes <= 4 * 1024 * 1024:
        raise ValueError('MAX_MEDIATED_BODY_BYTES must be between 1 and 4194304 bytes')
    quote = lambda value: json.dumps(str(value))
    return f'''[openshell]
version = 2
[openshell.gateway]
compute_driver = "docker"
[openshell.gateway.auth]
allow_unauthenticated_users = false
[openshell.gateway.mtls_auth]
enabled = true
operator_enabled = false
[openshell.gateway.gateway_jwt]
signing_key_path = {quote(state / 'tls/jwt/signing.pem')}
public_key_path = {quote(state / 'tls/jwt/public.pem')}
kid_path = {quote(state / 'tls/jwt/kid')}
gateway_id = "{GATEWAY_ID}"
[[openshell.supervisor.middleware]]
name = "ioc-mediation"
grpc_endpoint = "https://host.docker.internal:15091"
tls_ca_cert_path = {quote(state / 'tls/ca.crt')}
audience = "urn:ioc:openshell:mediation"
binding_policy = "exact"
bindings = ["http_request_pre_credentials", "http_response_pre_return"]
timeout = "4s"
max_payload_bytes = {max_payload_bytes}
[openshell.drivers.docker]
sandbox_runtime_image = "{PINS['sandbox']}"
supervisor_image = "{PINS['supervisor']}"
image_pull_policy = "if_not_present"
supervisor_network_mode = "bridge"
grpc_endpoint = "{ENDPOINT}"
sandbox_label = "{GATEWAY_ID}"
app_armor_profile = "Unconfined"
'''


def installation_settings(env, state):
    return {
        'OPENSHELL_GATEWAY': GATEWAY, 'OPENSHELL_GATEWAY_ENDPOINT': ENDPOINT,
        'OPENSHELL_GATEWAY_ID': GATEWAY_ID, 'OPENSHELL_MIDDLEWARE_PORT': '15091',
        'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY': str(state / 'middleware-tls'),
        'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE': str(state / 'tls/jwt/public.pem'),
        'OPENSHELL_CLI_CONFIG_DIRECTORY': str(state / 'cli'),
        'OPENSHELL_MIDDLEWARE_AUDIENCE': 'urn:ioc:openshell:mediation',
        'OPENSHELL_MIDDLEWARE_NAME': 'ioc-mediation',
        'AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL': 'false',
        'AUDIT_JOURNAL_ADDRESS': JOURNAL_SERVER + ':8081',
        'BFF_GRPC_ALLOW_INSECURE_LOCAL': 'false',
        'AUDIT_JOURNAL_TLS_SERVER_NAME': JOURNAL_SERVER,
        'AUDIT_JOURNAL_WRITER_IDENTITIES': env.get('AUDIT_JOURNAL_WRITER_IDENTITIES') or JOURNAL_WRITER,
        'ENFORCEMENT_FAILURE_POSTURE': 'fail_closed',
        'OPENSHELL_MIDDLEWARE_TIMEOUT': '3s',
        'JOURNAL_TLS_DIRECTORY': env.get('JOURNAL_TLS_DIRECTORY') or str(ROOT / 'demos/docker-compose/noa/.local/journal'),
    }


class Installation:
    def __init__(self, state, env, images):
        self.state, self.env, self.images = state, env, images

    def run(self, *command, **kwargs):
        # The gateway has its own resolved Compose project. Inherited env-file
        # selection would reload CF's platform override after it was removed.
        environment = {key: value for key, value in self.env.items()
                       if key != 'DOCKER_DEFAULT_PLATFORM' and not key.startswith('COMPOSE_')}
        kwargs.setdefault('timeout', int(self.env.get('DEMO_COMMAND_TIMEOUT', '300')))
        return subprocess.run([str(item) for item in command], env=environment, cwd=ROOT, check=True, **kwargs)

    def compose(self, *command):
        return self.run('docker', 'compose', '-p', 'ioc-noa-openshell-installation',
                        '-f', self.state / 'gateway.compose.json', *command)

    def crypto(self, script, *arguments, root=False, read_only_journal=False):
        journal = Path(self.env.get('JOURNAL_TLS_DIRECTORY') or self.state / 'journal')
        if read_only_journal:
            # Validation must not let Docker create an absent native state directory as root.
            mounts = ['--mount', f'type=bind,src={journal},dst={journal},readonly']
        else:
            mounts = ['-v', f'{self.state}:{self.state}']
            if not journal.is_relative_to(self.state):
                journal.mkdir(parents=True, exist_ok=True, mode=0o700)
                mounts += ['-v', f'{journal}:{journal}']
        return self.run('docker', 'run', '--rm', '--user', '0:0' if root else f'{os.getuid()}:{os.getgid()}',
            *mounts, '--entrypoint', '/bin/sh', self.images['OPERATOR_DOCKER_IMAGE'],
            '-ec', script, 'setup', *arguments, capture_output=True, text=True)

    def leaf(self, directory, ca, name, san, purpose, *, owner=''):
        directory.mkdir(exist_ok=True, mode=0o700)
        profile = json.dumps({'name': name, 'san': san, 'purpose': purpose}, sort_keys=True)
        previous = directory / 'profile.json'
        reuse = previous.is_file() and previous.read_text() == profile
        store(directory / 'extensions.cnf', '[leaf]\nbasicConstraints=critical,CA:FALSE\n'
            'keyUsage=critical,digitalSignature,keyEncipherment\nsubjectKeyIdentifier=hash\n'
            f'authorityKeyIdentifier=keyid,issuer\nextendedKeyUsage={purpose}\nsubjectAltName={san}\n')
        shutil.copyfile(ca / 'ca.crt', directory / 'ca.crt')
        # Reuse only a valid matching leaf/key under the current signer. Upstream may refresh its CA.
        self.crypto('''set -eu
umask 077
directory=$1; ca=$2; name=$3; purpose=$4; reuse=$5; owner=$6
valid_leaf() {
    [ "$reuse" = true ] && [ -s "$directory/tls.crt" ] && [ -s "$directory/tls.key" ] || return 1
    openssl verify -x509_strict -purpose "$purpose" -CAfile "$ca/ca.crt" "$directory/tls.crt" || return 1
    openssl x509 -checkend 3600 -noout -in "$directory/tls.crt" || return 1
    if [ "$purpose" = sslserver ]; then
        openssl x509 -checkhost "$name" -noout -in "$directory/tls.crt" || return 1
    fi
    openssl x509 -pubkey -noout -in "$directory/tls.crt" -out "$directory/cert.pub" || return 1
    openssl pkey -in "$directory/tls.key" -pubout -out "$directory/key.pub" || return 1
    cmp -s "$directory/cert.pub" "$directory/key.pub"
}
if ! valid_leaf; then
    openssl req -new -newkey rsa:2048 -nodes -subj "/CN=$name" -keyout "$directory/next.key" -out "$directory/request.csr"
    openssl x509 -req -in "$directory/request.csr" -CA "$ca/ca.crt" -CAkey "$ca/ca.key" -set_serial "0x$(openssl rand -hex 16)" -days 30 -extfile "$directory/extensions.cnf" -extensions leaf -out "$directory/next.crt"
    mv -f "$directory/next.key" "$directory/tls.key"
    mv -f "$directory/next.crt" "$directory/tls.crt"
fi
chmod 600 "$directory/tls.key"
chmod 644 "$directory/tls.crt" "$directory/ca.crt"
if [ -n "$owner" ]; then
    chmod 755 "$directory"
    chown "$owner" "$directory/tls.key"
fi
''', directory, ca, name, 'sslserver' if purpose == 'serverAuth' else 'sslclient',
            str(reuse).lower(), owner, root=bool(owner))
        store(previous, profile)

    def validate_journal_writer(self):
        ca = Path(self.env.get('JOURNAL_TLS_DIRECTORY') or self.state / 'journal')
        bundle = [ca / role / name for role in ('server', 'client') for name in ('ca.crt', 'tls.crt', 'tls.key')]
        allowed = {journal_identity(value) for value in
                   (self.env.get('AUDIT_JOURNAL_WRITER_IDENTITIES') or JOURNAL_WRITER).split(',') if value.strip()}
        if any(path.exists() for path in bundle) and not (ca / 'ca.key').exists():
            if not all(path.is_file() for path in bundle) or not self.env.get('AUDIT_JOURNAL_WRITER_IDENTITIES'):
                raise ValueError('Existing shared journal trust must be complete with explicit writer identities')
            output = self.crypto('openssl x509 -in "$1/client/tls.crt" -noout -ext subjectAltName', ca,
                                 root=True, read_only_journal=True)
            identities = {journal_identity(uri) for uri in re.findall(r'URI:([^,\s]+)', output.stdout)}
        else:
            identities = {JOURNAL_WRITER}
        if not allowed & identities:
            raise ValueError('Journal client URI SAN must match AUDIT_JOURNAL_WRITER_IDENTITIES; '
                             'include ' + JOURNAL_WRITER + ' for generated credentials or supply matching shared trust')
        return ca

    def journal(self):
        ca = self.validate_journal_writer()
        ca.mkdir(parents=True, exist_ok=True, mode=0o700)
        if not (ca / 'ca.key').exists() and (ca / 'client/tls.crt').exists():
            # Existing operator-owned trust is verified, never silently reissued.
            self.crypto('''set -eu
for role in server client; do
    purpose=sslclient; [ "$role" != server ] || purpose=sslserver
    openssl verify -x509_strict -purpose "$purpose" -CAfile "$1/$role/ca.crt" "$1/$role/tls.crt"
    openssl x509 -checkend 3600 -noout -in "$1/$role/tls.crt"
    cert=$(openssl x509 -pubkey -noout -in "$1/$role/tls.crt")
    key=$(openssl pkey -in "$1/$role/tls.key" -pubout)
    [ "$cert" = "$key" ]
done
openssl x509 -checkhost mediation-core -noout -in "$1/server/tls.crt"
openssl verify -x509_strict -purpose sslclient -CAfile "$1/server/ca.crt" "$1/client/tls.crt"
''', ca, root=True, read_only_journal=True)
            return
        self.crypto('''set -eu
umask 077
if [ ! -e "$1/ca.crt" ] && [ ! -e "$1/ca.key" ]; then
    openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj '/CN=NOA journal CA' -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign -keyout "$1/ca.key" -out "$1/ca.crt"
fi
openssl verify -x509_strict -CAfile "$1/ca.crt" "$1/ca.crt"
openssl x509 -checkend 3600 -noout -in "$1/ca.crt"
openssl x509 -pubkey -noout -in "$1/ca.crt" -out "$1/cert.pub"
openssl pkey -in "$1/ca.key" -pubout -out "$1/key.pub"
cmp -s "$1/cert.pub" "$1/key.pub"
chmod 600 "$1/ca.key"
''', ca)
        self.leaf(ca / 'server', ca, JOURNAL_SERVER, 'DNS:' + JOURNAL_SERVER, 'serverAuth', owner=JOURNAL_SERVER_OWNER)
        self.leaf(ca / 'client', ca, 'openshell-middleware', 'URI:' + JOURNAL_WRITER, 'clientAuth')

    def prepare(self):
        state = self.state
        configuration = gateway_config(state, int(self.env.get('MAX_MEDIATED_BODY_BYTES', '65536')))
        self.validate_journal_writer()
        state.mkdir(parents=True, exist_ok=True, mode=0o700)
        certs = state / 'tls'
        # Upstream generates its own mTLS bundle and Ed25519 sandbox/extension signer.
        self.run('docker', 'run', '--rm', '--user', f'{os.getuid()}:{os.getgid()}',
                 '-v', f'{state}:{state}', PINS['gateway'], 'generate-certs', '--output-dir', certs,
                 '--server-san', 'host.docker.internal', '--server-san', 'host.openshell.internal',
                 '--server-san', 'noa-openshell-gateway')
        tls = state / 'middleware-tls'
        self.leaf(tls, certs, 'host.docker.internal',
            'DNS:openshell-middleware,DNS:host.docker.internal,DNS:localhost,IP:127.0.0.1', 'serverAuth')
        mtls = state / 'cli/openshell/gateways' / GATEWAY / 'mtls'
        mtls.mkdir(parents=True, exist_ok=True, mode=0o700)
        for source, name in ((certs / 'ca.crt', 'ca.crt'), (certs / 'client/tls.crt', 'tls.crt'),
                             (certs / 'client/tls.key', 'tls.key')):
            shutil.copyfile(source, mtls / name)
            (mtls / name).chmod(0o600)
        store(state / 'gateway.toml', configuration)
        self.journal()
        # This is NVIDIA's own gateway lifecycle metadata, not another audit/policy store.
        services = {
            'gateway': {'image': PINS['gateway'], 'user': '0',
                'command': ['--bind-address', '0.0.0.0', '--port', '18820', '--health-port', '18821'],
                'ports': ['0.0.0.0:18820:18820', '127.0.0.1:18821:18821'],
                'extra_hosts': ['host.docker.internal:host-gateway'],
                'networks': {'default': {}, 'cf': {'aliases': ['noa-openshell-gateway']}},
                'volumes': ['/var/run/docker.sock:/var/run/docker.sock', f'{state}:{state}'],
                'environment': {'OPENSHELL_GATEWAY_CONFIG': str(state / 'gateway.toml'),
                    'OPENSHELL_DB_URL': f'sqlite:{state}/gateway.db?mode=rwc',
                    'OPENSHELL_LOCAL_TLS_DIR': str(certs), 'XDG_DATA_HOME': str(state / 'gateway-data'), 'HOME': str(state)}}}
        store(state / 'gateway.compose.json', json.dumps({'services': services,
            'networks': {'cf': {'external': True, 'name': CF_NETWORK}}}))
        bootstrap = state / 'bootstrap'
        bootstrap.mkdir(exist_ok=True, mode=0o700)
        (state / 'inactive-control').mkdir(exist_ok=True, mode=0o700)
        store(bootstrap / 'config.json', json.dumps({'gateway_id': GATEWAY_ID,
            'audience': 'urn:ioc:openshell:mediation', 'public_key_file': '/run/openshell-trust/gateway-public.pem',
            'activation': {'path': '/etc/ioc/control/control.json', 'epoch': 'bootstrap', 'generation': 'bootstrap'},
            'sandboxes': []}))
        store(state / 'bootstrap.compose.json', json.dumps({'services': {'openshell-middleware': {'volumes': [
            f'{bootstrap}:/run/openshell:ro', f'{state / "inactive-control"}:/etc/ioc/control:ro',
            f'{certs / "jwt/public.pem"}:/run/openshell-trust/gateway-public.pem:ro']}}}))

    def start_gateway(self):
        self.compose('up', '-d', '--no-build', '--pull', 'never', 'gateway')
        state = self.state
        # The runtime client later copies this protected XDG tree to its private tmpfs.
        metadata = state / 'cli/openshell/gateways' / GATEWAY / 'metadata.json'
        if not metadata.exists():
            self.run('docker', 'run', '--rm', '--user', f'{os.getuid()}:{os.getgid()}',
                     '--network', CF_NETWORK,
                     '--add-host', 'host.docker.internal:host-gateway', '-v', f'{state / "cli"}:/run/openshell-cli',
                     '-e', 'XDG_CONFIG_HOME=/run/openshell-cli', '--entrypoint', 'openshell',
                     self.images['OPERATOR_DOCKER_IMAGE'], 'gateway', 'add', ENDPOINT, '--local', '--name', GATEWAY)

    def down(self):
        if (self.state / 'gateway.compose.json').is_file():
            self.compose('rm', '--stop', '--force', 'gateway')
