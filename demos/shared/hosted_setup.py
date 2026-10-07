"""Generate scenario credentials using explicit CF identity mappings."""
from pathlib import Path
import sys
from hosted_config import configure_hosted

SCOPES = {
    'sre': [('triage', 'acme/prod/triage'), ('remediation', 'remediation-agent')],
    'noa': [('caller', 'acme/noa/caller'), ('planner', 'noa-planner')],
    'noa-schedule': [('moderator', 'acme/noa-a2a/moderator'), ('schedule', 'noa-schedule-agent')],
}


def configure_envoy(root, scenario, mas):
    if scenario not in ('sre', 'noa'):
        raise ValueError('Envoy supports SRE and NOA ingress only')
    import importlib.util
    setup = Path('/agent/financial_setup.py')
    if not setup.exists():
        setup = Path(__file__).resolve().parents[1] / 'docker-compose/financial-assistant/setup.py'
    spec = importlib.util.spec_from_file_location('financial_setup', setup)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    identities = SCOPES[scenario]
    source, destination = [name for name, _ in identities]
    module.configure(root, 'envoy', mas, agents=[source, destination],
                     routes=[(destination, source, destination)],
                     agent_ids=dict(identities), uri_prefix=f'spiffe://{scenario}-demo/', upstream_port=8081, protocol='http')

if __name__ == '__main__':
    scenario = sys.argv[1]
    identities = SCOPES[scenario]
    import os
    if os.environ.get('ADAPTER', 'shadi') == 'envoy':
        configure_envoy(Path('/credentials'), scenario, Path('/demo-state/mas-id').read_text().strip())
        sys.exit(0)
    configure_hosted(Path('/credentials'), Path('/demo-state/mas-id').read_text().strip(),
                     [{'name': name, 'agent_id': scope, 'slim_name': 'ioc/hooks/' + name} for name, scope in identities],
                     [(identities[0][0], identities[1][0])], f'spiffe://{scenario}-demo/')
    if scenario == 'noa-schedule':
        import os
        for directory in ['/run/hosted-source', '/run/hosted-schedule']:
            os.chown(directory, 10003, 10003)
            os.chmod(directory, 0o770)
