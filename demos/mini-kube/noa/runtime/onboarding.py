# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit CFN demo provisioning; the native operator never reads the registry."""
import importlib.util
from pathlib import Path

import settings
import json
from cli_runtime import runtime as cli_runtime

DEMO = Path(__file__).resolve().parents[1]
ROOT = DEMO.parents[2]
# This demo owns its management client and provisioning lifecycle.
_spec = importlib.util.spec_from_file_location('noa_demo_provision', DEMO / 'bootstrap/provision.py')
provisioner = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(provisioner)
bootstrap = provisioner.bootstrap


def config():
    import names
    result = bootstrap.load_config(DEMO / 'config/bootstrap.json')
    result['deployment_prefix'] = names.prefix(settings.environment())
    return result


def registration_manifest():
    import names
    selected = config()
    return {'name': selected['mas_name'], 'description': selected['mas_description'],
        'agents': [{'key': key, 'name': name,
                    'workload_ref': 'kubernetes:' + cli_runtime.NAMESPACE + '/Deployment:' + names.deployment(role)}
                   for key, role, name in provisioner.LOCAL_AGENTS],
        'providers': [{'key': 'noa-llm', 'name': 'NOA model gateway', 'setting': 'AI_GATEWAY_BASE_URL'}],
        'mcp_servers': [{'key': 'noa-mcp', 'name': 'NOA MCP tool server',
                         'workload_ref': 'kubernetes:' + cli_runtime.NAMESPACE + '/Deployment:' + names.deployment('noa-mcp'),
                         'transport': 'streamable-http', 'config': {'url': 'http://ioc-noa-mcp:8001/mcp'}}]}


def bind(cluster, namespace):
    cli_runtime.demo_cli.require_installed()
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        path = cli_runtime.management_config(cluster, base, settings.environment())
        result = cli_runtime.demo_cli.invoke(path, 'bind-workspace')['results'][-1]
    if result['changed']:
        reload_cfn(cluster, namespace)
    return result['workspace_id']


def reload_cfn(cluster, namespace):
    cluster.kubectl('-n', namespace, 'rollout', 'restart', 'deployment/ioc-cfn-svc')
    cluster.wait('ioc-scale-cfn-svc')


def prepare(cluster, namespace, output, adapter, env):
    """Register through the installed CLI, retaining verified legacy artifacts."""
    cli_runtime.demo_cli.require_installed()
    env = dict(env, DEMO_ADAPTER=adapter)
    options = cli_runtime.recovery_options(env)
    output = Path(output)
    legacy = output / provisioner.RECEIPT_NAME
    if legacy.exists():
        try:
            supplied = provisioner.validate_local_artifacts(config(), namespace, output,
                cfn_name=env.get('CFN_NAME') or 'noa-minikube', adapter=adapter,
                ce_template_path=DEMO / 'helm/files/provision-policy.json',
                management_origin=cli_runtime.management_origin(cluster))
        except provisioner.ProvisioningError:
            raise ValueError('Legacy registration is incomplete or changed. Preserve ' + str(legacy) +
                '; recover its exact recorded MAS operation with the original bootstrap provisioner, '
                'then attach the verified identities.json with bootstrap=no. Do not create another MAS.') from None
        bind(cluster, namespace)
        return supplied['mas_id']
    cli_receipt = cli_runtime.config_path(cluster).parent / 'management-state/registration.json'
    if not cli_receipt.exists() and any((output / name).exists() for name in provisioner.ARTIFACT_NAMES):
        raise ValueError('Existing canonical output has no registration receipt; preserve it and attach '
                         'the complete owner identity with bootstrap=no instead of registering another MAS.')
    bind(cluster, namespace)
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        path = cli_runtime.management_config(cluster, base, env,
            identity_path=output / 'identities.json', registration=registration_manifest())
        result = cli_runtime.demo_cli.invoke(path, 'register', options=options)['results'][-1]
    supplied = cli_runtime.registered_identity(cluster, output / 'identities.json')
    cli_runtime.demo_cli.write_private(output / 'mas-id', supplied['mas_id'] + '\n')
    return result['mas_id']


def associate(cluster, namespace, mas_id, env):
    import identity
    identity.demo_config(mas_id, env)
    bind(cluster, namespace)
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base, \
            cluster.forward('ioc-scale-cf-demo-ce', 18000) as ce:
        path = cli_runtime.management_config(cluster, base, env,
            identity_path=env['ADAPTER_IDENTITY_CONFIG'], readiness_url=ce + '/readyz')
        return cli_runtime.demo_cli.invoke(path, 'associate-ce')
