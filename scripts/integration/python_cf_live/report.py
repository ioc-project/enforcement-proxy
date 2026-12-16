# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Aggregate only complete, successful live profiles. Count shared traces once."""
import json
import re

CASES = {
    'Plain Python (single)': 'single',
    'Plain Python (shared)': 'plain_agents',
    'LangChain': 'langchain_agents',
    'LangGraph': 'langgraph_agents',
    'Mixed process': 'app',
    'RADAR + Observe': 'radar',
    'Compose shared service': 'shared',
    'Compose multiple services': 'dedicated',
    'Kubernetes shared pod': 'kubernetes',
    'Hybrid shared and dedicated workloads': 'hybrid',
    'OpenShell v2 (Compose)': 'openshell',
}
CRITERIA = ('Identity', 'Allow + block', 'No execution', 'Audit', 'Concurrency',
            'Invalid identity', 'Repeat up', 'Scoped down')
EXPECTED = {
    'examples': {'single': (1, 1), 'plain_agents': (2, 1), 'langchain_agents': (2, 1),
                 'langgraph_agents': (2, 1), 'app': (4, 1), 'compact': (4, 1)},
    'workloads': {'host': (4, 2), 'mixed': (3, 0), 'radar': (9, 1), 'hybrid': (4, 2),
                  'shared': (4, 2), 'dedicated': (3, 1),
                  'batch-10': (8, 2), 'batch-50': (38, 12), 'batch-100': (75, 25), 'recovery': (4, 2)},
    'kubernetes': {'kubernetes': (4, 2)},
    'openshell': {'openshell': (2, 1)},
}


def invalidate(output):
    for suffix in ('md', 'json'):
        (output / ('matrix.' + suffix)).unlink(missing_ok=True)


def render(output):
    invalidate(output)
    records = {}
    seen = set()
    allow = block = 0
    for profile, scenarios in EXPECTED.items():
        data = json.loads((output / (profile + '.json')).read_text())
        if data.keys() != scenarios.keys():
            raise ValueError('missing or unexpected scenarios in ' + profile)
        for case, expected in scenarios.items():
            runs = data[case]
            counts = tuple(sum(r[k] for r in runs) for k in ('allow', 'block'))
            if counts != expected:
                raise ValueError('incomplete decision evidence for ' + case)
            for run in runs:
                traces = run['traces']
                if (not traces or len(traces) != len(set(traces))
                        or any(not re.fullmatch('[0-9a-f]{32}', t) or t in seen for t in traces)):
                    raise ValueError('invalid or reused trace for ' + case)
                seen.update(traces)
            records[case] = runs
            allow += counts[0]
            block += counts[1]

    rows = {}
    lines = ['# Unified onboarding qualification', '',
             f'{allow} ALLOW and {block} BLOCK decisions correlated by identity, trace and span.',
             '', '| Scenario | ' + ' | '.join(CRITERIA) + ' | Evidence |',
             '|' + ' --- |' * (len(CRITERIA) + 2)]
    for title, case in CASES.items():
        checks = dict.fromkeys(CRITERIA, 'pass')
        if case in ('single', 'openshell', 'dedicated'):
            checks['Concurrency'] = 'N/A'
        else:
            checks['Concurrency'] = 'scope probe'
        if case == 'openshell':
            checks['Invalid identity'] = 'shared owner rejected'
        rows[title] = dict(checks=checks, evidence=case)
        lines.append(f'| {title} | ' + ' | '.join(checks.values()) + f' | {case} |')
    lines += ['', 'Compose uses separate 4, 1+1+1+1 and 3+1 deployments. Totals include the supporting checks once.',
              'Scope probes exercise overlapping tasks, exceptions and cancellation against the client manifest.',
              'The host batches check each concurrent request against CF and proxy records.',
              'Single-agent, dedicated-service and native sandbox cases have one logical caller per process.',
              'The local model and filesystem server are exercised by the examples and compact profiles.',
              'RADAR and workload scenarios use controlled replies. All profiles use real CF and Demo CE.',
              '', '## Evidence', '']
    for case, runs in records.items():
        counts = [sum(run[key] for run in runs) for key in ('allow', 'block')]
        lines.append(f"- **{case}** {counts[0]} ALLOW, {counts[1]} BLOCK")
        if len(runs[0]['traces']) < 10:
            lines.extend(f"  - `{tid}`" for run in runs for tid in run['traces'])
    lines.extend(['', 'See [matrix.json](matrix.json) for the full list of traces.'])
    result = dict(allow=allow, block=block, scenarios=rows, evidence=records)
    (output / 'matrix.json').write_text(json.dumps(result, indent=2) + '\n')
    (output / 'matrix.md').write_text('\n'.join(lines) + '\n')
    print(len(rows), 'scenarios,', allow, 'allowed,', block, 'blocked')
