"""Generate local-only workload credentials and operator configuration, never policy."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess

AGENTS = ["chat-client", "loan-advisor", "credit-bureau-agent", "fraud-agent"]
ROUTES = [("loan", "chat-client", "loan-advisor"), ("credit", "loan-advisor", "credit-bureau-agent"), ("fraud", "loan-advisor", "fraud-agent")]


def openssl(*args):
    subprocess.run(["openssl", *map(str, args)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def configure(root, adapter, mas, *, agents=None, routes=None,
              uri_prefix='spiffe://financial-demo/', agent_ids=None, upstream_port=8082, protocol='a2a'):
    agents = AGENTS if agents is None else agents
    routes = ROUTES if routes is None else routes
    agent_ids = {name: name for name in agents} if agent_ids is None else agent_ids
    root.mkdir(parents=True, exist_ok=True)
    if adapter == 'shadi':
        from hosted_config import configure_hosted
        configure_hosted(root, mas,
            [{'name': name, 'agent_id': name, 'slim_name': f'ioc/hooks/{name}'} for name in AGENTS],
            [(source, dest) for _, source, dest in ROUTES], 'spiffe://financial-demo/')
        return
    if adapter == "shadi" and not all((root / name / "seed").exists() for name in AGENTS):
        # The init command writes only to /credentials, mounted to this root.
        subprocess.run(["hooks-host", "init", *AGENTS], check=True)
    if not (root / "ca.crt").exists():
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30", "-subj", "/CN=Financial demo CA", "-keyout", root / "ca.key", "-out", root / "ca.crt")
    for name in [*agents, "envoy", "shadi-hooks"]:
        directory = root / name
        directory.mkdir(exist_ok=True)
        for kind in ["client", "server"]:
            cert = directory / f"{kind}.crt"
            if not cert.exists():
                openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}", "-keyout", directory / f"{kind}.key", "-out", directory / "request.csr")
                extension = directory / "extensions.cnf"
                extension.write_text(f"subjectAltName=DNS:{name},URI:{uri_prefix}{name}\nextendedKeyUsage={kind}Auth\n")
                openssl("x509", "-req", "-in", directory / "request.csr", "-CA", root / "ca.crt", "-CAkey", root / "ca.key", "-CAcreateserial", "-days", "30", "-extfile", extension, "-out", cert)
            openssl("x509", "-checkend", "3600", "-noout", "-in", cert)
        shutil.copyfile(root / "ca.crt", directory / "ca.crt")
        # Each container mounts its own directory only. Parent is private on host.
        for file in directory.iterdir():
            file.chmod(0o644)
        (directory / "mas-id").write_text(mas)
        if name in agents:
            (directory / 'scope.json').write_text(json.dumps({'source': agent_ids[name],
                'destinations': {dest: agent_ids[dest] for _, source, dest in routes if source == name}}))
    if adapter == "shadi":
        config = {"bridges": [{"certificate_uri": f"spiffe://financial-demo/{name}", "mas_id": mas, "agent_id": name, "local_agent": name, "did": (root / name / "did").read_text().strip(), "slim_name": f"ioc/hooks/{name}"} for name in AGENTS], "routes": [{"source": source, "destination": dest} for _, source, dest in ROUTES]}
        (root / "shadi-hooks" / "hooks.json").write_text(json.dumps(config, indent=2))
    else:
        bound_routes = [{"path": f"/{path}", "mas_id": mas, "source_agent_id": agent_ids[source], "destination_agent_id": agent_ids[dest], "source_uri_san": uri_prefix + source, "upstream_cluster": dest, "protocol": protocol, "item_kind": "l9_message", "operating_model": "white-box"} for path, source, dest in routes]
        (root / "envoy" / "sidecar-spec.json").write_text(json.dumps({"mediation": {"inbound": {"routes": bound_routes}}}, indent=2))
        clusters = [{"name": dest, "type": "STRICT_DNS", "connect_timeout": "2s", "load_assignment": {"cluster_name": dest, "endpoints": [{"lb_endpoints": [{"endpoint": {"address": {"socket_address": {"address": dest, "port_value": upstream_port}}}}]}]}} for _, _, dest in routes]
        http = {"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "stat_prefix": "financial", "route_config": {"name": "financial", "virtual_hosts": [{"name": "financial", "domains": ["*"], "routes": [{"match": {"path": f"/{path}"}, "route": {"cluster": dest, "prefix_rewrite": "/", "timeout": "240s"}} for path, _, dest in routes]}]}, "http_filters": [
            {"name": "envoy.filters.http.wasm", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm", "config": {"name": "ioc.traceparent", "root_id": "ioc_traceparent", "vm_config": {"vm_id": "ioc_traceparent_vm", "runtime": "envoy.wasm.runtime.v8", "code": {"local": {"filename": "/wasm/ioc_traceparent.wasm"}}}}}},
            {"name": "envoy.filters.http.golang", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config", "library_id": "ioc-sidecar-core", "library_path": "/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": {"@type": "type.googleapis.com/google.protobuf.StringValue", "value": json.dumps({"spec_path": "/credentials/sidecar-spec.json", "direction": "inbound"})}}},
            {"name": "envoy.filters.http.router", "typed_config": {"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}}]}
        tls = {"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext", "require_client_certificate": True, "common_tls_context": {"tls_certificates": [{"certificate_chain": {"filename": "/credentials/server.crt"}, "private_key": {"filename": "/credentials/server.key"}}], "validation_context": {"trusted_ca": {"filename": "/credentials/ca.crt"}}}}
        config = {"static_resources": {"clusters": clusters, "listeners": [{"name": "financial", "address": {"socket_address": {"address": "0.0.0.0", "port_value": 8443}}, "filter_chains": [{"transport_socket": {"name": "envoy.transport_sockets.tls", "typed_config": tls}, "filters": [{"name": "envoy.filters.network.http_connection_manager", "typed_config": http}]}]}]}}
        (root / "envoy" / "envoy.json").write_text(json.dumps(config, indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--adapter", choices=["shadi", "envoy"], required=True)
    parser.add_argument("--root", type=Path, default=Path("/credentials"))
    parser.add_argument("--mas-id-file", type=Path, default=Path("/demo-state/mas-id"))
    args = parser.parse_args()
    configure(args.root, args.adapter, args.mas_id_file.read_text().strip())
