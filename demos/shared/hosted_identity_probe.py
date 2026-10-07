"""Negative endpoint binding checks from a trusted source container."""
import json
import os
from pathlib import Path
import ssl
import uuid
import httpx

endpoint = 'https://shadi-hooks:8443/evaluate'
agent = os.environ['HOSTED_AGENT']
peers = json.loads(Path('/credentials/peers.json').read_text())
trace = uuid.uuid4().hex
tls = ssl.create_default_context(cafile='/credentials/ca.crt')
with httpx.Client(verify=tls, trust_env=False, timeout=6) as client:
    try:
        client.post(endpoint, json={})
    except httpx.RequestError:
        pass
    else:
        raise AssertionError('Missing client certificate accepted')
tls.load_cert_chain('/credentials/client.crt', '/credentials/client.key')
event = {'evaluation_id': 'sender-probe', 'point': 'sender', 'message_id': 'probe',
         'correlation_id': f'00-{trace}-{uuid.uuid4().hex[:16]}-01',
         'local_agent': 'forged-agent', 'peer': peers[agent]}
with httpx.Client(verify=tls, trust_env=False, timeout=6) as client:
    response = client.post(endpoint, json=event)
    assert response.status_code == 403, response.status_code
    event['local_agent'] = agent
    response = client.post(endpoint, json=event)
    assert response.status_code == 503 and response.json()['decision'] == 'deny', response.status_code
print(json.dumps({'trace_id': trace, 'mtls_required': True, 'forged_identity_denied': True, 'unauthorized_route_denied': True}))
