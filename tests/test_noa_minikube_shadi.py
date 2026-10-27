"""Offline SHADi topology and credential boundaries; no cluster or LLM required."""
import base64
import importlib.util
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("noa_minikube_shadi", ROOT / "demos/mini-kube/noa/runtime/shadi.py")
shadi = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(shadi)


class ShadiTopologyTests(unittest.TestCase):
    def test_specialists_use_native_mcp_senders_on_the_application_socket(self):
        for role in ('noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'):
            spec = self.workloads[role]['podSpec']
            app = next(c for c in spec['containers'] if c['name'] == 'app')
            self.assertIn('native-mcp-host', {c['name'] for c in spec['containers']})
            sender = next(c for c in spec['containers'] if c['name'] == 'native-mcp-host')
            self.assertEqual(sender['image'], 'test/slim-mcp-host:verified')
            self.assertIn({'name': 'MCP_ROLE', 'value': 'client'}, sender['env'])
            app_socket = next(v for v in app['volumeMounts'] if v['mountPath'] == '/run/mcp')
            host_socket = next(v for v in sender['volumeMounts'] if v['mountPath'] == '/run/host')
            self.assertEqual(app_socket['name'], host_socket['name'])
            self.assertNotIn('/credentials', {v['mountPath'] for v in app['volumeMounts']})

    def test_native_mcp_destination_has_its_own_server_identity_and_port(self):
        self.assertIn('noa-mcp-host', self.workloads)
        spec = self.workloads['noa-mcp-host']['podSpec']
        host = spec['containers'][0]
        self.assertIn({'name': 'MCP_ROLE', 'value': 'server'}, host['env'])
        self.assertEqual(host['ports'][0]['containerPort'], 46357)
        self.assertIn(shadi.credential_volume('noa-mcp'), spec['volumes'])
        self.assertEqual(shadi.build_inputs('native/mas:latest')['slim-mcp-host']['dockerfile'],
                         ROOT / 'deployments/docker/Dockerfile.ioc-slim-mcp-host')

    def setUp(self):
        self.base = json.loads((ROOT / "demos/mini-kube/noa/helm/values.yaml").read_text())
        self.images = {key: "test/" + key + ":verified" for key in shadi.IMAGES}
        self.values = shadi.values_overlay(self.base, self.images)
        self.workloads = self.values["workloads"]

    def test_six_existing_hosts_and_four_routes(self):
        containers = [c for w in self.workloads.values() for c in w["podSpec"]["containers"]]
        hosts = [c for c in containers if c["name"] == "shadi-host"]
        self.assertEqual(6, len(hosts))
        ingress = [c for c in hosts if {e["name"]: e["value"] for e in c["env"]}["HOST_ROLE"] == "ingress"]
        self.assertEqual(2, len(ingress))
        self.assertEqual(4, len(shadi.ROUTES))
        self.assertIn(("noa-caller", "noa-planner"), shadi.ROUTES)
        for name in shadi.HOSTS[3:]:
            self.assertIn(("noa-moderator", name), shadi.ROUTES)
        self.assertEqual(self.base["workloads"]["noa"]["imageKey"], "noa", "base values mutated")

    def test_sender_unix_sockets_share_pod_volume(self):
        for name, identity in (("noa", "noa-caller"), ("noa-moderator", "noa-moderator")):
            spec = self.workloads[name]["podSpec"]
            self.assertIn({"name": "host-socket", "emptyDir": {}}, spec["volumes"])
            for c in spec["containers"]:
                self.assertIn({"name": "host-socket", "mountPath": "/run/host"}, c["volumeMounts"])
            app, host = spec["containers"]
            self.assertFalse(any(m["mountPath"] == "/credentials" for m in app["volumeMounts"]))
            self.assertIn(shadi.credential_volume(identity), spec["volumes"])
            self.assertEqual(self.images["shadi-host"], host["image"])

    def test_receiver_hosts_deliver_to_real_shadi_runtime(self):
        for identity in ("noa-planner", *shadi.HOSTS[3:]):
            item = self.workloads[identity + "-host"]
            container = item["podSpec"]["containers"][0]
            variables = {e["name"]: e["value"] for e in container["env"]}
            dest = "http://noa-moderator:8000/shadi/ask" if identity == "noa-planner" else f"http://{identity}:8000/shadi/execute"
            self.assertEqual(dest, variables["HOST_EXECUTOR_URL"])
            self.assertEqual(46357, container["ports"][0]["containerPort"])
        for name in ("noa", "noa-moderator", *shadi.HOSTS[3:]):
            item = self.workloads[name]
            self.assertEqual("shadi-mas", item["imageKey"])
            self.assertFalse(item["adoptable"])
            app = item["podSpec"]["containers"][0]
            self.assertEqual(["/app/bin/python", "-m", "noa_demo.shadi"], app["command"])
            self.assertIn({"name": "demo-state", "configMap": {"name": "demo-state"}}, item["podSpec"]["volumes"])
        self.assertEqual(self.base["workloads"]["noa-mcp"], self.workloads["noa-mcp"])

    def test_private_mtls_verifier_and_reference_only_runtime(self):
        spec = self.workloads["enforcement-shadi-verifier"]["podSpec"]
        variables = {e["name"]: e["value"] for e in spec["containers"][0]["env"]}
        self.assertEqual("fail_closed", variables["ENFORCEMENT_FAILURE_POSTURE"])
        self.assertEqual("/credentials/ca.crt", variables["SHADI_VERIFIER_TLS_CA_FILE"])
        self.assertEqual("enforcement-mediation-core:8081", variables["AUDIT_JOURNAL_ADDRESS"])
        self.assertIn(shadi.credential_volume("verifier"), spec["volumes"])
        self.assertNotIn("hostNetwork", spec)
        self.assertEqual("shadi", shadi.build_inputs("native/image:version")["shadi-mas"]["args"][1])

    def test_first_install_has_no_existing_credentials(self):
        class EmptyCluster:
            def kubectl(self, *args, **kwargs):
                return ''  # kubectl get named secrets --ignore-not-found
        self.assertFalse(shadi.credentials_current(EmptyCluster(), 'real-mas', 'test-noa'))

    def test_invalid_credentials_listing_is_not_silently_ignored(self):
        class InvalidCluster:
            def kubectl(self, *args, **kwargs):
                return 'invalid JSON'
        with self.assertRaises(json.JSONDecodeError):
            shadi.credentials_current(InvalidCluster(), 'real-mas', 'test-noa')

    def test_prepare_reuses_compose_generator_and_scopes_secrets(self):
        calls, applied = [], []
        class Cluster:
            def kubectl(self, *args):
                return '{"items": []}'
            def apply(self, objects):
                applied.extend(objects)
        def command(*args):
            calls.append(args)
            output = Path(args[args.index("-v") + 1].split(":/output")[0])
            for identity in (*shadi.IDENTITIES, "verifier"):
                directory = output / identity
                directory.mkdir()
                names = ("ca.crt", "client.crt", "client.key", "config.json") if identity == "verifier" else (
                    "ca.crt", "client.crt", "client.key", "seed", "did", "members", "host.json")
                if identity in shadi.MCP_TOOLS or identity == 'noa-mcp':
                    names += ('mcp.json', 'mcp-secret')
                for name in names:
                    (directory / name).write_text("test identity")
        shadi.prepare(Cluster(), command, self.images, "real-mas", namespace="test-noa")
        self.assertIn("DEMO_HOST_DNS_SUFFIX=-host.test-noa.svc.cluster.local", calls[0])
        self.assertIn("--network", calls[0])
        self.assertIn("runpy.run_path('/opt/setup.py'", calls[0][-1])
        self.assertEqual(8, len(applied))
        self.assertIn('DEMO_MCP_TOOLS=' + json.dumps({
            'noa-schedule-agent': ['list_schedule_documents', 'read_schedule_document'],
            'noa-itinerary-agent': ['query_graph_database', 'calculate'],
            'noa-concierge-agent': ['list_concierge_documents', 'read_concierge_document', 'calculate']}), calls[0])
        class Existing:
            def kubectl(self, *args):
                return json.dumps({"items": applied})
        self.assertFalse(shadi.prepare(Existing(), command, self.images, "real-mas", namespace="test-noa"))
        self.assertFalse(shadi.credentials_current(Existing(), "different-mas", "test-noa"))
        self.assertEqual(1, len(calls))
        for secret in applied:
            self.assertEqual("test-noa", secret["metadata"]["namespace"])
            self.assertNotIn("ca.key", secret["data"])
            self.assertEqual(b"test identity", base64.b64decode(secret["data"]["client.key"]))
        self.assertNotIn("test identity", json.dumps(self.values))
        with self.assertRaises(ValueError):
            shadi.prepare(Cluster(), command, self.images, "", namespace="test-noa")


