"""Generate local-only workload credentials and operator configuration, never policy."""
import argparse
import json
from pathlib import Path
import shutil
import os
import subprocess


def openssl(*args):
    subprocess.run(["openssl", *map(str, args)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def provision_credentials(root, identities, *, server_uri_san="spiffe://local-demo/envoy"):
    """Provision only development certificates, without constructing routes."""
    root.mkdir(parents=True, exist_ok=True)
    if not (root / "ca.crt").exists():
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30", "-subj", "/CN=IoC local demo CA", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign", "-keyout", root / "ca.key", "-out", root / "ca.crt")
    (root / "ca.key").chmod(0o600)
    for name, uri_san in {**identities, "envoy": server_uri_san}.items():
        directory = root / name
        directory.mkdir(exist_ok=True)
        for kind in (["server"] if name == "envoy" else ["client"]):
            cert = directory / f"{kind}.crt"
            if not cert.exists():
                openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}", "-keyout", directory / f"{kind}.key", "-out", directory / "request.csr")
                extension = directory / "extensions.cnf"
                extension.write_text(f"subjectAltName=DNS:{name},URI:{uri_san}\nextendedKeyUsage={kind}Auth\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nsubjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid,issuer\n")
                openssl("x509", "-req", "-in", directory / "request.csr", "-CA", root / "ca.crt", "-CAkey", root / "ca.key", "-CAcreateserial", "-days", "30", "-extfile", extension, "-out", cert)
            openssl("x509", "-checkend", "3600", "-noout", "-in", cert)
        shutil.copyfile(root / "ca.crt", directory / "ca.crt")
        # Each container mounts its own directory only. Parent is private on host.
        for file in directory.iterdir():
            file.chmod(0o600 if file.suffix == ".key" else 0o644)
            os.chown(file, int(os.environ.get("DEMO_CREDENTIAL_UID", "65532")),
                     int(os.environ.get("DEMO_CREDENTIAL_GID", "65532")))


def configure(root, mas, *, agents, routes, uri_prefix, upstream_port, protocol="a2a", agent_ids=None):
    agent_ids = {name: name for name in agents} if agent_ids is None else agent_ids
    provision_credentials(root, {name: uri_prefix + name for name in agents}, server_uri_san=uri_prefix + "envoy")
    bound_routes = [{"path": f"/{path}", "mas_id": mas, "source_agent_id": agent_ids[source], "destination_agent_id": agent_ids[dest], "source_uri_san": uri_prefix + source, "upstream_cluster": dest, "protocol": protocol, "item_kind": "l9_message", "operating_model": "white-box"} for path, source, dest in routes]
    (root / "envoy" / "sidecar-spec.json").write_text(json.dumps({"mediation": {"inbound": {"routes": bound_routes}}}, indent=2))
    clusters = [{"name": dest, "type": "STRICT_DNS", "connect_timeout": "2s", "load_assignment": {"cluster_name": dest, "endpoints": [{"lb_endpoints": [{"endpoint": {"address": {"socket_address": {"address": dest, "port_value": upstream_port}}}}]}]}} for _, _, dest in routes]
    http = {"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "stat_prefix": "demo", "route_config": {"name": "demo", "virtual_hosts": [{"name": "demo", "domains": ["*"], "routes": [{"match": {"path": f"/{path}"}, "route": {"cluster": dest, "prefix_rewrite": "/", "timeout": "240s"}} for path, _, dest in routes]}]}, "http_filters": [
        {"name": "envoy.filters.http.wasm", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm", "config": {"name": "ioc.traceparent", "root_id": "ioc_traceparent", "vm_config": {"vm_id": "ioc_traceparent_vm", "runtime": "envoy.wasm.runtime.v8", "code": {"local": {"filename": "/wasm/ioc_traceparent.wasm"}}}}}},
        {"name": "envoy.filters.http.golang", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config", "library_id": "ioc-sidecar-core", "library_path": "/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": {"@type": "type.googleapis.com/google.protobuf.StringValue", "value": json.dumps({"spec_path": "/credentials/sidecar-spec.json", "direction": "inbound"})}}},
        {"name": "envoy.filters.http.router", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}}]}
    tls = {"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext", "require_client_certificate": True, "common_tls_context": {"tls_certificates": [{"certificate_chain": {"filename": "/credentials/server.crt"}, "private_key": {"filename": "/credentials/server.key"}}], "validation_context": {"trusted_ca": {"filename": "/credentials/ca.crt"}}}}
    config = {"static_resources": {"clusters": clusters, "listeners": [{"name": "demo", "address": {"socket_address": {"address": "0.0.0.0", "port_value": 8443}}, "filter_chains": [{"transport_socket": {"name": "envoy.transport_sockets.tls", "typed_config": tls}, "filters": [{"name": "envoy.filters.network.http_connection_manager", "typed_config": http}]}]}]}}
    (root / "envoy" / "envoy.json").write_text(json.dumps(config, indent=2))

def run_setup(configure_demo):
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", type=Path, default=Path("/credentials"))
    parser.add_argument("--mas-id-file", type=Path, default=Path("/demo-state/mas-id"))
    args = parser.parse_args()
    mas = args.mas_id_file.read_text().strip()
    if not mas:
        parser.error("MAS ID file is empty")
    configure_demo(args.root, mas)
