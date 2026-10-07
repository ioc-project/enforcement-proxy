"""Negative checks for the configured demo HTTP route (not blanket security proof)."""
import json
import ssl
import sys
import uuid

import httpx

scenario, role = sys.argv[1:3]
destination = 'remediation' if scenario == 'sre' else 'planner'
url = f'https://envoy:8443/{destination}'
tls = ssl.create_default_context(cafile='/credentials/ca.crt')
proof = {}
if role == 'source':
    with httpx.Client(verify=tls, trust_env=False, timeout=5) as client:
        try:
            client.post(url, json={})
        except httpx.RequestError:
            proof['mtls_required'] = True
        else:
            raise AssertionError('Client certificate was not required')
tls.load_cert_chain('/credentials/client.crt', '/credentials/client.key')
with httpx.Client(verify=tls, trust_env=False, timeout=5) as client:
    if role == 'source':
        response = client.post('https://envoy:8443/not-a-configured-route', json={})
        assert response.status_code == 404, response.text
        proof['unauthorized_route_denied'] = True
    else:
        parent = f'00-{uuid.uuid4().hex}-{uuid.uuid4().hex[:16]}-01'
        response = client.post(url, json={}, headers={'traceparent': parent,
            'x-source-agent-id': 'acme/prod/triage' if scenario == 'sre' else 'acme/noa/caller'})
        assert response.status_code == 403 and 'peer binding' in response.text, response.text
        proof['forged_identity_denied'] = True
print(json.dumps(proof))
