# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Conditionally update CE inputs within an existing application Helm release."""
import json
import re

from . import operations
from ioc_proxy_cli.config import document, text
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.state import save


def owned(metadata, namespace, release, name):
    return (isinstance(metadata, dict) and metadata.get('name') == name and
            metadata.get('namespace') == namespace and not metadata.get('deletionTimestamp') and
            metadata.get('annotations', {}).get('meta.helm.sh/release-name') == release and
            metadata.get('annotations', {}).get('meta.helm.sh/release-namespace') == namespace and
            metadata.get('labels', {}).get('app.kubernetes.io/managed-by') == 'Helm')


def inputs(config):
    ce = config.data['ce']
    namespace = ce.get('namespace', config.data.get('kubernetes', {}).get('namespace'))
    if config.data['infra'] != 'kubernetes' or ce['mode'] != 'custom' or ce.get('chart') or ce.get('manifests'):
        raise SetupError('ce.patches requires custom Kubernetes CE workloads without chart or manifests')
    release = text(ce.get('release'), 'ce.release')
    entries = ce.get('patches')
    if not isinstance(entries, list) or not entries:
        raise SetupError('ce.patches must be a nonempty array')
    result, resources = [], set()
    for entry in entries:
        if (not isinstance(entry, dict) or set(entry) - {'resource', 'file', 'create_file'} or
                not isinstance(entry.get('resource'), str) or
                not re.fullmatch(r'(configmap|deployment|statefulset)/[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?', entry['resource']) or
                entry['resource'] in resources):
            raise SetupError('CE patches require distinct exact configmap/deployment/statefulset names')
        resource = entry['resource']
        resources.add(resource)
        try:
            edits = json.loads(config.resolve(entry['file']).read_text())
            if not isinstance(edits, list):
                raise ValueError()
            if edits:
                for index, field in enumerate(('uid', 'resourceVersion')):
                    if (edits[index].get('op') != 'test' or edits[index].get('path') != '/metadata/' + field or
                            not isinstance(edits[index].get('value'), str) or not edits[index]['value']):
                        raise ValueError()
                prefix = '/data/' if resource.startswith('configmap/') else '/spec/template/'
                for edit in edits[2:]:
                    if (edit.get('op') not in ('test', 'add', 'replace', 'remove') or
                            not isinstance(edit.get('path'), str) or not edit['path'].startswith(prefix)):
                        raise ValueError()
            create = None
            if entry.get('create_file'):
                create = document(config.resolve(entry['create_file']))
                if (not resource.startswith('configmap/') or create.get('kind') != 'ConfigMap' or
                        create.get('apiVersion') != 'v1' or
                        not owned(create.get('metadata'), namespace, release, resource.split('/')[1])):
                    raise ValueError()
            if not edits and create is None:
                raise ValueError()
        except (ValueError, OSError, KeyError, TypeError, IndexError, AttributeError):
            raise SetupError('CE patch inputs must preserve Helm ownership and include UID/resourceVersion preconditions') from None
        result.append((resource, edits, create))
    return result


def apply(config):
    ce = config.data['ce']
    namespace = ce.get('namespace', config.data['kubernetes']['namespace'])
    pending = []
    # Verify every existing resource before the first mutation. Read each input
    # once so owner-generated changes cannot replace it between validation/apply.
    for resource, edits, create in inputs(config):
        raw = operations.execute(operations.kubectl(config, 'get', resource, '-o', 'json', '--ignore-not-found', namespace=namespace))
        if not raw.strip():
            if create is None:
                raise SetupError('required CE input resource is missing: ' + resource, 'ownership_conflict')
            pending.append((resource, None, create))
            continue
        try:
            metadata = json.loads(raw)['metadata']
            if (not edits or not owned(metadata, namespace, ce['release'], resource.split('/')[1]) or
                    metadata.get('uid') != edits[0]['value'] or metadata.get('resourceVersion') != edits[1]['value']):
                raise ValueError()
        except (ValueError, KeyError, TypeError, AttributeError):
            raise SetupError('CE input changed or is not owned by the selected Helm release: ' + resource, 'ownership_conflict') from None
        pending.append((resource, edits, None))
    for index, (resource, edits, create) in enumerate(pending):
        if create is not None:
            snapshot = config.state / ('ce-create-' + str(index) + '.json')
            save(snapshot, create)
            argv = operations.kubectl(config, 'create', '-f', str(snapshot), namespace=namespace)
        else:
            argv = operations.kubectl(config, 'patch', resource, '--type=json', '-p', json.dumps(edits), namespace=namespace)
        operations.execute(argv)
    for resource, _, _ in pending:
        if not resource.startswith('configmap/'):
            operations.execute(operations.kubectl(config, 'rollout', 'status', resource,
                '--timeout=180s', namespace=namespace))
    return {'operation': 'patch-ce-inputs', 'completed': True}
