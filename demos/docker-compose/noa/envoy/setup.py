"""NOA's explicit ingress, A2A, LLM and MCP routes and identities."""
import json
import os
from pathlib import Path
import sys
from urllib.parse import urlsplit

sys.path.insert(0, "/opt" if Path("/opt/envoy_helpers.py").is_file()
                else str(Path(__file__).resolve().parents[3] / "shared/envoy/config"))
from envoy_helpers import configure as configure_routes, run_setup


def configure(root, mas):
    specialists = ["schedule_agent", "itinerary_agent", "concierge_agent"]
    agents = ["noa-caller", "noa-moderator", *["noa-" + a.replace("_", "-") for a in specialists]]
    configure_routes(root, mas, agents=agents,
        routes=[("a2a/" + agent + "/message:send", "noa-moderator", "noa-" + agent.replace("_", "-")) for agent in specialists],
        uri_prefix="spiffe://noa-a2a-demo/", upstream_port=8000)
    spec_path, config_path = root / "envoy/sidecar-spec.json", root / "envoy/envoy.json"
    spec, config = json.loads(spec_path.read_text()), json.loads(config_path.read_text())
    bound = spec["mediation"]["inbound"]["routes"]
    http = config["static_resources"]["listeners"][0]["filter_chains"][0]["filters"][0]["typed_config"]
    forwarding = http["route_config"]["virtual_hosts"][0]["routes"]
    for route in forwarding:
        route["route"]["prefix_rewrite"] = "/message:send"
    http["access_log"] = [{"name": "envoy.access_loggers.stdout", "typed_config": {
        "@type": "type.googleapis.com/envoy.extensions.access_loggers.stream.v3.StdoutAccessLog",
        "log_format": {"json_format": {"path": "%REQ(:PATH)%", "status": "%RESPONSE_CODE%",
            "upstream": "%UPSTREAM_CLUSTER%", "traceparent": "%REQ(TRACEPARENT)%"}}}}]
    def add(path, agent, destination, protocol, item, rewrite):
        source = "noa-" + agent.replace("_", "-")
        bound.append({"path": path, "mas_id": mas, "source_agent_id": source,
            "destination_agent_id": destination, "source_uri_san": "spiffe://noa-a2a-demo/" + source,
            "upstream_cluster": destination, "protocol": protocol, "item_kind": item, "operating_model": "white-box"})
        forwarding.append({"match": {"path": path},
            "route": {"cluster": destination, "prefix_rewrite": rewrite, "timeout": "240s"}})
    for agent in specialists:
        add("/a2a/" + agent + "/message:stream", "moderator", "noa-" + agent.replace("_", "-"), "a2a", "l9_message", "/message:stream")
    add("/ingress/ask", "caller", "noa-planner", "http", "l9_message", "/ask")
    for agent in specialists:
        add("/mcp-call/" + agent, agent, "noa-mcp", "mcp", "tool_call", "/mcp")
        add("/mcp-control/" + agent, agent, "noa-mcp", "mcp", "l9_message", "/mcp")
    gateway = urlsplit(os.getenv("AI_GATEWAY_BASE_URL", "https://gateway.example.test/v1"))
    if gateway.scheme not in ("https", "http") or not gateway.hostname or gateway.query or gateway.fragment or gateway.username:
        raise ValueError("AI_GATEWAY_BASE_URL must be a plain HTTP(S) base URL")
    for agent in ["moderator", *specialists]:
        add("/llm/" + agent + "/v1/chat/completions", agent, "noa-llm", "llm", "l9_message", gateway.path.rstrip("/") + "/chat/completions")
        forwarding[-1]["route"]["host_rewrite_literal"] = gateway.netloc
    for destination, host, port in [("noa-planner", "noa-moderator", 8000), ("noa-mcp", "noa-mcp", 8001),
                                    ("noa-llm", gateway.hostname, gateway.port or (443 if gateway.scheme == "https" else 80))]:
        config["static_resources"]["clusters"].append({"name": destination, "type": "STRICT_DNS", "connect_timeout": "2s",
            "load_assignment": {"cluster_name": destination, "endpoints": [{"lb_endpoints": [{"endpoint": {
                "address": {"socket_address": {"address": host, "port_value": port}}}}]}]}})
    if gateway.scheme == "https":
        config["static_resources"]["clusters"][-1]["transport_socket"] = {
            "name": "envoy.transport_sockets.tls", "typed_config": {
                "@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext",
                "sni": gateway.hostname, "common_tls_context": {"validation_context": {
                    "trusted_ca": {"filename": "/etc/ssl/certs/ca-certificates.crt"},
                    "match_typed_subject_alt_names": [{"san_type": "DNS", "matcher": {"exact": gateway.hostname}}]}}}}
    # Readiness is not an agent operation; all other unconfigured paths get Envoy's 404.
    forwarding.append({"match": {"path": "/readiness", "headers": [{"name": ":method", "string_match": {"exact": "GET"}}]},
        "route": {"cluster": "noa-planner", "prefix_rewrite": "/ready", "timeout": "5s"}})
    spec_path.write_text(json.dumps(spec, indent=2))
    config_path.write_text(json.dumps(config, indent=2))


if __name__ == "__main__":
    run_setup(configure)
