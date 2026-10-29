"""Kubernetes chart contracts."""
from pathlib import Path
import os
import subprocess
import unittest
import shutil


ROOT = Path(__file__).resolve().parents[2]
CHART = ROOT / "deployments/helm/ioc-enforcement-proxy"


class KubernetesChartTests(unittest.TestCase):
    def test_versioned_journal_secret_rotation_rolls_only_its_consumers(self):
        import yaml
        envoy = ('--set-file', f'proxy.envoyConfig={CHART}/examples/envoy.yaml',
                 '--set-file', f'proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml',
                 '--set', 'proxy.cfAddress=cf.example.org:443')
        for adapter, args, writer in (('envoy', envoy, 'proxy'), ('shadi', self.shadi_args(), 'shadi')):
            def templates(client, server):
                objects = [o for o in yaml.safe_load_all(self.render(*args,
                    '--set', 'journal.clientSecret=' + client, '--set', 'journal.serverSecret=' + server)) if o]
                self.assertFalse(any(o['kind'] == 'Secret' for o in objects))
                deployments = {o['metadata']['name'].removeprefix('test-ioc-enforcement-proxy-'):
                               o['spec']['template'] for o in objects if o['kind'] == 'Deployment'}
                for component in (writer, 'mediation-core'):
                    pod = deployments[component]['spec']
                    self.assertEqual(pod['securityContext']['fsGroup'], 65532)
                    self.assertEqual(pod['securityContext'].get('runAsGroup'), 65532)
                    volume = next(v for v in pod['volumes'] if v['name'] == 'journal')
                    self.assertEqual(volume['secret']['defaultMode'], 0o440)
                    mounts = [m for c in pod['containers'] for m in c.get('volumeMounts', []) if m['name'] == 'journal']
                    self.assertTrue(mounts and all(m['readOnly'] and 'subPath' not in m for m in mounts))
                return deployments
            with self.subTest(adapter=adapter):
                first = templates('writer-v1', 'server-v1')
                client = templates('writer-v2', 'server-v1')
                server = templates('writer-v1', 'server-v2')
                self.assertNotEqual(first[writer], client[writer])
                self.assertEqual(first['mediation-core'], client['mediation-core'])
                self.assertEqual(first[writer], server[writer])
                self.assertNotEqual(first['mediation-core'], server['mediation-core'])
                self.assertEqual(first['postgres'], client['postgres'])
                self.assertEqual(first['postgres'], server['postgres'])

    def test_mcp_guard_gates_colocated_backend_without_runtime_privileges(self):
        import yaml
        args = ('--set-file', f'proxy.envoyConfig={CHART}/examples/envoy.yaml',
                '--set-file', f'proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml',
                '--set', 'proxy.cfAddress=cf.example.org:443',
                '--set', 'application.name=mcp-backend,application.image=example/mcp:1')
        for enabled in (False, True):
            with self.subTest(enabled=enabled):
                objects = [o for o in yaml.safe_load_all(self.render(*args, '--set',
                    'mcpIngressGuard.enabled=' + str(enabled).lower())) if o]
                proxy = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'].endswith('-proxy'))
                pod = proxy['spec']['template']['spec']
                guard = [c for c in pod['initContainers'] if c['name'] == 'mcp-ingress-guard']
                self.assertEqual(len(guard), int(enabled))
                if enabled:
                    self.assertEqual(pod['initContainers'][0]['name'], 'mcp-ingress-guard')
                    self.assertEqual(guard[0]['image'], 'ghcr.io/cisco-eti/ioc-scaling-enforcement-proxy-mcp-ingress-guard:latest')
                    self.assertEqual(set(guard[0]['securityContext']['capabilities']['add']), {'BPF', 'NET_ADMIN'})
                    self.assertFalse(guard[0]['securityContext'].get('privileged', False))
                    for c in pod['containers']:
                        self.assertEqual(c['securityContext']['capabilities']['drop'], ['ALL'])
                        self.assertFalse(c['securityContext']['allowPrivilegeEscalation'])
                    self.assertFalse(pod.get('hostNetwork', False))

    def test_mcp_guard_rejects_missing_backend_and_privileged_composition(self):
        base = ('--set-file', f'proxy.envoyConfig={CHART}/examples/envoy.yaml',
                '--set-file', f'proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml',
                '--set', 'proxy.cfAddress=cf.example.org:443', '--set', 'mcpIngressGuard.enabled=true')
        self.assertIn('mcpIngressGuard', self.render(*base, success=False))
        for setting in ('application.securityContext.privileged=true',
                        'application.securityContext.capabilities.add[0]=NET_ADMIN',
                        'runtime.enabled=false'):
            with self.subTest(setting=setting):
                self.assertIn('mcpIngressGuard', self.render(*base, '--set',
                    'application.name=backend,application.image=example/mcp:1', '--set', setting, success=False))

    def test_postgres_claim_is_retained_on_uninstall_for_both_adapters(self):
        import yaml
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter):
                objects = [o for o in yaml.safe_load_all(self.render_local(adapter)) if o]
                claim = next(o for o in objects if o['kind'] == 'PersistentVolumeClaim')
                self.assertEqual(claim['metadata'].get('annotations', {}).get('helm.sh/resource-policy'), 'keep')
                self.assertEqual(claim['metadata']['labels']['app.kubernetes.io/instance'], 'test')

    def test_optional_boundary_publisher_uses_the_proxy_environment_configmap(self):
        import yaml
        documents = [o for o in yaml.safe_load_all(self.render(
            '--set-file', f'proxy.envoyConfig={CHART}/examples/envoy.yaml',
            '--set-file', f'proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml',
            '--set', 'proxy.cfAddress=cf.example.org:443',
            '--set', 'boundaryActivity.enabled=true',
            '--set', 'boundaryActivity.collectorTracesEndpoint=https://collector:4318/v1/traces')) if o]
        environment = self.config_env(documents, 'proxy')
        self.assertEqual(environment['BOUNDARY_ACTIVITY_ENABLED'], 'true')
        self.assertEqual(environment['OTEL_EXPORTER_OTLP_TRACES_ENDPOINT'], 'https://collector:4318/v1/traces')

    @staticmethod
    def config_env(documents, component):
        config = next(item for item in documents if item.get("kind") == "ConfigMap"
                      and item["metadata"]["name"].endswith(f"-{component}-env"))
        return config["data"]

    def test_none_and_cfn_can_render_without_postgres(self):
        import yaml
        for mode in ("AUDIT_PERSISTENCE_MODE_NONE", "AUDIT_PERSISTENCE_MODE_CFN"):
            rendered = self.render(*self.shadi_args(), "--set", "postgres.enabled=false",
                                   "--set", f"mediationCore.auditPersistenceMode={mode}")
            documents = [item for item in yaml.safe_load_all(rendered) if item]
            self.assertFalse(any(item["metadata"]["name"].endswith("-postgres") for item in documents))
            core = next(item for item in documents if item.get("kind") == "Deployment"
                        and item["metadata"]["name"].endswith("-mediation-core"))
            pod = core["spec"]["template"]["spec"]
            self.assertFalse(pod.get("initContainers"))
            container = pod["containers"][0]
            self.assertFalse(any(item["name"].startswith("DB_") for item in container.get("env", [])))
            self.assertFalse(any(key.startswith("DB_") for key in self.config_env(documents, "mediation-core")))
            self.assertEqual(container["readinessProbe"]["httpGet"]["path"], "/v1/settings")

    def test_mediation_core_settings_environment(self):
        import yaml
        def environment(*args):
            rendered = self.render(*self.shadi_args(), *args)
            return self.config_env([item for item in yaml.safe_load_all(rendered) if item], "mediation-core")

        defaults = environment()
        self.assertEqual(defaults["AUDIT_PERSISTENCE_MODE"], "AUDIT_PERSISTENCE_MODE_INTERNAL")
        changed = environment("--set", "mediationCore.auditPersistenceMode=AUDIT_PERSISTENCE_MODE_NONE")
        self.assertEqual(changed["AUDIT_PERSISTENCE_MODE"], "AUDIT_PERSISTENCE_MODE_NONE")

    def test_environment_comes_from_configmaps_and_secrets_stay_secret_refs(self):
        import yaml
        documents = [item for item in yaml.safe_load_all(self.render(*self.shadi_args(), "--set", "frontend.enabled=true")) if item]
        for component in ("shadi", "mediation-core", "frontend"):
            deployment = next(item for item in documents if item.get("kind") == "Deployment"
                              and item["metadata"]["name"].endswith("-" + component))
            container = deployment["spec"]["template"]["spec"]["containers"][0]
            self.assertEqual(container["envFrom"], [{"configMapRef": {"name": f"test-ioc-enforcement-proxy-{component}-env"}}])
            self.assertIn("checksum/env", deployment["spec"]["template"]["metadata"]["annotations"])
            for item in container.get("env", []):
                self.assertIn("secretKeyRef", item["valueFrom"], item["name"])
        core = next(item for item in documents if item.get("kind") == "Deployment"
                    and item["metadata"]["name"].endswith("-mediation-core"))
        self.assertEqual([item["name"] for item in core["spec"]["template"]["spec"]["containers"][0]["env"]], ["DB_PASSWORD"])
        self.assertEqual(self.config_env(documents, "shadi")["CF_ENFORCEMENT_ALLOW_PLAINTEXT"], "false")

    def test_published_defaults_and_local_images_render_separately(self):
        import yaml
        local_values = ROOT / "deployments/local/minikube/values.yaml"
        local_images = yaml.safe_load(local_values.read_text())["images"]
        repositories = {
            "mediationCore": "ioc-scaling-enforcement-mediation",
            "sidecar": "ioc-scaling-enforcement-proxy-sidecar",
            "wasm": "ioc-scaling-enforcement-proxy-wasm",
            "frontend": "ioc-scaling-enforcement-proxy-ui",
            "shadi": "ioc-scaling-enforcement-proxy-shadi-verifier",
        }
        for adapter in ("envoy", "shadi"):
            args = self.shadi_args() if adapter == "shadi" else (
                "--set", "proxy.cfAddress=cf.example.org:443",
                "--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml")
            args += ("--set", "frontend.enabled=true", "--set", "frontend.apiBaseUrl=https://bff.example.org")
            published = self.render(*args)
            local = self.render("-f", str(local_values), *args)
            names = ("mediationCore", "frontend", "shadi") if adapter == "shadi" else (
                "mediationCore", "frontend", "sidecar", "wasm")
            for name in names:
                ghcr_image = f"ghcr.io/cisco-eti/{repositories[name]}:latest"
                local_image = f"{local_images[name]['repository']}:{local_images[name]['tag']}"
                self.assertIn(f'image: "{ghcr_image}"', published)
                self.assertNotIn(f'image: "{local_image}"', published)
                self.assertIn(f'image: "{local_image}"', local)
                self.assertNotIn(f'image: "{ghcr_image}"', local)
            for rendered, policy in ((published, "Always"), (local, "Never")):
                for document in yaml.safe_load_all(rendered):
                    if not document or document.get("kind") != "Deployment":
                        continue
                    spec = document["spec"]["template"]["spec"]
                    for container in spec.get("containers", []) + spec.get("initContainers", []):
                        if container["image"].startswith(("ghcr.io/cisco-eti/", "ioc-")):
                            self.assertEqual(container["imagePullPolicy"], policy)

    def shadi_args(self):
        return ("--set", "adapter=shadi", "--set", "proxy.cfAddress=cf.example.org:443",
                "--set", "shadi.tlsSecret=host-server",
                "--set-file", f"shadi.config={CHART}/examples/shadi-hosts.json")

    def test_shadi_renders_private_verifier_without_envoy(self):
        rendered = self.render(*self.shadi_args())
        for value in ("name: test-ioc-enforcement-proxy-shadi", "SHADI_VERIFIER_CONFIG",
                      "SHADI_VERIFIER_TLS_CA_FILE", "AUDIT_JOURNAL_TLS_CA_FILE",
                      "secretName: host-server", "secretName: test-ioc-enforcement-proxy-journal-client",
                      "checksum/config", "port: 8443", "runAsNonRoot: true"):
            self.assertIn(value, rendered)
        for value in ("name: envoy", "install-wasm", "install-sidecar", "sidecar-spec.yaml",
                      "kind: Secret", "ALLOW_INSECURE_LOCAL", "name: oxp", "name: fixture"):
            self.assertNotIn(value, rendered)
        self.assertIn('CF_ENFORCEMENT_ALLOW_PLAINTEXT: "false"', rendered)

    def test_shadi_keeps_shared_resources_and_optional_ui(self):
        rendered = self.render(*self.shadi_args(), "--set", "frontend.enabled=true",
                               "--set", "frontend.apiBaseUrl=https://bff.example.org")
        for name in ("mediation-core", "postgres", "frontend"):
            self.assertIn(f"name: test-ioc-enforcement-proxy-{name}", rendered)
        self.assertIn("kind: PersistentVolumeClaim", rendered)
        self.assertIn("name: http-bff", rendered)

    def test_invalid_adapter_is_rejected(self):
        self.assertIn("adapter", self.render("--set", "adapter=other", success=False))

    def test_make_helm_template_selects_shadi(self):
        result = subprocess.run(["make", "--no-print-directory", "helm-template", "adapter=shadi"],
                                cwd=ROOT, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("name: shadi-verifier", result.stdout)
        self.assertNotIn("name: envoy", result.stdout)

    def test_shadi_rejects_incompatible_runtime_settings(self):
        for setting in ("proxy.failurePosture=fail_open", "proxy.cfTimeout=4s",
                        "proxy.cfTimeout=4000ms", "proxy.cfTimeout=0s", "proxy.cfTimeout=nonsense",
                        "application.name=app,application.image=example/app:1"):
            with self.subTest(setting=setting):
                self.render(*self.shadi_args(), "--set", setting, success=False)
        for timeout in ("3.999s", "500ms"):
            self.render(*self.shadi_args(), "--set", f"proxy.cfTimeout={timeout}")

    def test_shadi_requires_server_secret_registry_and_cf(self):
        self.render("--set", "adapter=shadi", "--set", "proxy.cfAddress=cf.example.org:443",
                    "--set", "shadi.tlsSecret=host-server", success=False)
        for setting in ("shadi.tlsSecret=", "proxy.cfAddress="):
            with self.subTest(setting=setting):
                self.render(*self.shadi_args(), "--set", setting, success=False)

    def test_shadi_rejects_malformed_or_empty_registry(self):
        import tempfile
        for config in ("not-json", "[]", '{"hosts": [], "routes": []}'):
            with self.subTest(config=config), tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / "registry.json"
                path.write_text(config)
                self.render(*self.shadi_args(), "--set-file", f"shadi.config={path}", success=False)

    def render(self, *args, success=True):
        result = subprocess.run(["helm", "template", "test", str(CHART), *args], text=True, capture_output=True)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        return result.stdout if success else result.stderr

    def test_unconfigured_install_fails(self):
        self.assertIn("proxy.envoyConfig is required", self.render(success=False))

    def test_secure_example_has_no_test_fixture_or_plaintext_journal(self):
        rendered = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                               "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                               "--set", "proxy.tlsSecret=workload-tls",
                               "--set", "proxy.cfAddress=cf.example.org:443")
        self.assertNotIn("name: fixture", rendered)
        self.assertNotIn("ALLOW_INSECURE_LOCAL", rendered)
        self.assertIn('CF_ENFORCEMENT_ALLOW_PLAINTEXT: "false"', rendered)
        self.assertIn("require_client_certificate: true", rendered)
        self.assertIn("disable_stateless_session_resumption: true", rendered)
        self.assertIn("disable_stateful_session_resumption: true", rendered)
        self.assertIn("BFF_GRPC_AUDIT_WRITER_IDENTITIES", rendered)
        self.assertIn("kind: PersistentVolumeClaim", rendered)
        self.assertIn("name: wait-for-postgres", rendered)
        self.assertIn("pg_isready", rendered)
        self.assertNotIn("kind: Secret", rendered)
        for kind in ("CustomResourceDefinition", "ClusterRole", "WasmPlugin", "EnvoyFilter", "DaemonSet"):
            self.assertNotIn("kind: " + kind, rendered)

    def test_explicit_application_composition(self):
        base = ("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                "--set", "proxy.cfAddress=cf.example.org:443")
        rendered = self.render(*base,
                               "--set", "application.name=my-app", "--set", "application.image=example/app:1")
        self.assertIn("name: my-app", rendered)
        self.assertIn("image: example/app:1", rendered)
        self.assertIn("name: envoy", rendered)
        self.assertIn("name: install-wasm", rendered)
        self.assertIn("application requires", self.render(*base,
                      "--set", "application.name=envoy", "--set", "application.image=example/app:1", success=False))

    def test_frontend_proxies_bff_on_same_origin_when_enabled(self):
        rendered = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                               "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                               "--set", "proxy.cfAddress=cf.example.org:443",
                               "--set", "frontend.enabled=true",
                               "--set", "frontend.apiBaseUrl=https://bff.example.org")
        self.assertIn("name: test-ioc-enforcement-proxy-frontend", rendered)
        self.assertIn('PUBLIC_API_BASE_URL: "https://bff.example.org"', rendered)
        self.assertIn('API_UPSTREAM_URL: "http://test-ioc-enforcement-proxy-mediation-core:8082"', rendered)
        self.assertIn("name: http-bff", rendered)
        self.assertIn("port: 8082", rendered)

    def test_frontend_defaults_to_same_origin_with_optional_upstream(self):
        args = (*self.shadi_args(), "--set", "frontend.enabled=true")
        rendered = self.render(*args)
        self.assertIn('PUBLIC_API_BASE_URL: "/api"', rendered)
        self.assertIn('API_UPSTREAM_URL: "http://test-ioc-enforcement-proxy-mediation-core:8082"', rendered)
        overridden = self.render(*args, "--set", "frontend.apiUpstreamUrl=http://custom-core:8082")
        self.assertIn('API_UPSTREAM_URL: "http://custom-core:8082"', overridden)

    def test_real_cf_address_is_required(self):
        error = self.render("--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml",
                            "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml",
                            success=False)
        self.assertIn("proxy.cfAddress is required", error)

    def test_minikube_deploy_target_uses_explicit_context_and_inputs(self):
        result = subprocess.run(
            ["make", "-n", "minikube-deploy", "KUBERNETES_VALUES=/tmp/deployment-values.yaml"],
            cwd=ROOT, text=True, capture_output=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("MINIKUBE_PROFILE=minikube", result.stdout)
        self.assertIn("KUBERNETES_NAMESPACE=ioc-enforcement", result.stdout)
        self.assertIn("scripts/deploy/minikube-enforcement-proxy.sh deploy", result.stdout)

    def test_minikube_script_rejects_missing_values_file(self):
        result = subprocess.run(
            ["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "deploy"],
            cwd=ROOT, text=True, capture_output=True,
            env={"PATH": os.environ["PATH"], "KUBERNETES_VALUES": "/absent/values.yaml"},
        )
        self.assertEqual(result.returncode, 2)
        self.assertIn("KUBERNETES_VALUES does not exist", result.stderr)

    def test_minikube_rejects_invalid_adapter_before_external_commands(self):
        result = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "build"],
                                env={"KUBERNETES_ADAPTER": "invalid"}, text=True, capture_output=True)
        self.assertEqual(result.returncode, 2)
        self.assertIn("KUBERNETES_ADAPTER", result.stderr)

    def test_minikube_shadi_builds_selected_adapter_and_ui(self):
        import os
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            docker = path / "docker"
            docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$COMMAND_LOG"\n')
            docker.chmod(0o755)
            log = path / "commands"
            result = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "build"],
                                    env={**os.environ, "PATH": directory + ":" + os.environ["PATH"],
                                         "KUBERNETES_ADAPTER": "shadi", "GITHUB_TOKEN": "fixture",
                                         "COMMAND_LOG": str(log)}, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            commands = log.read_text()
            self.assertIn("Dockerfile.ioc-shadi-verifier", commands)
            self.assertIn("Dockerfile.enforcement-proxy-frontend", commands)
            self.assertNotIn("Dockerfile.enforcement-proxy-runtime-sidecar", commands)
            self.assertNotIn("Dockerfile.traceparent-wasm", commands)

    def test_minikube_shadi_deploy_does_not_require_envoy_files(self):
        import os
        import shutil
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            values = path / "values.yaml"
            values.write_text('proxy:\n  cfAddress: cf.example.org:443\nshadi:\n  tlsSecret: hosts\n  config: |\n' +
                              '\n'.join('    ' + line for line in (CHART / "examples/shadi-hosts.json").read_text().splitlines()) + '\n')
            log = path / "helm.log"
            helm = path / "helm"
            real_helm = shutil.which("helm")
            helm.write_text(f'#!/bin/sh\nif [ "$1" = template ]; then exec "{real_helm}" "$@"; fi\nprintf "%s\\n" "$*" >> "$COMMAND_LOG"\n')
            helm.chmod(0o755)
            result = subprocess.run(["make", "--no-print-directory", "minikube-deploy", "adapter=shadi",
                                     f"KUBERNETES_VALUES={values}", "KUBERNETES_ENVOY_CONFIG=/absent/envoy.yaml",
                                     "KUBERNETES_SIDECAR_SPEC=/absent/spec.yaml"], cwd=ROOT,
                                    env={**os.environ, "PATH": directory + ":" + os.environ["PATH"],
                                         "COMMAND_LOG": str(log)}, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            command = log.read_text()
            self.assertIn("--set adapter=shadi", command)
            self.assertIn("--kube-context minikube", command)
            local = ROOT / "deployments/local/minikube"
            self.assertIn(f"-f {local / 'values.yaml'} -f {local / 'shadi.values.yaml'}", command)
            self.assertIn(f"{local / 'shadi.values.yaml'}", command)
            self.assertTrue(command.split(" -f ")[-1].startswith(str(values)), command)
            self.assertNotIn("envoyConfig", command)


    LOCAL = ROOT / "deployments/local/minikube"

    def render_local(self, adapter):
        import json
        import tempfile
        args = ["-f", str(self.LOCAL / "values.yaml"), "-f", str(self.LOCAL / f"{adapter}.values.yaml")]
        if adapter == "envoy":
            args += ["--set-file", f"proxy.envoyConfig={self.LOCAL / 'envoy.yaml'}",
                     "--set-file", f"proxy.sidecarSpec={self.LOCAL / 'sidecar-spec.yaml'}"]
        else:
            with tempfile.NamedTemporaryFile("w", suffix=".yaml", delete=False) as handle:
                json.dump({"shadi": {"config": (CHART / "examples/shadi-hosts.json").read_text()}}, handle)
            args += ["-f", handle.name]
        return self.render("--set", f"adapter={adapter}", *args)

    def test_cf_plaintext_is_off_by_default_and_opt_in(self):
        import yaml
        def plaintext(*extra):
            rendered = self.render(*self.shadi_args(), *extra)
            return self.config_env([item for item in yaml.safe_load_all(rendered) if item], "shadi")["CF_ENFORCEMENT_ALLOW_PLAINTEXT"]
        self.assertEqual(plaintext(), "false")
        self.assertEqual(plaintext("--set", "proxy.cfAllowPlaintext=true"), "true")

    def test_local_minikube_values_match_the_cf_compose_stack(self):
        import yaml
        for adapter in ("envoy", "shadi"):
            documents = [item for item in yaml.safe_load_all(self.render_local(adapter)) if item]
            env = self.config_env(documents, "proxy" if adapter == "envoy" else "shadi")
            self.assertEqual(env["CF_ENFORCEMENT_ADDRESS"], "host.minikube.internal:9003")
            self.assertEqual(env["CF_ENFORCEMENT_ALLOW_PLAINTEXT"], "true")
            self.assertEqual(env["AUDIT_CAPTURE_MAX_BYTES"], "65536")
            self.assertIn("token", env["AUDIT_REDACT_PATTERNS"])
            names = {item["metadata"]["name"] for item in documents}
            self.assertIn("ioc-scale-enforcement-proxy-mediation-core", names)
            self.assertIn("ioc-scale-enforcement-proxy-frontend", names)
        envoy = self.render_local("envoy")
        self.assertIn("name: application", envoy)
        self.assertNotIn("ALLOW_INSECURE_LOCAL", envoy)

    def test_local_envoy_application_provides_the_documented_echo(self):
        import yaml
        documents = [item for item in yaml.safe_load_all(self.render_local("envoy")) if item]
        proxy = next(item for item in documents if item.get("kind") == "Deployment"
                     and item["metadata"]["name"].endswith("-proxy"))
        application = next(c for c in proxy["spec"]["template"]["spec"]["containers"]
                           if c["name"] == "application")
        self.assertEqual(application.get("command"), ["/bin/sh", "-ec"])
        config = application["args"][0]
        self.assertIn("listen 8080;", config)
        self.assertIn('return 200 "$http_traceparent\\n";', config)
        self.assertIn("daemon off;", config)

    def test_local_image_references_match_the_rendered_values(self):
        import yaml
        images = yaml.safe_load((self.LOCAL / "values.yaml").read_text())["images"]
        for adapter, keys in (("envoy", ("mediationCore", "frontend", "sidecar", "wasm")),
                               ("shadi", ("mediationCore", "frontend", "shadi"))):
            result = subprocess.run(["bash", "scripts/deploy/minikube-enforcement-proxy.sh", "images"], cwd=ROOT,
                                    env={"PATH": os.environ["PATH"], "KUBERNETES_ADAPTER": adapter,
                                         "KUBERNETES_CF_ADDRESS": "cf.example.org:9003"}, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(set(result.stdout.splitlines()), {f"{images[key]['repository']}:{images[key]['tag']}" for key in keys})

    def test_minikube_secrets_creates_missing_secrets_once(self):
        import shutil
        import tempfile
        if not shutil.which("openssl"):
            self.skipTest("openssl is required")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            log = path / "kubectl.log"
            kubectl = path / "kubectl"
            # get secret fails (absent) so every Secret is created; other calls succeed.
            kubectl.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$COMMAND_LOG"\ncase "$*" in *"get secret"*) exit 1;; esac\n')
            kubectl.chmod(0o755)
            minikube = path / "minikube"
            minikube.write_text("#!/bin/sh\nexit 0\n")
            minikube.chmod(0o755)
            certs = path / "certs"
            result = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "secrets"],
                                    env={**os.environ, "PATH": directory + ":" + os.environ["PATH"], "COMMAND_LOG": str(log),
                                         "KUBERNETES_ADAPTER": "shadi", "KUBERNETES_DEV_CERT_DIR": str(certs)},
                                    text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            commands = log.read_text()
            for name in ("journal-server", "journal-client", "database", "shadi-server"):
                self.assertIn(f"create secret generic ioc-scale-enforcement-proxy-{name}", commands)
            for name in ("ca.crt", "journal-server.crt", "journal-client.key", "shadi-server.crt", "sender.crt", "receiver.crt"):
                self.assertTrue((certs / name).exists(), name)
            before = (certs / "journal-server.crt").read_text()
            subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "secrets"],
                           env={**os.environ, "PATH": directory + ":" + os.environ["PATH"], "COMMAND_LOG": str(log),
                                "KUBERNETES_ADAPTER": "shadi", "KUBERNETES_DEV_CERT_DIR": str(certs)},
                           text=True, capture_output=True, check=True)
            self.assertEqual((certs / "journal-server.crt").read_text(), before)

    def test_env_change_rolls_only_the_pods_that_read_it(self):
        import yaml
        def checksums(*extra):
            documents = [item for item in yaml.safe_load_all(
                self.render(*self.shadi_args(), "--set", "frontend.enabled=true", *extra)) if item]
            return {item["metadata"]["name"].rsplit("-", 1)[-1]:
                    item["spec"]["template"]["metadata"]["annotations"]["checksum/env"]
                    for item in documents if item.get("kind") == "Deployment"
                    and "checksum/env" in item["spec"]["template"]["metadata"]["annotations"]}
        before = checksums()
        after = checksums("--set", "proxy.cfTimeout=3s")
        self.assertNotEqual(before["shadi"], after["shadi"])
        self.assertEqual(before["core"] if "core" in before else before["mediation-core"],
                         after["core"] if "core" in after else after["mediation-core"])
        self.assertEqual(before["frontend"], after["frontend"])
        core_change = checksums("--set", "mediationCore.auditPersistenceMode=AUDIT_PERSISTENCE_MODE_NONE")
        self.assertEqual(before["shadi"], core_change["shadi"])

    def test_minikube_passes_the_resolved_host_address_before_user_values(self):
        import shutil
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            values = path / "values.yaml"
            values.write_text("frontend:\n  enabled: false\n")
            log = path / "helm.log"
            real_helm = shutil.which("helm")
            helm = path / "helm"
            helm.write_text(f'#!/bin/sh\nif [ "$1" = template ]; then exec "{real_helm}" "$@"; fi\nprintf "%s\\n" "$*" >> "$COMMAND_LOG"\n'
                            'for a in "$@"; do case "$prev" in -f) case "$a" in */cf-address.*) cat "$a" >> "$COMMAND_LOG";; esac;; esac; prev="$a"; done\n')
            helm.chmod(0o755)
            minikube = path / "minikube"
            minikube.write_text('#!/bin/sh\ncase "$1" in status) exit 0;; ssh) echo "192.168.65.254 host.minikube.internal";; esac\n')
            minikube.chmod(0o755)
            env = {**os.environ, "PATH": directory + ":" + os.environ["PATH"], "COMMAND_LOG": str(log),
                   "KUBERNETES_ADAPTER": "envoy", "KUBERNETES_VALUES": str(values)}
            result = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "deploy"],
                                    env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            command = log.read_text()
            self.assertIn('cfAddress: "192.168.65.254:9003"', command)
            self.assertLess(command.index("cf-address."), command.index(f"-f {values}"))
            override = subprocess.run(["bash", str(ROOT / "scripts/deploy/minikube-enforcement-proxy.sh"), "deploy"],
                                      env={**env, "KUBERNETES_CF_ADDRESS": "cf.internal:9100"}, text=True, capture_output=True)
            self.assertEqual(override.returncode, 0, override.stderr)
            self.assertIn('cfAddress: "cf.internal:9100"', log.read_text())


