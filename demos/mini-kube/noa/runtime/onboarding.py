# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Explicit CFN demo provisioning; the native operator never reads the registry."""
import importlib.util
from pathlib import Path

import settings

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


def bind(cluster, namespace):
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        workspace, changed = bootstrap.retry(lambda: bootstrap.bind_workspace(
            bootstrap.Management(base), config(), settings.environment().get('CFN_NAME') or 'noa-minikube'), 120)
    if changed:
        reload_cfn(cluster, namespace)
    return workspace


def reload_cfn(cluster, namespace):
    cluster.kubectl('-n', namespace, 'rollout', 'restart', 'deployment/ioc-scale-cfn-svc')
    cluster.wait('ioc-scale-cfn-svc')


def prepare(cluster, namespace, output, adapter, env):
    """Create/recover explicit canonical records, before starting the CE or MAS."""
    bind(cluster, namespace)
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        return provisioner.provision(bootstrap.Management(base), config(), namespace, output,
            cfn_name=env.get('CFN_NAME') or 'noa-minikube', defer_ce_association=True,
            adapter=adapter,
            recover_mas_id=env.get('DEMO_RECOVER_MAS_ID') or None,
            management_origin='kubernetes:' + cluster.context + '/namespace:' + namespace + '/service:ioc-scale-cf-mgmt-svc:9000',
            ce_template_path=DEMO / 'helm/files' / 'provision-policy.json')


def associate(cluster, namespace, mas_id, env):
    workspace = bind(cluster, namespace)
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        bootstrap.retry(lambda: bootstrap.associate_ce(bootstrap.Management(base), workspace, mas_id, config()), 120)
