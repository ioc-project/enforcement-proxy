#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Record publication outputs, bound to one CI run attempt and revision."""
import argparse
import json
import os
from pathlib import Path
import re

IMAGES = [
    'ioc-' + name for name in
    ('operator', 'operator-docker', 'sidecar', 'wasm', 'openshell-middleware', 'shadi-verifier', 'shadi-host',
     'slim-mcp-host', 'mcp-ingress-guard', 'node-guard', 'envoy-runtime')]


def binding(repository, revision, run_id, attempt):
    if not re.fullmatch(r'[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+', repository):
        raise ValueError('Invalid GitHub repository')
    if not re.fullmatch(r'[0-9a-f]{40}', revision):
        raise ValueError('Revision must be a full commit SHA')
    if any(type(value) is not int or value < 1 for value in (run_id, attempt)):
        raise ValueError('CI run and attempt must be positive integers')
    return {'schema_version': 1, 'repository': repository, 'revision': revision,
            'ci_run': run_id, 'ci_attempt': attempt}


def validate(manifest, repository, revision, run_id, attempt):
    expected = binding(repository, revision, run_id, attempt)
    if not isinstance(manifest, dict) or any(
            type(manifest.get(key)) is not type(value) or manifest[key] != value
            for key, value in expected.items()):
        raise ValueError('Release manifest does not match the qualified CI run/attempt/revision')
    images = manifest.get('images')
    if not isinstance(images, list):
        raise ValueError('Release manifest must contain an image list')
    prefix = 'ghcr.io/' + repository.split('/')[0].lower() + '/'
    expected_images = {prefix + name for name in IMAGES}
    seen = set()
    for row in images:
        if not isinstance(row, dict) or not isinstance(row.get('image'), str):
            raise ValueError('Invalid release image entry')
        image = row['image']
        if image not in expected_images or image in seen:
            raise ValueError('Unexpected or duplicate release image: ' + image)
        if not isinstance(row.get('digest'), str) or not re.fullmatch(r'sha256:[0-9a-f]{64}', row['digest']):
            raise ValueError('Invalid release digest: ' + image)
        seen.add(image)
    if seen != expected_images:
        raise ValueError('Missing release images: ' + ', '.join(sorted(expected_images - seen)))
    return images


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', action='append', required=True, help='Published repository@digest (repeat for every image)')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    repository, revision = os.environ['GITHUB_REPOSITORY'], os.environ['GITHUB_SHA']
    run_id, attempt = int(os.environ['GITHUB_RUN_ID']), int(os.environ['GITHUB_RUN_ATTEMPT'])
    manifest = binding(repository, revision, run_id, attempt)
    manifest['images'] = []
    for reference in args.image:
        image, separator, digest = reference.partition('@')
        if not separator:
            raise ValueError('Expected a published repository@digest')
        manifest['images'].append({'image': image, 'digest': digest})
    validate(manifest, repository, revision, run_id, attempt)
    # Never replace an already recorded publication in the same workspace.
    with args.output.open('x', encoding='utf-8') as output:
        output.write(json.dumps(manifest, indent=2) + '\n')


if __name__ == '__main__':
    main()
