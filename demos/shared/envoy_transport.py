"""Demo HTTP dispatch through the existing Envoy filter; no SHADi fallback."""
import json
from pathlib import Path
import ssl

import httpx

from hosted_activity import canonical_bytes, publish


def send(source, destination, message, parent):
    scope = json.loads(Path('/credentials/scope.json').read_text())
    # Operator-owned route and certificate, not payload identity headers.
    if destination not in scope['destinations']:
        raise ValueError('Destination is not configured for this caller')
    text = message if isinstance(message, str) else message['question']
    carrier, envelope = publish(scope['source'], scope['destinations'][destination], text, parent,
        lambda activity: {'message': message, 'trace_id': activity.split('-')[1], 'activity_traceparent': activity})
    tls = ssl.create_default_context(cafile='/credentials/ca.crt')
    tls.load_cert_chain('/credentials/client.crt', '/credentials/client.key')
    with httpx.Client(verify=tls, timeout=170, trust_env=False, follow_redirects=False) as client:
        with client.stream('POST', f'https://envoy:8443/{destination}', content=canonical_bytes(envelope),
                           headers={'Content-Type': 'application/json', 'traceparent': carrier}) as response:
            raw = bytearray()
            for chunk in response.iter_bytes(chunk_size=16384):
                if len(raw) + len(chunk) > 1048576:
                    raise ValueError('Destination response exceeds the limit')
                raw.extend(chunk)
            status = response.status_code
    # This demo uses the existing filter's local-reply contract. Fail-closed
    # unavailability and invalid peer binding also use 403; neither is a
    # disposition returned by CF. Unknown replies must not invent policy BLOCK.
    denied = status == 403 and bytes(raw).strip() == b'blocked by enforcement'
    print(json.dumps({'event': 'envoy.completed', 'source': source, 'destination': destination,
                      'trace_id': carrier.split('-')[1], 'status': status}), flush=True)
    if status != 200:
        return (403 if denied else 503), {'outcome': 'BLOCKED' if denied else 'DEGRADED',
            'reason': 'blocked by enforcement' if denied else 'Protected operation unavailable',
            'trace_id': carrier.split('-')[1]}
    result = json.loads(raw)
    return 200, {'outcome': 'ALLOWED', 'result': result['result'], 'trace_id': carrier.split('-')[1]}
