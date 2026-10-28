"""Management-plane onboarding shared with the Compose demo's bootstrap API."""
import sys
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / 'demos/docker-compose/noa/bootstrap'))
import bootstrap
import settings


def config():
    return bootstrap.load_config(ROOT / 'demos/docker-compose/noa/config/bootstrap.json')


def bind(cluster, namespace):
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        workspace, changed = bootstrap.retry(lambda: bootstrap.bind_workspace(bootstrap.Management(base), config(), settings.environment().get('CFN_NAME') or 'noa-minikube'), 120)
    if changed:
        reload_cfn(cluster, namespace)
    return workspace


def reload_cfn(cluster, namespace):
    cluster.kubectl('-n', namespace, 'rollout', 'restart', 'deployment/ioc-scale-cfn-svc')
    cluster.wait('ioc-scale-cfn-svc')


def migrate_legacy_mas(management, workspace, wanted):
    """Retain the earlier Kubernetes demo UUID when adopting the shared Compose name."""
    path = '/api/workspaces/' + workspace + '/multi-agentic-systems'
    systems = management.call(path)['systems']
    if any(s['name'] == wanted['mas_name'] for s in systems):
        return
    legacy = next((s for s in systems if s['name'] == 'ioc-noa-kubernetes-demo'), None)
    expected = {a['agent_id'] for a in wanted.get('agents', [])}
    if legacy and expected <= {a.get('agent_id') for a in legacy.get('agents', [])}:
        management.call(path + '/' + legacy['id'], 'PUT', {'name': wanted['mas_name'], 'description': wanted['mas_description']})


def ensure(cluster, namespace):
    # Bind/reload first, rather than discarding a changed flag when a later CE retry fails.
    workspace = bind(cluster, namespace)
    # Refresh CE registration after binding/restarting CFN, including a renamed
    # existing local node. Registration must refer to the current CFN identity.
    cluster.kubectl('-n', namespace, 'rollout', 'restart', 'deployment/ioc-scale-cf-demo-ce')
    cluster.wait('ioc-scale-cf-demo-ce')
    with cluster.forward('ioc-scale-cf-mgmt-svc', 9000) as base:
        management, wanted = bootstrap.Management(base), config()
        migrate_legacy_mas(management, workspace, wanted)
        def step():
            mas_id = bootstrap.ensure_mas(management, workspace, wanted)
            bootstrap.associate_ce(management, workspace, mas_id, wanted)
            return mas_id
        return bootstrap.retry(step, 120)


def resolve(management, requested=''):
    systems = []
    for workspace in management.call('/api/workspaces')['workspaces']:
        systems.extend(management.call('/api/workspaces/' + workspace['id'] + '/multi-agentic-systems')['systems'])
    if requested:
        try:
            uuid.UUID(requested)
        except ValueError:
            raise ValueError('mas_id must be a MAS UUID from the Management UI') from None
        match = next((s for s in systems if s['id'] == requested), None)
        if match is None:
            raise ValueError('MAS is not in the management plane; create it in the CFN UI first')
    else:
        if len(systems) != 1:
            raise ValueError(f'Pass mas_id=<uuid>: the management plane lists {len(systems)} MAS')
        match = systems[0]
    if not match.get('cognition_engines'):
        print('warning: no Cognition Engine associated; associate the demo CE in the CFN UI', file=sys.stderr)
    return match['id']
