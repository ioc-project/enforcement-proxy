#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Promote current-run native OCI archives without invoking a build."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile

IMAGES = ('operator', 'operator-docker', 'sidecar', 'wasm',
          'shadi-verifier', 'shadi-host', 'slim-mcp-host', 'mcp-ingress-guard', 'node-guard', 'envoy-runtime',
          'openshell-middleware')
ARCHES = ('amd64', 'arm64')


def validate_archive(path, arch, sha):
    """Require the expected revision/platform and its two attached attestations."""
    with tarfile.open(path) as archive:
        def read(name):
            stream = archive.extractfile(name)
            if stream is None:
                raise ValueError(f'{path}: missing {name}')
            return stream.read()

        def blob(descriptor):
            digest = descriptor['digest']
            if not re.fullmatch(r'sha256:[0-9a-f]{64}', digest):
                raise ValueError(f'{path}: invalid OCI digest')
            data = read('blobs/sha256/' + digest[7:])
            if hashlib.sha256(data).hexdigest() != digest[7:]:
                raise ValueError(f'{path}: OCI metadata digest mismatch')
            return json.loads(data)

        index = json.loads(read('index.json'))
        # OCI exporters may wrap the attested index in a named layout descriptor.
        for _ in range(4):
            manifests = index['manifests']
            if len(manifests) != 1 or manifests[0].get('platform'):
                break
            index = blob(manifests[0])
        runtime = [m for m in index['manifests'] if m.get('platform', {}).get('os') == 'linux']
        if len(runtime) != 1 or runtime[0]['platform']['architecture'] != arch:
            raise ValueError(f'{path}: expected exactly linux/{arch}')
        config = blob(blob(runtime[0])['config'])
        if (config.get('os'), config.get('architecture')) != ('linux', arch):
            raise ValueError(f'{path}: runtime config platform mismatch')
        if config.get('config', {}).get('Labels', {}).get('org.opencontainers.image.revision') != sha:
            raise ValueError(f'{path}: revision mismatch')
        predicates = set()
        for descriptor in index['manifests']:
            annotations = descriptor.get('annotations', {})
            if (annotations.get('vnd.docker.reference.type') == 'attestation-manifest'
                    and annotations.get('vnd.docker.reference.digest') == runtime[0]['digest']):
                for layer in blob(descriptor)['layers']:
                    predicates.add(blob(layer).get('predicateType', ''))
        if ('https://spdx.dev/Document' not in predicates
                or not any(p.startswith('https://slsa.dev/provenance/') for p in predicates)):
            raise ValueError(f'{path}: missing SBOM or provenance attestation')


def checked_digest(value):
    value = value.strip()
    if not re.fullmatch(r'sha256:[0-9a-f]{64}', value):
        raise ValueError('Invalid registry digest: ' + value)
    return value


def current_main(sha):
    if (os.environ.get('GITHUB_EVENT_NAME'), os.environ.get('GITHUB_REF')) != ('push', 'refs/heads/main'):
        raise ValueError('latest requires a main push')
    if os.environ.get('GITHUB_SHA') != sha:
        raise ValueError('latest requires the workflow revision')
    head = subprocess.check_output([
        'gh', 'api', f'repos/{os.environ["GITHUB_REPOSITORY"]}/git/ref/heads/main',
        '--jq', '.object.sha'], text=True).strip()
    if not re.fullmatch(r'[0-9a-f]{40}', head):
        raise ValueError('Could not verify the current remote main head')
    return head == sha


def publish(directory, name, image, tag, sha, *, update_latest=False):
    if tag == 'latest':
        raise ValueError('Use --update-latest to update the latest alias')
    # Check both architectures before the first registry write.
    for arch in ARCHES:
        validate_archive(directory / f'{name}-{arch}.tar', arch, sha)
    sources = []
    authfile = Path(os.environ.get('DOCKER_CONFIG', str(Path.home() / '.docker'))) / 'config.json'
    with tempfile.TemporaryDirectory() as temporary:
        root = Path(temporary)
        for arch in ARCHES:
            digestfile = root / f'{arch}.digest'
            staging = f'{image}:ci-{sha}-{os.environ.get("GITHUB_RUN_ID", "local")}-{os.environ.get("GITHUB_RUN_ATTEMPT", "1")}-{arch}'
            subprocess.run(['skopeo', 'copy', '--all', '--preserve-digests',
                            '--retry-times', '3', '--authfile', str(authfile),
                            '--digestfile', str(digestfile),
                            f'oci-archive:{directory / f"{name}-{arch}.tar"}',
                            'docker://' + staging], check=True)
            sources.append(image + '@' + checked_digest(digestfile.read_text()))
        metadata = root / 'metadata.json'
        tags = ['--tag', f'{image}:{tag}', '--tag', f'{image}:sha-{sha}']
        # Query after the slow transfers, immediately before the alias write.
        # A stale rerun still publishes its SHA/date tags, never latest.
        if update_latest and current_main(sha):
            tags += ['--tag', f'{image}:latest']
        subprocess.run(['docker', 'buildx', 'imagetools', 'create', *tags,
                        '--metadata-file', str(metadata), *sources], check=True)
        return checked_digest(json.loads(metadata.read_text())['containerimage.descriptor']['digest'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--directory', type=Path, required=True)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--name', choices=IMAGES)
    parser.add_argument('--image')
    parser.add_argument('--tag')
    parser.add_argument('--update-latest', choices=('true', 'false'), default='false',
                        help='Update latest only for a qualified main push')
    args = parser.parse_args()
    sha = os.environ['GITHUB_SHA']
    if not re.fullmatch(r'[0-9a-f]{40}', sha):
        parser.error('GITHUB_SHA must be a full commit SHA')
    if args.check:
        for name in IMAGES:
            for arch in ARCHES:
                validate_archive(args.directory / f'{name}-{arch}.tar', arch, sha)
        print(f'Validated all {len(IMAGES) * len(ARCHES)} current-revision native images and attestations')
    else:
        if not all((args.name, args.image, args.tag)):
            parser.error('--name, --image and --tag are required for publication')
        digest = publish(args.directory, args.name, args.image, args.tag, sha,
                         update_latest=args.update_latest == 'true')
        with open(os.environ['GITHUB_OUTPUT'], 'a') as output:
            output.write(f'digest={digest}\n')
        print(f'Published {args.image}@{digest}')


if __name__ == '__main__':
    main()
