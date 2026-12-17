# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Prepare disposable infrastructure for the portable CLI demos on Docker Desktop."""
import argparse
import base64
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import secrets
import shlex
import subprocess
import time

import yaml

ROOT = Path(__file__).resolve().parents[1]


def fixture(source):
    path = ROOT / source
    spec = importlib.util.spec_from_file_location(path.stem, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


istio_charts = fixture('scripts/lib/istio_charts.py')
openshell_runtime = fixture('qualification/mini-kube/noa/runtime/openshell_runtime.py')
gateway = fixture('qualification/docker-compose/noa/openshell/setup.py')


def run(*args, stdin=None, timeout=360):
    return subprocess.check_output(args, input=stdin, text=True, timeout=timeout)


def settings(path, values):
    path.write_text(''.join(f'export {key}={shlex.quote(str(value))}\n' for key, value in values.items()))
    print(f'Environment written to {path}')


def bootstrap_gateway(state, network, operator, middleware):
    # Start an inactive extension only for the authenticated gateway handshake.
    # The CLI will start its own middleware on the same port during enrollment.
    if not os.getenv('IOC_CF_ENFORCEMENT_ADDRESS'):
        raise ValueError('set IOC_CF_ENFORCEMENT_ADDRESS for the development CF')
    run('docker', 'network', 'inspect', network)
    prefix = 'ioc-qa-' + secrets.token_hex(5)
    env = dict(os.environ, DEMO_CONTAINER_PREFIX=prefix)
    ins = gateway.Installation(state, env, {'OPERATOR_DOCKER_IMAGE': operator},
                               network=network, project=prefix)
    exported = gateway.installation_settings(env, state)
    env.update(exported, CF_ENFORCEMENT_ADDRESS=env['IOC_CF_ENFORCEMENT_ADDRESS'],
               CF_ENFORCEMENT_ALLOW_PLAINTEXT='true', MAX_MEDIATED_BODY_BYTES='65536',
               AUDIT_CAPTURE_MAX_BYTES='4096', AUDIT_REDACT_PATTERNS='[]',
               OPENSHELL_MIDDLEWARE_IMAGE=middleware)
    ins.prepare()
    template = ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'
    service = yaml.safe_load(template.read_text())['services']['openshell-middleware']
    boot = state / 'inactive.yaml'
    boot.write_text(yaml.safe_dump({'services': {'openshell-middleware': service}}))
    args = ['docker', 'compose', '-p', prefix + '-init', '-f', boot, '-f',
            state / 'bootstrap.compose.json', '--profile', 'openshell']
    print(shlex.join(['docker', 'compose', '-p', prefix, '-f', str(state / 'gateway.compose.json'), 'down']), flush=True)
    try:
        ins.run(*args, 'up', '-d', '--wait', '--pull', 'never', 'openshell-middleware')
        ins.start_gateway()
        # Registration must have completed before the bootstrap server is stopped.
        for _ in range(30):
            if run('docker', 'inspect', '--format', '{{.State.Running}}', prefix + '-openshell-gateway').strip() != 'true':
                raise RuntimeError('OpenShell gateway exited during middleware registration')
            if subprocess.run(['curl', '-fsS', '--max-time', '2', 'http://127.0.0.1:18821/healthz'],
                              capture_output=True).returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError('gateway did not become healthy')
    except BaseException:
        ins.compose('down')
        raise
    finally:
        ins.run(*args, 'down')
    settings(state / 'gateway.env', {k: v for k, v in exported.items() if k in {
        'OPENSHELL_GATEWAY', 'OPENSHELL_GATEWAY_ENDPOINT', 'OPENSHELL_GATEWAY_ID',
        'OPENSHELL_CLI_CONFIG_DIRECTORY', 'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE',
        'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY'}})


class Cluster:
    def __init__(self, profile):
        self.profile = profile

    def kubectl(self, *args, stdin=None):
        return run('kubectl', '--context', self.profile, *args, stdin=stdin)

    def apply(self, items):
        data = json.dumps(dict(apiVersion='v1', kind='List', items=items))
        self.kubectl('apply', '--dry-run=client', '-f', '-', stdin=data)
        self.kubectl('apply', '-f', '-', stdin=data)

    def install(self, release, chart, *args):
        common = [release, chart, '--namespace', 'istio-system', *args]
        run('helm', 'template', *common)
        run('helm', 'install', *common, '--kube-context', self.profile, '--create-namespace',
            '--wait', '--timeout', '5m')


def signing_key(cluster, namespace):
    # Never write the seed to disk or put it on a command line.
    private = subprocess.check_output(['openssl', 'genpkey', '-algorithm', 'ED25519', '-outform', 'DER'])
    public = subprocess.check_output(['openssl', 'pkey', '-inform', 'DER', '-pubout', '-outform', 'DER'],
                                     input=private)
    if (len(private) != 48 or private[:-32].hex() != '302e020100300506032b657004220420'
            or len(public) != 44 or public[:-32].hex() != '302a300506032b6570032100'):
        raise ValueError('unexpected Ed25519 encoding')
    seed = base64.b64encode(private[-32:]).decode()
    args = ('-n', namespace, 'create', 'secret', 'generic', 'ioc-guard-signing', '--from-file=seed=/dev/stdin')
    cluster.kubectl(*args, '--dry-run=server', stdin=seed)
    cluster.kubectl(*args, stdin=seed)
    return base64.b64encode(public[-32:]).decode()

def calico_config(raw):
    # Calico renders this bare integer token on each node. Preserve the template.
    config = json.loads(raw.replace('__CNI_MTU__', '"__CNI_MTU__"'))
    if (config.get('cniVersion') not in ('0.3.1', '1.0.0')
            or [p['type'] for p in config['plugins']] != ['calico', 'portmap']):
        raise ValueError('unexpected Calico chain in the fresh profile')
    config['cniVersion'] = '1.0.0'
    return json.dumps(config).replace('"__CNI_MTU__"', '__CNI_MTU__')


def prepare_cni(cluster):
    # Only called before adding Istio and only on a profile created by this process.
    cm = json.loads(cluster.kubectl('-n', 'kube-system', 'get', 'cm/calico-config', '-o', 'json'))
    config = calico_config(cm['data']['cni_network_config'])
    patch = json.dumps({'data': {'cni_network_config': config}})
    args = ('-n', 'kube-system', 'patch', 'cm/calico-config', '--type=merge', '-p', patch)
    cluster.kubectl(*args, '--dry-run=server')
    cluster.kubectl(*args)
    path = '/etc/cni/net.d/10-calico.conflist'
    current = run('docker', 'exec', cluster.profile, 'cat', path)
    run('docker', 'exec', '-i', cluster.profile, 'sh', '-ec', '''
        for t in iptables ip6tables; do update-alternatives --set "$t" "/usr/sbin/$t-nft"; done
        cp -p "$1" "$1.tmp"
        cat >"$1.tmp"
        mv "$1.tmp" "$1"
    ''', 'prepare', path, stdin=calico_config(current))


def prepare_cluster(state, probe):
    if not probe or probe.startswith('-') or ':' not in probe.rsplit('/', 1)[-1] or probe.endswith(':latest'):
        raise ValueError('provide a local probe image with an explicit non-latest tag')
    charts = istio_charts.sources()
    run('docker', 'image', 'inspect', probe)
    manifest = run('curl', '-fsSL', openshell_runtime.AGENT_SANDBOX_URL)
    if hashlib.sha256(manifest.encode()).hexdigest() != 'd6582fa9dcf925220026382640ab760c0d828edd88005c8402bfdcbea072df99':
        raise ValueError('unexpected Agent Sandbox v0.1.1 manifest')
    profile = 'ioc-qa-' + secrets.token_hex(6)
    if os.getenv('MINIKUBE_HOME') or (Path.home() / '.minikube/profiles' / profile).exists():
        raise ValueError('use a fresh profile in the default Minikube home')
    cluster = Cluster(profile)
    kubeconfig = state / 'kubeconfig'
    kubeconfig.touch(exist_ok=False)
    os.environ['KUBECONFIG'] = str(kubeconfig)
    print(shlex.join(['env', 'KUBECONFIG=' + str(kubeconfig), 'minikube', 'delete', '-p', profile]), flush=True)
    run('minikube', 'start', '-p', profile, '--keep-context', '--driver=docker', '--cpus=5',
        '--memory=9000mb', '--cni=calico', '--container-runtime=containerd',
        '--kubernetes-version=v1.35.1', '--wait=all', timeout=600)
    openshell_runtime.require_strict_runtime(cluster)
    prepare_cni(cluster)
    cluster.kubectl('apply', '--dry-run=client', '-f', '-', stdin=manifest)
    cluster.kubectl('apply', '--server-side', '-f', '-', stdin=manifest)
    openshell_runtime.install_agent_sandbox(cluster)
    cluster.install('istio-base', charts['base'], '--set', 'defaultRevision=noa')
    cluster.install('istio-noa', charts['istiod'], '--set', 'revision=noa,cni.enabled=true,autoscaleEnabled=false',
                    '--set-string', 'env.ENABLE_100_CONTINUE_HEADERS=false',
                    '--set', 'global.hub=docker.io/istio,resources.requests.cpu=100m,resources.requests.memory=256Mi')
    cluster.install('istio-cni', charts['cni'], '--set', 'global.hub=docker.io/istio',
                    '--set', 'cni.cniBinDir=/opt/cni/bin,cni.cniConfDir=/etc/cni/net.d')
    run('minikube', '-p', profile, 'image', 'load', '--daemon', probe)
    openshell_runtime.qualify_cni(cluster, probe)
    namespace = 'ioc-qa-system'
    cluster.apply([{'apiVersion': 'v1', 'kind': 'Namespace', 'metadata': {'name': namespace}}])
    public = signing_key(cluster, namespace)
    svc = json.loads(cluster.kubectl('-n', 'kube-system', 'get', 'svc/kube-dns', '-o', 'json'))
    slices = json.loads(cluster.kubectl('-n', 'kube-system', 'get', 'endpointslices',
                                        '-l', 'kubernetes.io/service-name=kube-dns', '-o', 'json'))
    addresses = {ip for item in slices['items'] for e in item['endpoints'] for ip in e['addresses']}
    if not addresses:
        raise ValueError('no DNS endpoints in the new profile')
    values = {'nodeGuard': {'signingSecret': 'ioc-guard-signing', 'conflist': '10-calico.conflist',
                            'dnsIPs': [svc['spec']['clusterIP'], *sorted(addresses)]},
              'operator': {'runtime': {'IOC_NODE_GUARD_PUBLIC_KEY': public}}}
    (state / 'guard-values.yaml').write_text(yaml.safe_dump(values))
    settings(state / 'cluster.env', {'KUBECONFIG': kubeconfig, 'IOC_KUBE_CONTEXT': profile,
                                     'IOC_OPERATOR_NAMESPACE': namespace})


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('state', type=Path, help='new private directory outside the checkout')
    commands = parser.add_subparsers(dest='action', required=True)
    cluster = commands.add_parser('minikube')
    cluster.add_argument('--probe-image', required=True, help='local tagged Linux image with python3')
    docker = commands.add_parser('gateway')
    docker.add_argument('--network', required=True, help='existing development CF network')
    docker.add_argument('--operator', default='ghcr.io/ioc-project/ioc-operator-docker:latest')
    docker.add_argument('--middleware', default='ghcr.io/ioc-project/ioc-openshell-middleware:latest')
    args = parser.parse_args()
    state = args.state.resolve()
    if state.is_relative_to(ROOT):
        parser.error('keep private qualification state outside the checkout')
    os.umask(0o077)
    state.mkdir(mode=0o700, parents=True, exist_ok=False)
    if args.action == 'gateway':
        bootstrap_gateway(state, args.network, args.operator, args.middleware)
    else:
        prepare_cluster(state, args.probe_image)


if __name__ == '__main__':
    main()
