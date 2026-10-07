"""Negative TLS/identity checks run from the trusted Chat ingress, not a worker."""
import json
from pathlib import Path
import ssl
import sys
import uuid

import httpx

adapter = sys.argv[1]
endpoint = "https://shadi-hooks:8443/evaluate" if adapter == "shadi" else "https://envoy:8443/credit"
trace = uuid.uuid4().hex
tls = ssl.create_default_context(cafile="/credentials/ca.crt")
with httpx.Client(verify=tls, trust_env=False, timeout=6) as client:
    try:
        client.post(endpoint, json={})
    except httpx.RequestError:
        pass
    else:
        raise AssertionError("missing client certificate was accepted")

tls.load_cert_chain("/credentials/client.crt", "/credentials/client.key")
with httpx.Client(verify=tls, trust_env=False, timeout=6) as client:
    if adapter == "shadi":
        peers = json.loads(Path("/credentials/peers.json").read_text())
        event = {"evaluation_id": "sender-probe", "point": "sender", "message_id": "probe",
                 "correlation_id": f"00-{trace}-{uuid.uuid4().hex[:16]}-01", "local_agent": "loan-advisor", "peer": peers["credit-bureau-agent"]}
        response = client.post(endpoint, json=event)
        assert response.status_code == 403, response.text
        event["local_agent"] = "chat-client"
        response = client.post(endpoint, json=event)
        assert response.status_code == 503 and response.json()["decision"] == "deny", response.text
    else:
        response = client.post(endpoint, headers={"traceparent": f"00-{trace}-{uuid.uuid4().hex[:16]}-01",
            "x-source-agent-id": "loan-advisor", "A2A-Version": "1.0"},
            json={"jsonrpc": "2.0", "id": "probe", "method": "SendMessage", "params": {
                "message": {"messageId": "probe", "role": "ROLE_USER", "parts": [{"text": "Do not execute"}]}}})
        assert response.status_code == 403, response.text
print(json.dumps({"trace_id": trace, "mtls_required": True, "identity_spoof_denied": True}))
