# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Demo-owned inputs for installed CLI proxy enrollment and retirement."""
import json
from copy import deepcopy
from pathlib import Path
from dataclasses import dataclass

import demo_cli


@dataclass
class KubernetesDemoCLI:
    DEMO: Path
    NAME: str
    NAMESPACE: str
    OPERATOR_NAMESPACE: str
    SOURCE: str
    RELEASE: str

    demo_cli = demo_cli

    def config_path(self, cluster):
        previous = self.DEMO / '.local/ioc-proxy-cli' / cluster.context
        if previous.exists() or previous.is_symlink():
            raise ValueError('Previous CLI state exists for this Kubernetes demo profile. Verify its ownership '
                             'before starting another installation.')
        return self.DEMO / '.local/ioc-proxy-cli' / cluster.context / 'setup.json'

    def check_ownership(self, cluster):
        """Existing releases require a CLI receipt; never infer adoption from names."""
        state = self.config_path(cluster).parent / 'state'
        if (state / 'installation.json').is_file():
            receipt = json.loads((state / 'installation.json').read_text())
            expected = {'name': self.NAME, 'infra': 'kubernetes', 'context': cluster.context,
                        'root': str(self.config_path(cluster).parent.resolve()),
                        'namespace': self.NAMESPACE, 'operator_namespace': self.OPERATOR_NAMESPACE,
                        'release': self.RELEASE, 'identity_source': self.SOURCE}
            if any(receipt.get(key) != value for key, value in expected.items()):
                raise ValueError('CLI installation receipt differs from this exact demo profile; '
                                 'recover its original configuration before changing workloads.')
            return
        source = cluster.kubectl('-n', self.OPERATOR_NAMESPACE, 'get', 'configmap/' + self.SOURCE,
                                 '-o', 'name', '--ignore-not-found')
        release = cluster.kubectl('-n', self.OPERATOR_NAMESPACE, 'get', 'secrets',
                                  '-l', 'owner=helm,name=' + self.RELEASE, '-o', 'name')
        if source.strip() or release.strip():
            raise ValueError('Existing legacy proxy release ' + self.RELEASE + ' in ' + cluster.context + '/' +
                self.OPERATOR_NAMESPACE + ' has no CLI installation receipt. Preserve its canonical identity and '
                'provisioning receipt; use a fresh isolated demo profile with identity=/absolute/identities.yaml '
                'and bootstrap=no, or complete owner-verified receipt migration before updating this release. '
                'Do not delete the platform, PVCs or identity source to bypass this check.')

    def configure(self, cluster, values, identity_path, supplied, *, server_side=None):
        self.check_ownership(cluster)
        path = self.config_path(cluster)
        entry = values['operator']['identities'][self.SOURCE]
        selected = json.loads(entry['identity'])
        selected_path = Path(identity_path).resolve()
        if selected != supplied:
            selected_path = path.parent / 'controller-identities.json'
            demo_cli.write_private(selected_path, selected)
        values_path = path.parent / 'proxy-values.json'
        demo_cli.write_private(values_path, values)
        config = {'schema_version': 1, 'name': self.NAME, 'infra': 'kubernetes',
            'adapter': entry['adapter'], 'state_directory': str(path.parent / 'state'),
            'platform': {'mode': 'external',
                         'cf_address': values['operator']['runtime']['CF_ENFORCEMENT_ADDRESS']},
            'mas': {'mode': 'existing', 'identity_file': str(selected_path)},
            'ce': {'mode': 'none'},
            'proxy': {'values_file': str(values_path), 'timeout': 300},
            'kubernetes': {'provider': 'existing', 'context': cluster.context,
                           'namespace': self.NAMESPACE, 'operator_namespace': self.OPERATOR_NAMESPACE,
                           'release': self.RELEASE, 'identity_source': self.SOURCE}}
        if server_side is not None:
            config['proxy']['server_side'] = server_side
        demo_cli.write_private(path, config)
        return path

    def enroll(self, cluster, values, identity_path, supplied, *, server_side=None, application_objects=None):
        demo_cli.require_installed()
        if not supplied['workloads']:
            return self.down(cluster)
        path = self.configure(cluster, values, identity_path, supplied, server_side=server_side)
        if application_objects is not None:
            application = path.parent / 'application.json'
            demo_cli.write_private(application, {'apiVersion': 'v1', 'kind': 'List', 'items': application_objects})
            config = json.loads(path.read_text())
            config['proxy']['application_files'] = [str(application)]
            demo_cli.write_private(path, config)
        return demo_cli.invoke(path, 'enroll')

    def _retirement(self, cluster, action, *, source=None):
        path = self.config_path(cluster)
        state = path.parent / 'state'
        if (not path.is_file() or not (state / 'installation.json').is_file()
                or not any((state / name).is_file() for name in ('selected-identity.json', 'pending-identity.json'))):
            raise ValueError('Proxy retirement requires the profile CLI enrollment receipt and saved identity. '
                             'Preserve the existing installation and use its original owner lifecycle for legacy retirement.')
        if source is not None:
            expected = path.parent / 'retirement-source.json'
            demo_cli.write_private(expected, source)
            return demo_cli.invoke(path, action, options=('--expected-source-file', str(expected)))
        return demo_cli.invoke(path, action)

    def status(self, cluster):
        path = self.config_path(cluster)
        if not path.is_file() and (path.parent / 'platform.json').is_file():
            path = path.parent / 'platform.json'
        return demo_cli.invoke(path, 'status')

    def retire(self, cluster, *, source=None):
        return self._retirement(cluster, 'retire', source=source)

    def down(self, cluster, *, source=None):
        return self._retirement(cluster, 'down', source=source)

    def management_origin(self, cluster):
        return ('kubernetes:' + cluster.context + '/namespace:' + self.NAMESPACE +
                '/service:ioc-scale-cf-mgmt-svc:9000')

    def management_config(self, cluster, base, env, *, identity_path=None, registration=None, readiness_url=None):
        """Keep registration receipts stable while loopback transport ports change."""
        path = self.config_path(cluster).parent / 'management.json'
        selected = Path(identity_path or self.DEMO / '.local/provisioning' / cluster.context / 'identities.json').resolve()
        mas = {'mode': 'existing', 'identity_file': str(selected)}
        if registration is not None:
            manifest = path.parent / 'registration.json'
            demo_cli.write_private(manifest, registration)
            mas.update(mode='register', registration_file=str(manifest))
        config = {'schema_version': 1, 'name': self.NAME, 'infra': 'kubernetes',
            'adapter': env.get('DEMO_ADAPTER', 'envoy'),
            'state_directory': str(path.parent / 'management-state'),
            'platform': {'mode': 'external', 'management_url': base,
                         'management_origin': self.management_origin(cluster),
                         'cfn_name': env.get('CFN_NAME') or self.NAME},
            'mas': mas,
            'ce': {'mode': 'existing', 'type': 'CASA', 'address': 'ioc-cf-demo-ce:18001',
                   'readiness_url': readiness_url or ''},
            'proxy': {'timeout': 120},
            'kubernetes': {'provider': 'existing', 'context': cluster.context,
                           'namespace': self.NAMESPACE, 'operator_namespace': self.OPERATOR_NAMESPACE,
                           'release': self.RELEASE, 'identity_source': self.SOURCE}}
        demo_cli.write_private(path, config)
        return path

    def registered_identity(self, cluster, path):
        """Validate completed CLI output when recovering a pre-selection interruption."""
        receipt_path = self.config_path(cluster).parent / 'management-state/registration.json'
        receipt = json.loads(receipt_path.read_text())
        supplied = json.loads(Path(path).read_text())
        if receipt.get('state') != 'complete' or receipt.get('identity') != supplied:
            raise ValueError('Canonical identity differs from the completed CLI registration receipt')
        return supplied

    def apply_platform(self, cluster, values, chart, release, *, server_side=None, namespace=None):
        """Apply the owner-verified shared native chart without splitting its release."""
        demo_cli.require_installed()
        namespace = namespace or self.NAMESPACE
        path = self.config_path(cluster).parent / 'platform.json'
        values_path = path.parent / 'platform-values.json'
        demo_cli.write_private(values_path, values)
        platform = {'mode': 'managed', 'namespace': namespace, 'release': release,
                    'chart': str(Path(chart).resolve()), 'values_files': [str(values_path)],
                    'mutable_values': True, 'timeout': 300}
        if server_side is not None:
            platform['server_side'] = server_side
        config = {'schema_version': 1, 'name': self.NAME, 'infra': 'kubernetes',
            'adapter': values.get('adapter', 'envoy'),
            'state_directory': str(path.parent / 'platform-state'),
            'platform': platform, 'mas': {'mode': 'existing'}, 'ce': {'mode': 'none'},
            'proxy': {},
            'kubernetes': {'provider': 'existing', 'context': cluster.context,
                           'namespace': namespace, 'operator_namespace': self.OPERATOR_NAMESPACE,
                           'release': self.RELEASE, 'identity_source': self.SOURCE}}
        demo_cli.write_private(path, config)
        return demo_cli.invoke(path, 'apply-platform')

    def ce_patches(self, cluster, objects):
        """Project native CE inputs into resource-version guarded, narrowly scoped edits."""
        directory = self.config_path(cluster).parent
        selected = [obj for obj in objects if
            (obj['kind'] == 'ConfigMap' and obj['metadata']['name'] in ('demo-configs', 'demo-state')) or
            (obj['kind'] == 'Deployment' and (obj['metadata']['name'] == 'ioc-cf-demo-ce' or
                                             obj['metadata'].get('labels', {}).get('app') == 'event-exporter'))]
        if len(selected) != 4:
            raise ValueError('Native CE preparation requires its policy/state and CE/exporter Deployments')
        patches = []
        for desired in selected:
            name = desired['metadata']['name']
            resource = desired['kind'].lower() + '/' + name
            patch_path = directory / ('ce-patch-' + name + '.json')
            entry = {'resource': resource, 'file': str(patch_path)}
            if name == 'demo-state':
                create_path = directory / 'ce-create-demo-state.json'
                created = deepcopy(desired)
                created['metadata'].setdefault('annotations', {}).update({
                    'meta.helm.sh/release-name': self.RELEASE + '-demo',
                    'meta.helm.sh/release-namespace': self.NAMESPACE})
                created['metadata'].setdefault('labels', {})['app.kubernetes.io/managed-by'] = 'Helm'
                demo_cli.write_private(create_path, created)
                entry['create_file'] = str(create_path)
            raw = cluster.kubectl('-n', self.NAMESPACE, 'get', resource, '-o', 'json', '--ignore-not-found')
            if not raw.strip():
                if name != 'demo-state':
                    raise ValueError('Native platform must exist before CE preparation: ' + resource)
                operations = []
            else:
                live = json.loads(raw)
                meta = live['metadata']
                operations = [{'op': 'test', 'path': '/metadata/' + key, 'value': meta[key]}
                              for key in ('uid', 'resourceVersion')]
                if desired['kind'] == 'ConfigMap':
                    for key in (('mas-id',) if name == 'demo-state' else ('config.json', 'event-rules.yaml')):
                        escaped = key.replace('~', '~0').replace('/', '~1')
                        operations.append({'op': 'add', 'path': '/data/' + escaped, 'value': desired['data'][key]})
                else:
                    template = live['spec']['template']
                    annotations = deepcopy(template['metadata'].get('annotations', {}))
                    annotations['checksum/demo-config'] = desired['spec']['template']['metadata']['annotations']['checksum/demo-config']
                    operations.append({'op': 'add', 'path': '/spec/template/metadata/annotations', 'value': annotations})
                    if name == 'ioc-cf-demo-ce':
                        desired_env = {item['name']: item for item in desired['spec']['template']['spec']['containers'][0]['env']}
                        containers = template['spec']['containers']
                        index = next(index for index, item in enumerate(containers) if item['name'] == 'app')
                        env = {item['name']: item for item in containers[index].get('env', [])}
                        env.update(desired_env)
                        operations.append({'op': 'add', 'path': '/spec/template/spec/containers/' + str(index) + '/env', 'value': list(env.values())})
            demo_cli.write_private(patch_path, operations)
            patches.append(entry)
        return patches

    def start_ce(self, cluster, objects):
        """Prepare exact CE policy, then start only its existing Helm-owned Deployment."""
        demo_cli.require_installed()
        path = self.config_path(cluster).parent / 'ce.json'
        config = {'schema_version': 1, 'name': self.NAME, 'infra': 'kubernetes',
            'adapter': 'envoy', 'state_directory': str(path.parent / 'ce-state'),
            'platform': {'mode': 'external'}, 'mas': {'mode': 'existing'}, 'proxy': {},
            'ce': {'mode': 'custom', 'namespace': self.NAMESPACE, 'release': self.RELEASE + '-demo',
                   'workloads': ['deployment/ioc-cf-demo-ce'], 'patches': self.ce_patches(cluster, objects)},
            'kubernetes': {'provider': 'existing', 'context': cluster.context,
                           'namespace': self.NAMESPACE, 'operator_namespace': self.OPERATOR_NAMESPACE,
                           'release': self.RELEASE, 'identity_source': self.SOURCE}}
        demo_cli.write_private(path, config)
        return demo_cli.invoke(path, 'ce-up')

    def recovery_options(self, env):
        value = env.get('DEMO_RECOVER_MAS_ID')
        if not value:
            return ()
        if not isinstance(value, str) or value != value.strip() or any(ord(c) < 32 for c in value):
            raise ValueError('Recovery requires an exact canonical MAS ID without surrounding whitespace')
        return ('--recover-mas-id', value)
