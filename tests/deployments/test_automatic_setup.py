# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline canonical installation packaging. Never launch Docker or a cluster."""
import json
from pathlib import Path
import subprocess
import unittest
import yaml

ROOT=Path(__file__).resolve().parents[2]
RUNTIME=ROOT/'deployments/compose/enforcement-proxy-runtime'
CHART=ROOT/'deployments/helm/ioc-enforcement-proxy'

class AutomaticSetupTests(unittest.TestCase):
    def test_openshell_is_docker_only_and_uses_packaged_pinned_cli(self):
        source=(ROOT/'deployments/docker/Dockerfile.ioc-operator').read_text()
        self.assertIn('FROM python:3.12-slim-bookworm AS openshell-tools',source)
        self.assertIn('COPY --from=openshell-tools /out/openshell /usr/local/bin/openshell',source)
        services=yaml.safe_load((RUNTIME/'compose.yaml').read_text())['services']
        client,middleware=services['openshell-client'],services['openshell-middleware']
        self.assertEqual(client['profiles'],['openshell'])
        self.assertEqual(client['network_mode'],'bridge')
        self.assertEqual(client['environment']['XDG_CONFIG_HOME'],'/tmp/openshell-cli')
        self.assertNotIn('volumes',client)
        self.assertEqual(middleware['environment']['ENFORCEMENT_FAILURE_POSTURE'],'fail_closed')
        self.assertEqual(middleware['healthcheck']['test'],['CMD','/ioc-openshell-middleware','--healthcheck'])
        self.assertIn('15091',middleware['ports'][0])
        self.assertNotIn('openshell', yaml.safe_load((CHART/'values.yaml').read_text())['images'])
    def test_owner_supplies_only_env_and_unresolved_identity_input(self):
        self.assertFalse((RUNTIME/'setup.json.sample').exists())
        environment=(RUNTIME/'integration.env.sample').read_text()
        self.assertIn('RUNTIME_IDENTITY_FILE=identities.yaml',environment)
        self.assertIn('RUNTIME_ADAPTER=envoy',environment)
        self.assertNotIn('RUNTIME_SETUP=',environment)
        identity=yaml.safe_load((RUNTIME/'identities.yaml.sample').read_text())
        self.assertEqual(identity['workspace'],'default')
        self.assertEqual(identity['mas_id'],'')
        self.assertEqual({w['kind'] for w in identity['workloads']},{'agent','mcp_server'})
        self.assertEqual(identity['external_destinations'][0]['agent_id'],'')
        self.assertFalse((ROOT/'deployments/automatic').exists())

    def test_same_compose_owns_controller_and_pinned_tooling_target(self):
        source=(ROOT/'deployments/docker/Dockerfile.ioc-operator').read_text()
        self.assertIn('FROM docker:27.5.1-cli AS docker-tools',source)
        self.assertIn('FROM operator-base AS docker-runtime',source)
        self.assertIn('FROM operator-base AS runtime',source)
        self.assertIn('/usr/local/libexec/docker/cli-plugins/docker-compose',source)
        controller=yaml.safe_load((RUNTIME/'compose.yaml').read_text())['services']['operator']
        self.assertEqual(controller['profiles'],['controller'])
        self.assertEqual(controller['network_mode'],'none')
        self.assertTrue(controller['read_only'])
        self.assertNotIn('volumes',controller)
        self.assertNotIn('group_add',controller)
        self.assertNotIn('command',controller)

    def test_helm_publishes_protected_scoped_identity_and_runtime_schema(self):
        result=subprocess.run(['helm','template','test',str(CHART),'--namespace','operator','-f',str(CHART/'tests/operator-values.yaml'),'-f',str(CHART/'examples/automatic-identities.values.yaml')],text=True,capture_output=True)
        self.assertEqual(result.returncode,0,result.stderr)
        docs=[o for o in yaml.safe_load_all(result.stdout) if o]
        cm=next(o for o in docs if o['kind']=='ConfigMap' and o['metadata']['name']=='travel-prod-identity')
        self.assertEqual(cm['metadata']['labels']['ioc.cisco.com/identity-config'],'true')
        self.assertEqual(cm['data']['namespace'],'agents')
        self.assertEqual(cm['data']['adapter'],'envoy')
        role=next(o for o in docs if o['kind']=='Role' and o['metadata'].get('namespace')=='agents')
        resources={r for rule in role['rules'] for r in rule['resources']}
        self.assertTrue({'services','endpointslices','serviceaccounts','roles','rolebindings','networkpolicies'}<=resources)
        self.assertFalse(any(o['kind']=='ClusterRole' for o in docs))
        crd=next(o for o in docs if o['kind']=='CustomResourceDefinition')
        status=crd['spec']['versions'][0]['schema']['openAPIV3Schema']['properties']['status']['properties']
        self.assertIn('coverage',status)
        gate=status['runtimeGate']['properties']
        self.assertTrue({'epoch','generation','revision','revoked','expires_at','pods'}<=set(gate))

    def test_same_compose_renders_both_adapters_and_controller_with_real_trust_contract(self):
        import os
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory)
            for name in ('server','client'):(root/name).mkdir()
            env={**os.environ,'GITHUB_TOKEN':'unit-build-secret','DB_PASSWORD':'unit-private-password',
                'CF_ENFORCEMENT_ADDRESS':'cf.internal:443','CF_ENFORCEMENT_ALLOW_PLAINTEXT':'false',
                'BFF_GRPC_ALLOW_INSECURE_LOCAL':'false','AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL':'false',
                'JOURNAL_TLS_DIRECTORY':directory,'AUDIT_JOURNAL_TLS_SERVER_NAME':'journal.internal',
                'AUDIT_JOURNAL_WRITER_IDENTITIES':'spiffe://unit/qualified-writer',
                'MAX_MEDIATED_BODY_BYTES':'65536','AUDIT_CAPTURE_MAX_BYTES':'4096','AUDIT_REDACT_PATTERNS':'[]',
                'RUNTIME_STATE_DIRECTORY':str(root/'state')}
            env.pop('AUDIT_PERSISTENCE_MODE', None)
            for adapter in ('envoy','shadi','openshell'):
                with self.subTest(adapter=adapter):
                    result=subprocess.run(['docker','compose','--env-file','/dev/null','-f',str(RUNTIME/'compose.yaml'),
                        '--profile',adapter,'--profile','controller','config','--format','json'],env=env,text=True,capture_output=True)
                    self.assertEqual(result.returncode,0,result.stderr)
                    services=json.loads(result.stdout)['services']
                    controller=services['operator']
                    self.assertEqual(controller['tmpfs'],['/tmp:rw,noexec,nosuid,size=16m'])
                    # Native launcher derives owned volume/socket/user context;
                    # the shared recipe exposes no abandoned manual bind mode.
                    self.assertFalse(controller.get('volumes'))
                    self.assertFalse(controller.get('group_add'))
                    self.assertFalse(controller.get('command'))
                    server=services['mediation-core']
                    self.assertEqual(server['environment']['AUDIT_PERSISTENCE_MODE'], 'AUDIT_PERSISTENCE_MODE_CFN')
                    self.assertEqual(server['environment']['BFF_GRPC_AUDIT_WRITER_IDENTITIES'],'spiffe://unit/qualified-writer')
                    self.assertTrue(next(v for v in server['volumes'] if v['target']=='/run/journal/server')['read_only'])
                    client=services[{'envoy':'envoy','shadi':'agentbridge','openshell':'openshell-middleware'}[adapter]]
                    self.assertEqual(client['environment']['AUDIT_JOURNAL_TLS_SERVER_NAME'],'journal.internal')
                    self.assertTrue(next(v for v in client['volumes'] if v['target']=='/run/journal/client')['read_only'])
                    if adapter == 'envoy':
                        native = root / 'native-network.yaml'
                        native.write_text(yaml.safe_dump({'services': {
                            'transport-network': {'image': 'busybox:1.37'},
                            'envoy': {'network_mode': 'service:transport-network'},
                        }}))
                        merged = subprocess.run([
                            'docker', 'compose', '--env-file', '/dev/null',
                            '-f', str(RUNTIME / 'compose.yaml'), '-f', str(native),
                            '--profile', 'envoy', 'config', '--format', 'json',
                        ], env=env, text=True, capture_output=True)
                        self.assertEqual(merged.returncode, 0, merged.stderr)
                        gateway = json.loads(merged.stdout)['services']['envoy']
                        self.assertEqual(gateway['network_mode'], 'service:transport-network')
                        self.assertNotIn('networks', gateway)

    def test_clean_operator_targets_need_only_checkout_and_public_build_bases(self):
        import re
        import tomllib
        source=(ROOT/'deployments/docker/Dockerfile.ioc-operator').read_text()
        stages={}
        current=None
        for line in source.splitlines():
            match=re.match(r'FROM\s+(\S+)\s+AS\s+(\S+)',line,re.IGNORECASE)
            if match:
                base,current=match.groups()
                stages[current]={'base':base,'copies':set()}
                continue
            if current:
                match=re.search(r'COPY\s+--from=(\S+)',line)
                if match:stages[current]['copies'].add(match.group(1))
        public_bases={'golang:1.25.9-bookworm','rust:1.98.1-bookworm',
                      'python:3.12-slim-bookworm','docker:27.5.1-cli'}
        def prerequisites(name,seen=None):
            seen=set() if seen is None else seen
            if name in seen:return set()
            seen.add(name)
            self.assertIn(name,stages,'target refers to an absent build stage')
            stage=stages[name]
            bases=set()
            if stage['base'] in stages:bases|=prerequisites(stage['base'],seen)
            else:
                self.assertIn(stage['base'],public_bases,'operator needs a prebuilt/published sibling image')
                bases.add(stage['base'])
            for dependency in stage['copies']:bases|=prerequisites(dependency,seen)
            return bases
        for target in ('runtime','docker-runtime'):
            with self.subTest(target=target):
                bases=prerequisites(target)
                self.assertIn('rust:1.98.1-bookworm',bases)
                self.assertIn('golang:1.25.9-bookworm',bases)
        self.assertNotIn('docker:27.5.1-cli',prerequisites('runtime'))
        self.assertIn('docker:27.5.1-cli',prerequisites('docker-runtime'))
        self.assertNotIn('SHADI_HOST_IMAGE',source)
        # The operator packages the small identity CLI, never a placeholder or
        # the full transport host. The host target reuses its compiled deps.
        dependency_build=source.index('cargo build --locked --release -p ioc-shadi-identity')
        build=source.rindex('cargo build --locked --release -p ioc-shadi-identity')
        invalidate=source.index("find crates/ioc-shadi-identity -name '*.rs' -exec touch {} +")
        copy=source.index('COPY crates/ioc-shadi-identity ./crates/ioc-shadi-identity')
        self.assertLess(dependency_build,copy)
        self.assertLess(copy,invalidate)
        self.assertLess(invalidate,build)
        self.assertLess(build,source.index('&& cp target/release/ioc-shadi-identity /out/ioc-shadi-identity'))
        identity_stage=source.split('AS identity-build',1)[1].split('FROM identity-build AS host-build',1)[0]
        self.assertNotIn('fn main()',identity_stage.split('COPY crates/ioc-shadi-identity ./crates/ioc-shadi-identity',1)[1])
        self.assertNotIn('cargo build --locked --release -p ioc-shadi-host',identity_stage)
        workspace=tomllib.loads((ROOT/'Cargo.toml').read_text())['workspace']['members']
        self.assertEqual(set(workspace),{'crates/ioc-shadi-host','crates/ioc-shadi-verifier','crates/ioc-shadi-identity'})
        self.assertIn('COPY --from=identity-build /out/ioc-shadi-identity /usr/local/bin/ioc-shadi-identity',source)
        self.assertEqual(prerequisites('shadi-runtime'), {'rust:1.98.1-bookworm','python:3.12-slim-bookworm'})
        self.assertIn('COPY --from=host-build /out/ioc-shadi-host /usr/local/bin/ioc-shadi-host',source)


    def test_readonly_operator_has_bounded_private_identity_scratch(self):
        result=subprocess.run(['helm','template','test',str(CHART),'-f',str(CHART/'tests/operator-values.yaml')],text=True,capture_output=True)
        self.assertEqual(result.returncode,0,result.stderr)
        docs=[o for o in yaml.safe_load_all(result.stdout) if o]
        operator=next(o for o in docs if o['kind']=='Deployment' and o['metadata']['name'].endswith('-operator'))
        pod=operator['spec']['template']['spec'];container=pod['containers'][0]
        self.assertTrue(container['securityContext']['readOnlyRootFilesystem'])
        scratch=next(v for v in pod['volumes'] if v['name']=='identity-scratch')
        self.assertEqual(scratch['emptyDir'],{'medium':'Memory','sizeLimit':'16Mi'})
        mount=next(m for m in container['volumeMounts'] if m['name']=='identity-scratch')
        self.assertEqual(mount['mountPath'],'/tmp')
        self.assertFalse(mount.get('readOnly',False))
        self.assertEqual(pod['securityContext']['fsGroup'],65532)
