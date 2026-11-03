"""Mcp guard contracts."""
import ctypes
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import os


ROOT = Path(__file__).resolve().parents[2]
RUNTIME = ROOT / "demos/mini-kube/noa/runtime"
sys.path.insert(0, str(RUNTIME))
COMPOSE_RUNTIME = ROOT / 'deployments/compose/enforcement-proxy-runtime'


class McpBoundaryTest(unittest.TestCase):
    def test_mcp_loopback_host_rewrite_preserves_other_route_authorities(self):
        import yaml
        from string import Template
        import chart_values
        text = (ROOT / "demos/docker-compose/noa/config/envoy/envoy.yaml").read_text()
        compose = yaml.safe_load(Template(text).substitute(
            GATEWAY_HOST='"provider.example"', GATEWAY_PORT="9443",
            GATEWAY_AUTHORITY='"provider.example:9443"', GATEWAY_PATH='"/v1/chat/completions"', GATEWAY_TLS=""))
        mini = chart_values.values(mas_id="test-mas", env={"DEMO_ADAPTER": "envoy", "AI_GATEWAY_BASE_URL": "https://provider.example:9443/v1"})
        for name, config in (("Compose", compose), ("Minikube", yaml.safe_load(mini["configs"]["envoy.yaml"]))):
            with self.subTest(infrastructure=name):
                manager = config["static_resources"]["listeners"][0]["filter_chains"][0]["filters"][0]["typed_config"]
                routes = manager["route_config"]["virtual_hosts"][0]["routes"]
                mcp = [r["route"] for r in routes if r["route"]["cluster"] == "noa-mcp"]
                self.assertEqual(len(mcp), 6)
                for route in mcp:
                    self.assertEqual(route.get("host_rewrite_literal"), "127.0.0.1:8001", "Loopback FastMCP rejects the original gateway Host")
                    self.assertEqual(route["prefix_rewrite"], "/mcp")
                for route in routes:
                    target = route["route"]
                    if target["cluster"] != "noa-mcp":
                        self.assertEqual(target.get("host_rewrite_literal"), "provider.example:9443" if target["cluster"] == "noa-llm" else None)

    def test_guard_does_not_change_ui_image_security_requirements(self):
        import helm_deploy
        def command(*args, **kwargs):
            return subprocess.run([str(x) for x in args], input=kwargs.get('data'), capture_output=True, text=True, check=True).stdout
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter), patch.dict('os.environ', {'DEMO_ADAPTER': adapter}):
                _, objects = helm_deploy.render(command, mas_id='test-mas')
                ui = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa-ui')
                self.assertNotIn('securityContext', ui['spec']['template']['spec']['containers'][0])

    def test_helm_merge_cannot_restore_removed_mcp_backend(self):
        import chart_values
        import helm_deploy
        def command(*args, **kwargs):
            return subprocess.run([str(x) for x in args], input=kwargs.get("data"), capture_output=True, text=True, check=True).stdout
        for adapter in ("envoy", "shadi"):
            with self.subTest(adapter=adapter), patch.dict("os.environ", {"DEMO_ADAPTER": adapter}):
                raw, objects = helm_deploy.render(command, mas_id="test-mas")
                self.assertFalse(any(o["kind"] in ("Deployment", "Service") and o["metadata"]["name"] == "noa-mcp" for o in objects), "Helm restored the chart default MCP backend")

    def test_compose_backends_share_only_guarded_receiver_namespace(self):
        import yaml
        base = ROOT / "demos/docker-compose/noa/compose"
        common = yaml.safe_load((base / "compose.yaml").read_text())["services"]
        self.assertIn("mcp-network", common)
        guard = common["mcp-ingress-guard"]
        self.assertEqual(guard["network_mode"], "service:mcp-network")
        self.assertEqual(set(guard["cap_add"]), {"NET_ADMIN", "BPF"})
        for adapter, receiver in (("envoy", "enforcement-envoy"), ("shadi", "noa-mcp-host")):
            services = yaml.safe_load((base / ("compose." + adapter + ".yaml")).read_text())["services"]
            for name in (receiver, "noa-mcp"):
                self.assertEqual(services[name]["network_mode"], "service:mcp-network")
                self.assertNotIn("networks", services[name])
                self.assertEqual(services[name]["depends_on"]["mcp-ingress-guard"]["condition"], "service_completed_successfully")
                self.assertEqual(services[name]["cap_drop"], ["ALL"])
            self.assertEqual(services["noa-mcp"]["environment"]["MCP_SERVER_HOST"], "127.0.0.1")

    def test_both_adapters_remove_direct_backend_and_gate_startup_with_ebpf(self):
        import chart_values
        for adapter, receiver in (("envoy", "envoy"), ("shadi", "noa-mcp-host")):
            with self.subTest(adapter=adapter):
                values = chart_values.values(mas_id="test-mas", env={"DEMO_ADAPTER": adapter})
                self.assertNotIn("noa-mcp", values["workloads"])
                pod = values["workloads"][receiver]["podSpec"]
                backend = next(c for c in pod["containers"] if c["name"] == "mcp-backend")
                env = {e["name"]: e.get("value") for e in backend["env"]}
                self.assertEqual(env["MCP_SERVER_HOST"], "127.0.0.1")
                self.assertEqual(backend["readinessProbe"]["exec"]["command"][0], "/app/bin/python")
                self.assertNotIn("tcpSocket", backend["readinessProbe"])
                init = pod["initContainers"][0]
                self.assertEqual(init["name"], "mcp-ingress-guard")
                self.assertEqual(init["securityContext"]["capabilities"]["drop"], ["ALL"])
                self.assertEqual(set(init["securityContext"]["capabilities"]["add"]), {"NET_ADMIN", "BPF"})
                self.assertFalse(init["securityContext"].get("privileged", False))
                self.assertFalse(pod.get("hostNetwork", False))
                for c in pod["containers"]:
                    self.assertEqual(c["securityContext"]["capabilities"]["drop"], ["ALL"])
                for name in ("noa", "noa-schedule-agent", "noa-itinerary-agent", "noa-concierge-agent"):
                    for container in values["workloads"][name]["podSpec"]["containers"]:
                        self.assertEqual(container.get("securityContext", {}).get("capabilities", {}).get("drop"), ["ALL"])
                if adapter == "envoy":
                    import yaml
                    config = yaml.safe_load(values['configs']['envoy.yaml'])
                    cluster = next(c for c in config['static_resources']['clusters'] if c['name'] == 'noa-mcp')
                    address = cluster['load_assignment']['endpoints'][0]['lb_endpoints'][0]['endpoint']['address']['socket_address']
                    self.assertEqual(address, {'address': '127.0.0.1', 'port_value': 8001})

    def test_packet_policy_blocks_direct_backend_including_fragments_and_ipv6(self):
        source = ROOT / "backend/bpf/mcp_ingress/mcp_ingress.c"
        self.assertTrue(source.is_file(), "missing actual eBPF ingress program")
        with tempfile.TemporaryDirectory() as directory:
            library = Path(directory) / "guard.so"
            subprocess.run([shutil.which("cc"), "-shared", "-fPIC", "-DMCP_GUARD_TEST", str(source), "-o", str(library)], check=True)
            guard = ctypes.CDLL(str(library)).mcp_guard_packet
            guard.argtypes = (ctypes.c_void_p, ctypes.c_size_t)
            guard.restype = ctypes.c_int
            def packet(port=8001, protocol=6, fragment=0):
                frame = bytearray(54)
                frame[12:14] = b"\x08\x00"
                frame[14] = 0x45
                frame[20:22] = fragment.to_bytes(2, "big")
                frame[23] = protocol
                frame[36:38] = port.to_bytes(2, "big")
                return bytes(frame)
            for frame in (packet(), packet(fragment=0x2000), packet(fragment=1), b"\x00" * 12 + b"\x86\xdd" + b"\x00" * 40):
                self.assertEqual(guard(frame, len(frame)), 2)
            for frame in (packet(46357), packet(8444), packet(4318), packet(53, protocol=17)):
                self.assertEqual(guard(frame, len(frame)), 0)
            self.assertEqual(guard(b"short", 5), 2)
            options = bytearray(packet(46357))
            options[14] = 0x46
            self.assertEqual(guard(bytes(options), len(options)), 2)




if __name__ == "__main__":
    unittest.main()
