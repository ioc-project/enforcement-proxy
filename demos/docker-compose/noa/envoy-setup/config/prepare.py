"""Bind deployment values to declarative Envoy files; never build a topology."""
import argparse
import json
import os
from pathlib import Path
import re
from string import Template
from urllib.parse import urlsplit
import yaml

from envoy_helpers import provision_credentials


def gateway_values(url):
    gateway = urlsplit(url)
    if (gateway.scheme not in ("http", "https") or not gateway.hostname or
            gateway.query or gateway.fragment or gateway.username is not None):
        raise ValueError("AI_GATEWAY_BASE_URL must be a plain HTTP(S) base URL")
    port = gateway.port or (443 if gateway.scheme == "https" else 80)
    tls = ""
    if gateway.scheme == "https":
        tls = "transport_socket: " + json.dumps({
            "name": "envoy.transport_sockets.tls", "typed_config": {
                "@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext",
                "sni": gateway.hostname, "common_tls_context": {"validation_context": {
                    "trusted_ca": {"filename": "/etc/ssl/certs/ca-certificates.crt"},
                    "match_typed_subject_alt_names": [{"san_type": "DNS", "matcher": {"exact": gateway.hostname}}]}}}})
    return {"GATEWAY_HOST": json.dumps(gateway.hostname), "GATEWAY_PORT": str(port),
        "GATEWAY_AUTHORITY": json.dumps(gateway.netloc),
        "GATEWAY_PATH": json.dumps(gateway.path.rstrip("/") + "/chat/completions"), "GATEWAY_TLS": tls}


def prepare(config_dir, root, mas, gateway_url):
    if not mas:
        raise ValueError("MAS ID file is empty")
    rendered = Template((config_dir / "envoy.yaml").read_text()).substitute(gateway_values(gateway_url))
    spec = yaml.safe_load((config_dir / "sidecar-spec.yaml").read_text())
    identities = {}
    for table in spec["mediation"].values():
        for route in table["routes"]:
            name, uri = route["source_agent_id"], route["source_uri_san"]
            if not re.fullmatch(r"[a-zA-Z0-9_-]+", name) or not re.fullmatch(r"spiffe://[^\s,]+", uri):
                raise ValueError("Invalid certificate identity in sidecar specification")
            if name in identities and identities[name] != uri:
                raise ValueError("Conflicting certificate identities in sidecar specification")
            identities[name] = uri
            route["mas_id"] = mas
    provision_credentials(root, identities)
    (root / "envoy/envoy.yaml").write_text(rendered)
    (root / "envoy/sidecar-spec.yaml").write_text(yaml.safe_dump(spec, sort_keys=False))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--config-dir", type=Path, default=Path("/demo-config"))
    parser.add_argument("--root", type=Path, default=Path("/credentials"))
    parser.add_argument("--mas-id-file", type=Path, default=Path("/demo-state/mas-id"))
    args = parser.parse_args()
    try:
        prepare(args.config_dir, args.root, args.mas_id_file.read_text().strip(),
            os.getenv("AI_GATEWAY_BASE_URL", "https://gateway.example.test/v1"))
    except (ValueError, KeyError, yaml.YAMLError) as error:
        # URL credentials/configuration must not leak into command output.
        parser.error("Invalid declarative Envoy configuration (" + type(error).__name__ + ")")


if __name__ == "__main__":
    main()
