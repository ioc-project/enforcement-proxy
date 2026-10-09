"""Generate local-only workload credentials and operator configuration, never policy."""
import argparse
import json
from pathlib import Path
import shutil
import os
import subprocess

AGENTS = ["chat-client", "loan-advisor", "credit-bureau-agent", "fraud-agent"]
ROUTES = [("loan", "chat-client", "loan-advisor"), ("credit", "loan-advisor", "credit-bureau-agent"), ("fraud", "loan-advisor", "fraud-agent")]


def openssl(*args):
    subprocess.run(["openssl", *map(str, args)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def configure(root, mas, *, agents=None, routes=None, agent_ids=None,
              uri_prefix="spiffe://financial-demo/", upstream_port=8082, protocol="a2a"):
    agents = AGENTS if agents is None else agents
    routes = ROUTES if routes is None else routes
    agent_ids = {name: name for name in agents} if agent_ids is None else agent_ids
    root.mkdir(parents=True, exist_ok=True)
    if not (root / "ca.crt").exists():
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30", "-subj", "/CN=Financial demo CA", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign", "-keyout", root / "ca.key", "-out", root / "ca.crt")
    (root / "ca.key").chmod(0o600)
    for name in [*agents, "envoy"]:
        directory = root / name
        directory.mkdir(exist_ok=True)
        for kind in (["server"] if name == "envoy" else ["client"]):
            cert = directory / f"{kind}.crt"
            if not cert.exists():
                openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}", "-keyout", directory / f"{kind}.key", "-out", directory / "request.csr")
                extension = directory / "extensions.cnf"
                extension.write_text(f"subjectAltName=DNS:{name},URI:{uri_prefix}{name}\nextendedKeyUsage={kind}Auth\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nsubjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid,issuer\n")
                openssl("x509", "-req", "-in", directory / "request.csr", "-CA", root / "ca.crt", "-CAkey", root / "ca.key", "-CAcreateserial", "-days", "30", "-extfile", extension, "-out", cert)
            openssl("x509", "-checkend", "3600", "-noout", "-in", cert)
        shutil.copyfile(root / "ca.crt", directory / "ca.crt")
        # Each container mounts its own directory only. Parent is private on host.
        for file in directory.iterdir():
            file.chmod(0o600 if file.suffix == ".key" else 0o644)
            os.chown(file, 65532, 65532)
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


def configure_noa(root, mas):
    specialists = ["schedule_agent", "itinerary_agent", "concierge_agent"]
    agents = ["noa-moderator", *["noa-" + a.replace("_", "-") for a in specialists]]
    configure(root, mas, agents=agents,
        routes=[(dest, "noa-moderator", dest) for dest in agents[1:]],
        uri_prefix="spiffe://noa-a2a-demo/", upstream_port=8081)
    spec_path, config_path = root / "envoy/sidecar-spec.json", root / "envoy/envoy.json"
    spec, config = json.loads(spec_path.read_text()), json.loads(config_path.read_text())
    bound = spec["mediation"]["inbound"]["routes"]
    http = config["static_resources"]["listeners"][0]["filter_chains"][0]["filters"][0]["typed_config"]
    forwarding = http["route_config"]["virtual_hosts"][0]["routes"]
    def add(path, agent, destination, protocol, item, rewrite):
        source = "noa-" + agent.replace("_", "-")
        bound.append({"path": path, "mas_id": mas, "source_agent_id": source,
            "destination_agent_id": destination, "source_uri_san": "spiffe://noa-a2a-demo/" + source,
            "upstream_cluster": destination, "protocol": protocol, "item_kind": item, "operating_model": "white-box"})
        forwarding.append({"match": {"path": path, "headers": [{"name": ":method", "string_match": {"exact": "POST"}}]},
            "route": {"cluster": destination, "prefix_rewrite": rewrite, "timeout": "240s"}})
    for agent in specialists:
        add("/mcp-call/" + agent, agent, "noa-mcp", "mcp", "tool_call", "/mcp")
        add("/mcp-control/" + agent, agent, "noa-mcp", "mcp", "l9_message", "/mcp")
        for method, status in [("GET", 405), ("DELETE", 202)]:
            forwarding.append({"match": {"path": "/mcp-session/" + agent,
                "headers": [{"name": ":method", "string_match": {"exact": method}}]}, "direct_response": {"status": status}})
    for agent in ["moderator", *specialists]:
        add("/llm/" + agent + "/v1/chat/completions", agent, "noa-llm", "llm", "l9_message", "/v1/chat/completions")
    for destination, port in [("noa-mcp", 8001), ("noa-llm", 8081)]:
        config["static_resources"]["clusters"].append({"name": destination, "type": "STRICT_DNS", "connect_timeout": "2s",
            "load_assignment": {"cluster_name": destination, "endpoints": [{"lb_endpoints": [{"endpoint": {
                "address": {"socket_address": {"address": destination, "port_value": port}}}}]}]}})
    spec_path.write_text(json.dumps(spec, indent=2))
    config_path.write_text(json.dumps(config, indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", type=Path, default=Path("/credentials"))
    parser.add_argument("--mas-id-file", type=Path, default=Path("/demo-state/mas-id"))
    parser.add_argument("--scenario", choices=["financial", "sre", "noa", "noa-a2a"], default="financial")
    args = parser.parse_args()
    mas = args.mas_id_file.read_text().strip()
    if args.scenario == "financial":
        configure(args.root, mas)
    elif args.scenario == "noa-a2a":
        configure_noa(args.root, mas)
    else:
        source, dest = ("triage", "remediation-agent") if args.scenario == "sre" else ("noa-caller", "noa-planner")
        configure(args.root, mas, agents=[source, dest], routes=[(dest, source, dest)],
            uri_prefix=f"spiffe://{args.scenario}-demo/", upstream_port=8080 if args.scenario == "sre" else 8081, protocol="http")
