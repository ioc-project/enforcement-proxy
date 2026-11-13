# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Native OpenShell contracts; no cluster writes or substitute runtime evidence."""

from copy import deepcopy
import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock
from test_example_mas_k8s_lifecycle import native_modules, canonical


class ExampleOpenShell(unittest.TestCase):
    def setUp(self):
        scope = native_modules()
        self.driver = scope.__enter__()
        self.addCleanup(scope.__exit__, None, None, None)

    def test_all_adapters_keep_the_same_complete_canonical_input(self):
        ids = canonical(self.driver)
        original = deepcopy(ids)
        for adapter in ("envoy", "shadi", "openshell"):
            entry = self.driver.identity.entry(ids, adapter)
            self.assertEqual(json.loads(entry["identity"]), original)
        self.assertEqual(ids, original)

    def test_native_templates_keep_stopped_sources_and_only_application_facts(self):
        import workloads

        result = workloads.configure(
            {"images": {}}, {"DEMO_ADAPTER": "openshell"}, activate=True
        )
        self.assertEqual(set(result["application"]), {"coordinator", "worker", "mcp"})
        for role, workload in result["application"].items():
            self.assertEqual(workload["replicas"], 0)
            self.assertEqual(
                workload["deploymentAnnotations"]["ioc.cisco.com/openshell-replicas"],
                "1",
            )
            pod = workload["podSpec"]
            self.assertFalse(pod["automountServiceAccountToken"])
            self.assertNotIn("volumes", pod)
            self.assertNotIn("securityContext", pod)
            app = pod["containers"][0]
            self.assertEqual(
                app["command"], ["/usr/local/bin/python", "-m", "example_mas"]
            )
            self.assertNotIn("volumeMounts", app)
            self.assertNotIn("resources", app)
            facts = {e["name"]: e["value"] for e in app["env"]}
            self.assertEqual(facts["EXAMPLE_TRANSPORT"], "http")
            self.assertEqual(
                facts["HTTP_CA_FILE"],
                "/run/openshell-supervisor-ca/material/ca-bundle.crt",
            )
            self.assertEqual(
                facts["OTLP_HTTP_ENDPOINT"],
                "http://otel-collector.ioc-example-mas-demo.svc.cluster.local:4318",
            )
            self.assertNotIn("MAS_ID", facts)
            self.assertNotIn("AGENT_ID", facts)
        facts = {
            e["name"]: e["value"]
            for e in result["application"]["mcp"]["podSpec"]["containers"][0]["env"]
        }
        self.assertEqual(facts["MCP_SERVER_HOST"], "0.0.0.0")

    def test_only_required_middleware_and_operator_images_are_acquired(self):
        self.assertEqual(
            self.driver.image_manager.native_keys("openshell"),
            ("operator", "openshell-middleware"),
        )

    def test_native_substrate_refuses_unsupported_runtime_before_installation(self):
        import openshell_runtime

        cluster = mock.Mock()
        for runtime, strict in [("docker://27", True), ("containerd://2", False)]:
            cluster.kubectl.return_value = json.dumps(
                {
                    "items": [
                        {
                            "status": {
                                "nodeInfo": {"containerRuntimeVersion": runtime},
                                "features": {"supplementalGroupsPolicy": strict},
                            }
                        }
                    ]
                }
            )
            with self.subTest(runtime=runtime, strict=strict), self.assertRaisesRegex(
                ValueError, "Strict"
            ):
                openshell_runtime.require_strict_runtime(cluster)
        cluster.apply.assert_not_called()

    def test_helm_preserves_native_tunnels_for_every_declared_service(self):
        import chart_values

        values = chart_values.values(env={"DEMO_ADAPTER": "openshell"}, activate=False)
        values["nativeServiceRouting"] = {
            r: {
                "selector": {"ioc.cisco.com/openshell-role": "client"},
                "ports": [
                    {
                        "name": "http",
                        "port": 8001 if r == "mcp" else 8000,
                        "targetPort": 20001,
                    }
                ],
            }
            for r in ("coordinator", "worker", "mcp")
        }
        raw, objects = self.driver.helm_deploy.render(
            self.driver.command, resolved=values
        )
        services = {o["metadata"]["name"]: o for o in objects if o["kind"] == "Service"}
        for role in values["nativeServiceRouting"]:
            self.assertEqual(
                services[role]["spec"], values["nativeServiceRouting"][role]
            )
        deployments = {
            o["metadata"]["name"]: o for o in objects if o["kind"] == "Deployment"
        }
        for role in values["nativeServiceRouting"]:
            source = deployments[self.driver.names.deployment(role)]
            self.assertEqual(source["spec"]["replicas"], 0)
            self.assertEqual(
                source["metadata"]["annotations"]["ioc.cisco.com/openshell-replicas"],
                "1",
            )

    def grant_snapshot(self):
        import hashlib
        from datetime import datetime, timedelta, timezone

        ids = canonical(self.driver)
        now = datetime.now(timezone.utc)
        source = {
            "metadata": {
                "name": self.driver.SOURCE,
                "namespace": self.driver.OPERATOR_NAMESPACE,
                "uid": "source",
            },
            "data": {
                "namespace": self.driver.NAMESPACE,
                "adapter": "openshell",
                "identity.yaml": json.dumps(ids),
            },
        }
        config = {
            "gateway_id": "binding",
            "sandboxes": [
                {
                    "sandbox_id": role,
                    "workload_ref": member["workload_ref"],
                    "mas_id": ids["mas_id"],
                    "agent_id": member.get("agent_id") or member["mcp_server_id"],
                    "routes": [],
                }
                for role, member in zip(self.driver.names.ROLES, ids["workloads"])
            ],
        }
        raw = json.dumps(config)
        gate = {
            "epoch": "example-mas-minikube:binding-uid",
            "generation": "generation",
            "revision": 1,
            "revoked": False,
            "expires_at": (now + timedelta(seconds=30)).isoformat(),
            "pods": {
                "middleware-pod": [
                    w["workload_ref"].split("/Deployment:")[1] + "-0"
                    for w in ids["workloads"]
                ]
            },
        }
        binding = {
            "kind": "MediationBinding",
            "metadata": {
                "name": "binding",
                "uid": "binding-uid",
                "generation": 1,
                "annotations": {"ioc.cisco.com/openshell-source": "true"},
            },
            "spec": {
                "masUID": "source",
                "deploymentUID": "source",
                "masID": ids["mas_id"],
                "identityRevision": self.driver.activation.identity_revision(ids),
                "configurationHash": "generation",
            },
            "status": {
                "phase": "Active",
                "observedGeneration": 1,
                "desiredGeneration": "generation",
                "runtimeGate": gate,
                "conditions": [
                    {"type": k, "status": "True", "observedGeneration": 1}
                    for k in ("DeploymentPatched", "ProxyReady", "Qualified")
                ],
            },
        }
        pod = {
            "kind": "Pod",
            "metadata": {
                "uid": "middleware-pod",
                "labels": {
                    "ioc.cisco.com/binding": "binding",
                    "ioc.cisco.com/openshell-role": "middleware",
                },
                "annotations": {
                    "ioc.cisco.com/configuration-hash": "generation",
                    "ioc.cisco.com/registry-sha256": hashlib.sha256(
                        raw.encode()
                    ).hexdigest(),
                },
            },
            "spec": {
                "volumes": [{"name": "config", "configMap": {"name": "registry"}}]
            },
            "status": {"conditions": [{"type": "Ready", "status": "True"}]},
        }
        cm = {
            "kind": "ConfigMap",
            "immutable": True,
            "metadata": {
                "name": "registry",
                "labels": {"ioc.cisco.com/binding": "binding"},
                "annotations": {"ioc.cisco.com/binding-uid": "binding-uid"},
            },
            "data": {"middleware.json": raw},
        }
        originals = [
            {
                "kind": "Deployment",
                "metadata": {
                    "name": w["workload_ref"].split("/Deployment:")[1],
                    "annotations": {"ioc.cisco.com/openshell-binding": "binding"},
                },
                "spec": {"replicas": 0},
            }
            for w in ids["workloads"]
        ]
        return source, [binding, pod, cm, *originals], ids, now

    def test_current_grant_rejects_stale_identity_registry_and_running_sources(self):
        import openshell_runtime

        source, rows, ids, now = self.grant_snapshot()
        self.assertTrue(openshell_runtime.grants_ready(source, rows, ids, now))
        for change in (
            "revision",
            "registry",
            "source_running",
            "extra_slot",
            "expired",
        ):
            current = deepcopy(rows)
            if change == "revision":
                current[0]["spec"]["identityRevision"] = "stale"
            elif change == "registry":
                current[2]["data"]["middleware.json"] = "{}"
            elif change == "source_running":
                current[3]["spec"]["replicas"] = 1
            elif change == "extra_slot":
                current[0]["status"]["runtimeGate"]["pods"]["middleware-pod"].append(
                    "foreign-slot"
                )
            else:
                current[0]["status"]["runtimeGate"][
                    "expires_at"
                ] = "2000-01-01T00:00:00+00:00"
            with self.subTest(change=change):
                self.assertFalse(
                    openshell_runtime.grants_ready(source, current, ids, now)
                )

    def test_native_readback_requires_real_variants_and_linked_responses(self):
        import openshell_verify

        runtime = {
            "binding": "gateway",
            "sandboxes": {
                role: {"id": role + "-sandbox", "canonical_id": role}
                for role in self.driver.names.ROLES
            },
        }
        records = []
        for source, dest, protocol in [
            ("coordinator", "worker", "a2a"),
            ("worker", "mcp", "mcp"),
        ]:
            context = {
                "gatewayId": "gateway",
                "sandboxId": source + "-sandbox",
                "requestId": source,
                "evaluationId": source,
                "method": "POST",
                "host": dest,
                "path": "/message:send" if protocol == "a2a" else "/mcp",
            }
            common = {
                "traceId": "trace",
                "spanId": source,
                "sourceAgentId": source,
                "destinationAgentId": dest,
                "protocol": protocol,
            }
            records.append(
                common
                | {
                    "auditRecordId": source,
                    "returnedDisposition": "DISPOSITION_ACTION_ALLOW",
                    "middlewareAuthorization": {"context": context},
                }
            )
            records.append(
                common
                | {
                    "auditRecordId": source + "-response",
                    "middlewareResponseObservation": {
                        "authorizationRecordId": source,
                        "context": context,
                    },
                }
            )
        openshell_verify.assert_observations("allow", records, runtime)
        for change in (
            "missing_variant",
            "unlinked",
            "foreign_sandbox",
            "degraded",
            "wrong_method",
            "wrong_path",
        ):
            bad = deepcopy(records)
            if change == "missing_variant":
                bad[0].pop("middlewareAuthorization")
            elif change == "unlinked":
                bad[1]["middlewareResponseObservation"][
                    "authorizationRecordId"
                ] = "foreign"
            elif change == "foreign_sandbox":
                bad[0]["middlewareAuthorization"]["context"]["sandboxId"] = "foreign"
            elif change == "degraded":
                bad[0]["degradationReason"] = "CF_UNAVAILABLE"
            elif change == "wrong_method":
                bad[0]["middlewareAuthorization"]["context"]["method"] = "GET"
            else:
                bad[0]["middlewareAuthorization"]["context"][
                    "path"
                ] = "/execution-count"
            with self.subTest(change=change), self.assertRaises(AssertionError):
                openshell_verify.assert_observations("allow", bad, runtime)

    def test_native_counter_uses_authenticated_cli_and_retains_physical_uid(self):
        import openshell_verify

        cluster = mock.Mock()
        cluster.kubectl.return_value = json.dumps(
            {"instance_id": "instance", "count": 3}
        )
        runtime = {
            "binding": "gateway",
            "sandboxes": {
                "mcp": {"id": "native-id", "name": "native-name", "pod_uid": "pod-uid"}
            },
        }
        actual = openshell_verify.counter(cluster, runtime, "mcp")
        self.assertEqual(actual["pod_uid"], "pod-uid")
        self.assertEqual(actual["sandbox_id"], "native-id")
        args = cluster.kubectl.call_args.args
        self.assertIn("deployment/gateway-client", args)
        self.assertIn("ioc-openshell-client", args)
        self.assertIn("native-name", args)
        self.assertIn("/usr/local/bin/python", args)

    def test_envoy_qualification_extracts_host_source_and_measures_loaded_digests(self):
        import hashlib
        import qualification
        import native_images

        cluster = mock.Mock(context="example-containerd")
        cluster.kubectl.return_value = ""
        images = {
            key: "localhost:5000/" + key + "@sha256:" + "a" * 64
            for key in ("plugin", "wasm")
        }
        sources = {"plugin": "example/plugin:local"}
        payload = b"selected-filter-bytes"
        with tempfile.TemporaryDirectory() as directory:
            artifact = Path(directory) / "qualification/ioc_sidecar_core.so"

            def runner(*args):
                if args[:2] == ("docker", "create"):
                    return "extraction-container"
                if args[:2] == ("docker", "cp"):
                    Path(args[-1]).write_bytes(payload)
                return ""

            runner = mock.Mock(side_effect=runner)

            def checksum(selected, command, image, filename):
                digest = (
                    hashlib.sha256(payload).hexdigest()
                    if image == images["plugin"]
                    else "b" * 64
                )
                return digest + "  " + filename + "\n"

            with mock.patch.object(
                qualification, "require_release_bundle", side_effect=[ValueError(), {}]
            ), mock.patch.object(
                qualification, "build_qualification_fixture"
            ), mock.patch.object(
                native_images, "checksum", side_effect=checksum
            ) as measured:
                qualification.ensure(
                    cluster,
                    images,
                    {"EXAMPLE_K8S_LINUX_DIR": directory},
                    runner,
                    source_images=sources,
                )
            self.assertEqual(artifact.read_bytes(), payload)
        self.assertIn(
            mock.call("docker", "create", sources["plugin"]), runner.call_args_list
        )
        self.assertEqual(
            [call.args[2] for call in measured.call_args_list],
            [images["plugin"], images["wasm"]],
        )
        self.assertFalse(any("minikube" in call.args for call in runner.call_args_list))
        cluster.apply.assert_called_once()

    def test_containerd_measurement_uses_its_native_image_store(self):
        import native_images

        cluster = mock.Mock(context="example-containerd")
        cluster.kubectl.return_value = json.dumps(
            {
                "items": [
                    {
                        "status": {
                            "nodeInfo": {"containerRuntimeVersion": "containerd://2.0"}
                        }
                    }
                ]
            }
        )
        command = mock.Mock(return_value="measured")
        image = "localhost:5000/plugin@sha256:" + "a" * 64
        self.assertEqual(
            native_images.checksum(cluster, command, image, "/ioc_sidecar_core.so"),
            "measured",
        )
        args = command.call_args.args
        self.assertIn("ctr", args)
        self.assertIn(image, args)
        self.assertNotIn("docker", args)
        self.assertNotIn("--net-host", args)

    def test_supplied_identity_path_keeps_the_saved_native_adapter(self):
        cluster = mock.Mock(context="ioc-example-mas-selection")
        with tempfile.TemporaryDirectory() as directory, mock.patch.object(
            self.driver, "DEMO", Path(directory)
        ):
            path = Path(directory) / "identities.json"
            path.write_text(json.dumps(canonical(self.driver)))
            self.driver.remember(cluster, {"DEMO_ADAPTER": "openshell"}, path)
            env = {"ADAPTER_IDENTITY_CONFIG": str(path)}
            self.assertEqual(self.driver.resolve(cluster, env), path)
            self.assertEqual(env["DEMO_ADAPTER"], "openshell")

    def test_lifecycle_adapter_mismatch_never_stops_current_native_execution(self):
        import sys

        cluster = mock.Mock(context="ioc-example-mas-selection")
        with mock.patch.object(
            sys, "argv", ["run", "down", "--adapter", "envoy"]
        ), mock.patch.object(
            self.driver.settings,
            "environment",
            return_value={"EXAMPLE_K8S_PROFILE": cluster.context},
        ), mock.patch.object(
            self.driver, "Cluster", return_value=cluster
        ), mock.patch.object(
            self.driver, "resolve", return_value=Path("/unused/identities.yaml")
        ), mock.patch.object(
            self.driver.adapter_transition,
            "_source",
            return_value={"data": {"adapter": "openshell"}},
        ), mock.patch.object(
            self.driver, "stop"
        ) as stop, mock.patch.object(
            self.driver.openshell_runtime, "down"
        ) as retire:
            with self.assertRaisesRegex(ValueError, "Lifecycle adapter differs"):
                self.driver.main()
        stop.assert_not_called()
        retire.assert_not_called()


if __name__ == "__main__":
    unittest.main()
