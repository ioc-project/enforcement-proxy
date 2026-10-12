"""SRE topology; generic certificate/config generation is shared."""
from pathlib import Path
import sys

sys.path.insert(0, "/opt" if Path("/opt/envoy_helpers.py").is_file()
                else str(Path(__file__).resolve().parents[3] / "shared/envoy/config"))
from envoy_helpers import configure as configure_routes, run_setup


def configure(root, mas):
    configure_routes(root, mas, agents=["triage", "remediation-agent"],
                     routes=[("remediation-agent", "triage", "remediation-agent")],
                     uri_prefix="spiffe://sre-demo/", upstream_port=8080, protocol="http")


if __name__ == "__main__":
    run_setup(configure)
