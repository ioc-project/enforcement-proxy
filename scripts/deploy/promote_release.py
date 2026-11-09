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
import time

IMAGES = ['ioc-scaling-enforcement-mediation'] + [
    'ioc-scaling-enforcement-proxy-' + name for name in
    ('operator', 'operator-docker', 'sidecar', 'wasm', 'openshell-middleware', 'shadi-verifier', 'shadi-host',
     'slim-mcp-host', 'mcp-ingress-guard', 'ui')]


def run(args):
    return subprocess.check_output(args, text=True).strip()


def version(value):
    number = r'(?:0|[1-9][0-9]*)'
    if len(value) > 128 or not re.fullmatch(r'v?' + number + r'\.' + number + r'\.' + number + r'(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?', value):
        raise ValueError('Expected a Docker-compatible version tag, e.g. 0.0.1-alpha')
    return value


def qualified_run(sha):
    rows = json.loads(run(['gh', 'run', 'list', '--workflow', 'ci.yml', '--branch', 'main',
        '--event', 'push', '--commit', sha, '--limit', '20', '--json', 'databaseId,status,conclusion']))
    for row in rows:
        if row['status'] == 'completed' and row['conclusion'] == 'success':
            jobs = json.loads(run(['gh', 'run', 'view', str(row['databaseId']), '--json', 'jobs']))['jobs']
            if any(j['name'] == 'Publish GHCR images and Helm chart' and j['conclusion'] == 'success' for j in jobs):
                return row['databaseId']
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


def plan(images, sha, tag):
    rows = []
    for image in images:
        source = digest(image + ':sha-' + sha)
        if not source:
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
    while True:
        ci = qualified_run(args.sha)
        if ci:
            break
        if time.monotonic() >= deadline:
            raise TimeoutError('Timed out waiting for exact-commit CI publication')
        print('Waiting for main CI publication...', flush=True)
        time.sleep(30)
    rows = plan(['ghcr.io/' + os.environ.get('GITHUB_REPOSITORY_OWNER', 'cisco-eti').lower() + '/' + name for name in IMAGES], args.sha, args.tag)
    for row in rows:
        run(['crane', 'tag', row['image'] + '@' + row['digest'], args.tag])
        if digest(row['image'] + ':' + args.tag) != row['digest']:
            raise RuntimeError('Release digest verification failed: ' + row['image'])
        print('Verified ' + row['image'] + ':' + args.tag, flush=True)
    args.output.write_text(json.dumps({'revision': args.sha, 'tag': args.tag, 'ci_run': ci, 'images': rows}, indent=2) + '\n')


if __name__ == '__main__':
    main()
