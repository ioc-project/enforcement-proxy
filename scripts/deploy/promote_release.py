#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Promote exact CI-published OCI indexes; never rebuild or overwrite conflicts."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time

if __package__:
    from .release_manifest import IMAGES, validate
else:
    from release_manifest import IMAGES, validate


def run(args):
    return subprocess.check_output(args, text=True).strip()


def version(value):
    number = r'(?:0|[1-9][0-9]*)'
    if len(value) > 128 or not re.fullmatch(r'v?' + number + r'\.' + number + r'\.' + number + r'(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?', value):
        raise ValueError('Expected a Docker-compatible version tag, e.g. 0.0.1-alpha')
    return value


def qualified_run(sha, repository):
    rows = json.loads(run(['gh', 'run', 'list', '--workflow', 'ci.yml', '--branch', 'main',
        '--repo', repository, '--event', 'push', '--commit', sha, '--limit', '20',
        '--json', 'databaseId,attempt,status,conclusion,headSha,headBranch,event']))
    for row in rows:
        if row['status'] == 'completed' and row['conclusion'] == 'success':
            details = json.loads(run(['gh', 'run', 'view', str(row['databaseId']),
                '--repo', repository, '--attempt', str(row['attempt']),
                '--json', 'databaseId,attempt,status,conclusion,headSha,headBranch,event,jobs']))
            expected = {'databaseId': row['databaseId'], 'attempt': row['attempt'],
                        'status': 'completed', 'conclusion': 'success',
                        'headSha': sha, 'headBranch': 'main', 'event': 'push'}
            if any(details.get(key) != value for key, value in expected.items()):
                raise ValueError('CI run attempt does not match the requested main publication')
            if any(j['name'] == 'Publish GHCR images and Helm chart' and j['conclusion'] == 'success'
                   for j in details['jobs']):
                return {'ci_run': row['databaseId'], 'ci_attempt': row['attempt']}
    if rows and all(row['status'] == 'completed' for row in rows):
        raise ValueError('No successful CI publication for this exact commit')
    return None


def digest(reference):
    result = subprocess.run(['crane', 'digest', reference], text=True, capture_output=True)
    if result.returncode == 0:
        return result.stdout.strip()
    if 'MANIFEST_UNKNOWN' in result.stderr or 'NAME_UNKNOWN' in result.stderr:
        return None
    raise RuntimeError(result.stderr)


def publication_manifest(sha, repository, ci):
    with tempfile.TemporaryDirectory() as directory:
        run(['gh', 'run', 'download', str(ci['ci_run']), '--repo', repository,
             '--name', f'release-images-{ci["ci_run"]}-{ci["ci_attempt"]}', '--dir', directory])
        manifest = json.loads((Path(directory) / 'release-images.json').read_text(encoding='utf-8'))
    validate(manifest, repository, sha, ci['ci_run'], ci['ci_attempt'])
    return manifest


def plan(manifest, sha, tag, repository, ci):
    images = validate(manifest, repository, sha, ci['ci_run'], ci['ci_attempt'])
    rows = []
    for entry in images:
        image, source = entry['image'], entry['digest']
        if digest(image + '@' + source) != source:
            raise ValueError('Missing CI source image: ' + image)
        target = digest(image + ':' + tag)
        if target and target != source:
            raise ValueError('Refusing to overwrite conflicting release tag: ' + image)
        rows.append({'image': image, 'digest': source, 'tag': tag})
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--tag', required=True, type=version)
    parser.add_argument('--sha', required=True)
    parser.add_argument('--wait-seconds', type=int, default=2400)
    parser.add_argument('--output', type=Path, default=Path('release-images.json'))
    args = parser.parse_args()
    if not re.fullmatch('[0-9a-f]{40}', args.sha):
        parser.error('sha must be a full commit hash')
    # A release cannot select an unreviewed branch commit.
    subprocess.run(['git', 'merge-base', '--is-ancestor', args.sha, 'origin/main'], check=True)
    deadline = time.monotonic() + args.wait_seconds
    repository = os.environ.get('GITHUB_REPOSITORY') or run(['gh', 'repo', 'view', '--json', 'nameWithOwner', '--jq', '.nameWithOwner'])
    while True:
        ci = qualified_run(args.sha, repository)
        if ci:
            break
        if time.monotonic() >= deadline:
            raise TimeoutError('Timed out waiting for exact-commit CI publication')
        print('Waiting for main CI publication...', flush=True)
        time.sleep(30)
    manifest = publication_manifest(args.sha, repository, ci)
    rows = plan(manifest, args.sha, args.tag, repository, ci)
    for row in rows:
        run(['crane', 'tag', row['image'] + '@' + row['digest'], args.tag])
        if digest(row['image'] + ':' + args.tag) != row['digest']:
            raise RuntimeError('Release digest verification failed: ' + row['image'])
        print('Verified ' + row['image'] + ':' + args.tag, flush=True)
    args.output.write_text(json.dumps({'revision': args.sha, 'tag': args.tag, **ci,
                                      'repository': repository, 'images': rows}, indent=2) + '\n')


if __name__ == '__main__':
    main()