@unittest.skipUnless(shutil.which("helm"), "Helm is required for manifest rendering")
class OperatorChartTest(unittest.TestCase):
    def render(self, *extra):
        return subprocess.run(["helm", "template", "test", str(CHART), "--namespace", "operator",
                               "-f", str(CHART / "tests/operator-values.yaml"), *extra],
                              capture_output=True, text=True)

    def test_optional_operator_keeps_casa_read_only_and_owns_no_runtime(self):
        result = self.render()
        self.assertEqual(result.returncode, 0, result.stderr)
        rendered = result.stdout
        self.assertIn("name: ioc-operator", rendered)
        self.assertIn("name: test-ioc-operator", rendered)
        self.assertNotIn("ioc-enforcement-operator", rendered)
        import yaml
        deployment = next(o for o in yaml.safe_load_all(rendered) if o and o['kind'] == 'Deployment')
        pod = deployment['spec']['template']['spec']
        environment = {row['name']: row.get('value') for row in pod['containers'][0]['env']}
        self.assertEqual(environment['RELEASE_BUNDLE_CONFIG_MAP'], 'qualified-test-release')
        self.assertFalse(pod.get('volumes'))
        self.assertNotIn("ISTIO_PROXY_IMAGE", rendered)
        self.assertNotIn("GO_PLUGIN_IMAGE", rendered)
        self.assertNotIn("WASM_INSTALLER_IMAGE", rendered)
        self.assertNotIn("kind: Secret", rendered)
        self.assertNotIn("kind: StatefulSet", rendered)
        self.assertNotIn("kind: ClusterRole", rendered)
        self.assertIn("resources: [multiagentsystems]\n    verbs: [get, list, watch]", rendered)
        self.assertIn("kind: MediationBinding", rendered)
        self.assertIn("namespace: agents", rendered)

    def test_empty_operator_tag_defaults_to_latest(self):
        result = self.render('--set-string', 'operator.image.tag=')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('ioc-scaling-enforcement-proxy-operator:latest', result.stdout)

    def test_disabled_operator_and_runtime_render_no_resources(self):
        result = self.render("--set", "operator.enabled=false")
        self.assertEqual(result.returncode, 0, result.stderr)
        import yaml
        self.assertEqual([d for d in yaml.safe_load_all(result.stdout) if d], [])

    def test_crd_can_be_existing_or_created_with_retention(self):
        import yaml
        for create in (True, False):
            with self.subTest(create=create):
                result = self.render("--set", f"operator.crd.create={str(create).lower()}")
                self.assertEqual(result.returncode, 0, result.stderr)
                crds = [d for d in yaml.safe_load_all(result.stdout) if d and d.get("kind") == "CustomResourceDefinition"]
                self.assertEqual(len(crds), int(create))
                if create:
                    self.assertEqual(crds[0]["metadata"]["annotations"]["helm.sh/resource-policy"], "keep")

    def test_operator_can_be_enabled_with_either_runtime_adapter(self):
        for adapter in ("envoy", "shadi"):
            args = ["--set", "runtime.enabled=true", "--set", f"adapter={adapter}", "--set", "proxy.cfAddress=cf.example.org:443"]
            if adapter == "envoy":
                args += ["--set-file", f"proxy.envoyConfig={CHART}/examples/envoy.yaml", "--set-file", f"proxy.sidecarSpec={CHART}/examples/sidecar-spec.yaml"]
            else:
                args += ["--set", "shadi.tlsSecret=server", "--set-file", f"shadi.config={CHART}/examples/shadi-hosts.json"]
            with self.subTest(adapter=adapter):
                result = self.render(*args)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("name: test-ioc-operator", result.stdout)
                self.assertIn("name: test-ioc-enforcement-proxy-mediation-core", result.stdout)

    def test_operator_requires_explicit_external_configuration(self):
        cases = [("--set", f"operator.{key}=", key) for key in (
            "release.bundleConfigMap", "istio.telemetryProvider", "runtime.CF_ENFORCEMENT_ADDRESS",
            "runtime.AUDIT_JOURNAL_ADDRESS", "runtime.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")]
        cases.append(("--set-json", "operator.workloadNamespaces=[]", "explicitly select"))
        for flag, setting, error in cases:
            with self.subTest(setting=setting):
                result = self.render(flag, setting)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(error, result.stderr)

    def test_secure_operator_and_each_explicit_insecure_exception(self):
        flags = ("CF_ENFORCEMENT_ALLOW_PLAINTEXT", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL")
        secure = ["--set", "operator.development.allowInsecure=false"]
        for flag in flags:
            secure += ["--set-string", f"operator.runtime.{flag}=false"]
        result = self.render(*secure)
        self.assertEqual(result.returncode, 0, result.stderr)
        for flag in flags:
            with self.subTest(flag=flag):
                result = self.render(*secure, "--set-string", f"operator.runtime.{flag}=true")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(flag, result.stderr)

    def test_roles_are_scoped_to_selected_workload_namespaces(self):
        import yaml
        result = self.render("--set-json", 'operator.workloadNamespaces=["agents-a","agents-b"]')
        self.assertEqual(result.returncode, 0, result.stderr)
        roles = [d for d in yaml.safe_load_all(result.stdout) if d and d.get("kind") == "Role"]
        self.assertEqual({d["metadata"].get("namespace") for d in roles}, {None, "agents-a", "agents-b"})

    def test_optional_overlay_selects_local_operator_and_explicit_scope(self):
        chart = ROOT / 'deployments/helm/ioc-enforcement-proxy'
        result = subprocess.run(['helm', 'template', 'local', str(chart),
            '-f', str(ROOT / 'deployments/local/minikube/values.yaml'),
            '-f', str(ROOT / 'deployments/local/minikube/operator.values.yaml'),
            '--set', 'runtime.enabled=false'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        import yaml
        objects = [row for row in yaml.safe_load_all(result.stdout) if row]
        deployments = [row for row in objects if row['kind'] == 'Deployment']
        self.assertEqual(len(deployments), 1)
        operator = deployments[0]['spec']['template']['spec']['containers'][0]
        self.assertEqual(operator['image'], 'ioc-operator:dev')
        self.assertEqual(operator['imagePullPolicy'], 'Never')
        env = {row['name']: row.get('value') for row in operator['env']}
        self.assertEqual(env['WORKLOAD_NAMESPACES'], 'ioc-enforcement')
        runtime = next(row['data'] for row in objects if row['kind'] == 'ConfigMap'
                       and row['metadata']['name'] == 'local-ioc-operator-runtime')
        self.assertEqual(runtime['AUDIT_JOURNAL_TLS_SERVER_NAME'], 'journal.internal')


if __name__ == "__main__":
    unittest.main()
