# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Select the files still needed to complete a CLI release on PyPI."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
from urllib.error import HTTPError
from urllib.request import Request, urlopen


INDEX_URL = 'https://pypi.org/simple/ioc-proxy-cli/'
VERSION = r'(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)'
DISTRIBUTION = re.compile(rf'ioc_proxy_cli-(?P<version>{VERSION})(?:-.+\.whl|\.tar\.gz)')


def index_files():
    request = Request(INDEX_URL, headers={
        'Accept': 'application/vnd.pypi.simple.v1+json',
        'Cache-Control': 'no-cache',
    })
    try:
        with urlopen(request, timeout=30) as response:
            return json.load(response)['files']
    except HTTPError as error:
        if error.code == 404:
            return []
        raise


def version_key(version):
    return tuple(map(int, version.split('.')))


def distribution_files(version, dist):
    if not re.fullmatch(VERSION, version):
        raise ValueError(f'Invalid final CLI version {version!r}')

    artifacts = {path.name: path for path in dist.iterdir()}
    expected = {f'ioc_proxy_cli-{version}-py3-none-any.whl', f'ioc_proxy_cli-{version}.tar.gz'}
    if artifacts.keys() != expected or not all(path.is_file() for path in artifacts.values()):
        raise ValueError(f'Expected a universal wheel and sdist for ioc-proxy-cli {version}')
    return artifacts


def retained_version(dist, expected):
    sdists = list(dist.glob('ioc_proxy_cli-*.tar.gz'))
    if len(sdists) != 1:
        raise ValueError('Expected one ioc-proxy-cli sdist in the retained artifact')
    version = sdists[0].name.removeprefix('ioc_proxy_cli-').removesuffix('.tar.gz')
    distribution_files(version, dist)
    if expected and version != expected:
        raise ValueError(f'Expected version must match the retained CLI release version {version}')
    return version


def prepare_upload(version, dist, pending):
    artifacts = distribution_files(version, dist)
    missing = set(artifacts)
    candidate_key = version_key(version)
    newest_key = candidate_key
    newest = version
    for entry in index_files():
        name = entry['filename']
        match = DISTRIBUTION.fullmatch(name)
        if not match:
            continue
        published = match['version']
        published_key = version_key(published)
        if published_key > newest_key:
            newest_key = published_key
            newest = published
        if published != version:
            continue
        if name not in artifacts or entry.get('yanked', False) is not False:
            raise ValueError(f'PyPI has an unexpected or yanked file for this release: {name}')
        with artifacts[name].open('rb') as artifact:
            sha256 = hashlib.file_digest(artifact, 'sha256').hexdigest()
        if entry['hashes'].get('sha256') != sha256:
            raise ValueError(f'PyPI already has a different file named {name}')
        missing.discard(name)

    if newest_key > candidate_key and missing == artifacts.keys():
        raise ValueError(f'PyPI already has a newer CLI version {newest}')

    pending.mkdir()
    for name in sorted(missing):
        shutil.copyfile(artifacts[name], pending / name)
    return len(missing)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='command', required=True)
    prepare = commands.add_parser('prepare')
    prepare.add_argument('version')
    prepare.add_argument('dist', type=Path)
    prepare.add_argument('pending', type=Path)
    retained = commands.add_parser('retained-version')
    retained.add_argument('dist', type=Path)
    retained.add_argument('--expected', default='')
    args = parser.parse_args()

    try:
        if args.command == 'retained-version':
            print(retained_version(args.dist, args.expected))
        else:
            count = prepare_upload(args.version, args.dist, args.pending)
            print(f'upload={str(bool(count)).lower()}')
    except (OSError, KeyError, ValueError) as error:
        parser.exit(1, f'CLI release preflight failed: {error}\n')


if __name__ == '__main__':
    main()
