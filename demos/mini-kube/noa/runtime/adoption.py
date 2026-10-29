"""Drain only this demo's operator bindings through their hash-checked cleanup API."""
import json
import time

NAMESPACE = 'ioc-noa-demo'
SPECIALISTS = {'noa', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'}


def bindings(cluster):
    if not cluster.kubectl('get', 'crd', 'mediationbindings.ioc.cisco.com', '-o', 'name', '--ignore-not-found').strip():
        return []
    return json.loads(cluster.kubectl('-n', NAMESPACE, 'get', 'mediationbindings', '-o', 'json'))['items']


def deactivate(cluster):
    owned = [b for b in bindings(cluster) if b['spec'].get('profileName') == 'noa-profile' and b['spec'].get('workloadName') in SPECIALISTS]
    if not owned:
        return
    # No request can execute through a temporarily unmediated application.
    for name in ('noa-ui', 'noa', *sorted(SPECIALISTS)):
        cluster.kubectl('-n', NAMESPACE, 'scale', 'deployment/' + name, '--replicas=0')
    for binding in owned:
        digest = binding['spec'].get('configurationHash')
        if not digest:
            raise RuntimeError('Cannot drain an uninitialized binding: ' + binding['metadata']['name'])
        cluster.kubectl('-n', NAMESPACE, 'annotate', 'mediationbinding', binding['metadata']['name'],
                        'ioc.cisco.com/de-adopt=' + digest, '--overwrite')
    deadline = time.monotonic() + 240
    while True:
        current = {b['metadata']['name']: b for b in bindings(cluster)}
        if all(any(c['type'] == 'DeAdopted' and c['status'] == 'True' for c in current.get(b['metadata']['name'], {}).get('status', {}).get('conditions', [])) for b in owned):
            break
        if time.monotonic() >= deadline:
            raise RuntimeError('Demo bindings did not finish hash-checked de-adoption')
        time.sleep(2)
    # Keep annotated tombstones until the source MAS is gone, so a binding
    # deletion cannot trigger immediate re-adoption of its still-declared app.
    for name in sorted({b['spec']['masName'] for b in owned}):
        cluster.kubectl('-n', NAMESPACE, 'delete', 'multiagentsystem', name, '--ignore-not-found')
    for binding in owned:
        cluster.kubectl('-n', NAMESPACE, 'delete', 'mediationbinding', binding['metadata']['name'], '--wait=true', '--timeout=30s')


def needs_rebind(cluster, mas_id):
    owned = [b for b in bindings(cluster) if b['spec'].get('profileName') == 'noa-profile' and b['spec'].get('workloadName') in SPECIALISTS]
    if not owned:
        return False
    raw = cluster.kubectl('-n', NAMESPACE, 'get', 'multiagentsystem', mas_id, '-o', 'json', '--ignore-not-found')
    uid = json.loads(raw)['metadata']['uid'] if raw.strip() else None
    return any(b['spec']['masName'] != mas_id or b['spec']['masUID'] != uid for b in owned)
