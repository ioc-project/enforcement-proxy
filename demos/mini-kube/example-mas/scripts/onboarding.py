# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit create-once CFN onboarding; the runtime operator only consumes IDs."""
import importlib.util
from pathlib import Path
from urllib.parse import quote
import identity
import json
from cli_runtime import runtime as cli_runtime

DEMO = Path(__file__).resolve().parents[1]
_spec = importlib.util.spec_from_file_location(
    "example_k8s_provision", DEMO / "bootstrap/provision.py"
)
provisioner = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(provisioner)
bootstrap = provisioner.bootstrap


def config():
    return bootstrap.load_config(DEMO / "config/bootstrap.json")


def registration_manifest():
    selected = config()
    prefix = 'kubernetes:' + identity.NAMESPACE + '/Deployment:' + identity.PREFIX + '-'
    return {'name': selected['mas_name'], 'description': selected['mas_description'],
        'agents': [{'key': key, 'name': name, 'workload_ref': prefix + key}
                   for key, name in provisioner.AGENTS],
        'mcp_servers': [{'key': 'mcp', 'name': 'Example MCP', 'workload_ref': prefix + 'mcp',
                         'transport': 'streamable-http',
                         'config': {'url': 'http://ioc-example-mas-mcp:8000/mcp'}}]}


def bind(cluster, env):
    cli_runtime.demo_cli.require_installed()
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000, namespace=identity.NAMESPACE) as base:
        path = cli_runtime.management_config(cluster, base, env)
        result = cli_runtime.demo_cli.invoke(path, 'bind-workspace')['results'][-1]
    if result['changed']:
        cluster.kubectl('-n', identity.NAMESPACE, 'rollout', 'restart', 'deployment/ioc-cfn-svc')
        cluster.wait('ioc-cfn-svc', namespace=identity.NAMESPACE)
    return result['workspace_id']


def provision(cluster, env, output):
    """CLI registration owns new receipts; complete legacy artifacts remain immutable."""
    cli_runtime.demo_cli.require_installed()
    options = cli_runtime.recovery_options(env)
    output = Path(output)
    legacy = output / 'provisioning-receipt.json'
    if legacy.exists():
        try:
            selected = config()
            fingerprint = provisioner.digest(provisioner.json_bytes({
                'config': selected, 'cfn_name': env.get('CFN_NAME') or 'example-mas-minikube'}))
            receipt = provisioner.load_receipt(legacy, selected, cli_runtime.management_origin(cluster), fingerprint)
            supplied = identity.load(output / 'identities.json')
            if receipt['state'] != 'complete' or provisioner.identity_document(receipt) != supplied:
                raise ValueError()
            hashes = {name: provisioner.digest((output / name).read_bytes()) for name in provisioner.ARTIFACTS}
            if receipt.get('artifact_hashes') != hashes:
                raise ValueError()
        except (OSError, ValueError, KeyError, TypeError):
            raise ValueError('Legacy registration is incomplete or changed. Preserve ' + str(legacy) +
                '; recover its exact recorded MAS operation with the original bootstrap provisioner, '
                'then attach the verified identities.json with bootstrap=no. Do not create another MAS.') from None
        bind(cluster, env)
        return output / 'identities.json'
    cli_receipt = cli_runtime.config_path(cluster).parent / 'management-state/registration.json'
    if not cli_receipt.exists() and any((output / name).exists() for name in provisioner.ARTIFACTS):
        raise ValueError('Existing canonical output has no registration receipt; preserve it and attach '
                         'the complete owner identity with bootstrap=no instead of registering another MAS.')
    bind(cluster, env)
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000, namespace=identity.NAMESPACE) as base:
        path = cli_runtime.management_config(cluster, base, env,
            identity_path=output / 'identities.json', registration=registration_manifest())
        cli_runtime.demo_cli.invoke(path, 'register', options=options)
    supplied = cli_runtime.registered_identity(cluster, output / 'identities.json')
    identity.validate(supplied)
    cli_runtime.demo_cli.write_private(output / 'mas-id', supplied['mas_id'] + '\n')
    return output / 'identities.json'


def associate(cluster, ids, env):
    """Verify exact typed membership before associating through the installed CLI."""
    identity.validate(ids)
    workspace = bind(cluster, env)
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000, namespace=identity.NAMESPACE) as base, \
            cluster.forward('ioc-scale-cf-demo-ce', 18000, namespace=identity.NAMESPACE) as ce:
        path = cli_runtime.management_config(cluster, base, env,
            identity_path=env['ADAPTER_IDENTITY_CONFIG'], readiness_url=ce + '/readyz')
        endpoint = ('/api/workspaces/' + quote(workspace, safe='') +
                    '/multi-agentic-systems/' + quote(ids['mas_id'], safe=''))
        detail = cli_runtime.demo_cli.invoke(path, 'request', options=(endpoint,))
        if not isinstance(detail, dict) or detail.get('id') != ids['mas_id']:
            raise ValueError('Supplied canonical MAS ID is absent from the selected workspace')
        agents, servers = detail.get('agents'), detail.get('mcp_servers')
        if (not isinstance(agents, list) or len(agents) != 2 or
                not isinstance(servers, list) or len(servers) != 1 or
                any(not isinstance(record, dict) for record in agents + servers) or
                {a.get('agent_id') for a in agents} != {w['agent_id'] for w in ids['workloads'] if w['kind'] == 'agent'} or
                {s.get('id') for s in servers} != {w['mcp_server_id'] for w in ids['workloads'] if w['kind'] == 'mcp_server'}):
            raise ValueError('Supplied workload IDs differ from exact registered MAS resource kinds')
        return cli_runtime.demo_cli.invoke(path, 'associate-ce')
