"""Financial Assistant topology; generic certificate/config generation is shared."""
from pathlib import Path
import sys

sys.path.insert(0, "/opt" if Path("/opt/envoy_helpers.py").is_file()
                else str(Path(__file__).resolve().parents[3] / "shared/envoy/config"))
from envoy_helpers import configure as configure_routes, run_setup

AGENTS = ["chat-client", "loan-advisor", "credit-bureau-agent", "fraud-agent"]
ROUTES = [("loan", "chat-client", "loan-advisor"), ("credit", "loan-advisor", "credit-bureau-agent"), ("fraud", "loan-advisor", "fraud-agent")]


def configure(root, mas):
    configure_routes(root, mas, agents=AGENTS, routes=ROUTES,
                     uri_prefix="spiffe://financial-demo/", upstream_port=8082)


if __name__ == "__main__":
    run_setup(configure)
