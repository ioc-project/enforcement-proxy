"""Generate scenario credentials using explicit CF identity mappings."""
from pathlib import Path
import sys
from hosted_config import configure_hosted

SCOPES = {
    'sre': [('triage', 'acme/prod/triage'), ('remediation', 'remediation-agent')],
    'noa': [('caller', 'acme/noa/caller'), ('planner', 'noa-planner')],
    'noa-schedule': [('moderator', 'acme/noa-a2a/moderator'), ('schedule', 'noa-schedule-agent')],
}

if __name__ == '__main__':
    scenario = sys.argv[1]
    identities = SCOPES[scenario]
    configure_hosted(Path('/credentials'), Path('/demo-state/mas-id').read_text().strip(),
                     [{'name': name, 'agent_id': scope, 'slim_name': 'ioc/hooks/' + name} for name, scope in identities],
                     [(identities[0][0], identities[1][0])], f'spiffe://{scenario}-demo/')
    if scenario == 'noa-schedule':
        import os
        for directory in ['/run/hosted-source', '/run/hosted-schedule']:
            os.chown(directory, 10003, 10003)
            os.chmod(directory, 0o770)