class ShadiEvidenceTests(unittest.TestCase):
    def test_all_routes_require_linked_authorization_and_real_execution(self):
        spec = importlib.util.spec_from_file_location("noa_minikube_shadi_verification", ROOT / "demos/mini-kube/noa/verification/shadi.py")
        verify = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(verify)
        before = {name: 1 for name in verify.COUNTERS}
        after = {name: 2 for name in verify.COUNTERS}
        records = []
        for index, (source, destination) in enumerate(verify.ROUTES):
            records.append({"sourceAgentId": source, "destinationAgentId": destination,
                            "auditRecordId": str(index), "authorization": {"point": "sender"},
                            "returnedDisposition": "DISPOSITION_ACTION_ALLOW"})
            records.append({"sourceAgentId": source, "destinationAgentId": destination,
                            "responseObservation": {"authorizationRecordId": str(index)}})
        verify.assert_allowed(records, before, after)
        with self.assertRaises(AssertionError):
            verify.assert_allowed(records[:-1], before, after)
        with self.assertRaises(AssertionError):
            verify.assert_allowed(records, before, before)
        records[-1]["responseObservation"]["errorCode"] = "remote_error"
        with self.assertRaises(AssertionError):
            verify.assert_allowed(records, before, after)


if __name__ == "__main__":
    unittest.main()
