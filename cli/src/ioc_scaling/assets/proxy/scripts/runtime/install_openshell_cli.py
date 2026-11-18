# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Install the pinned upstream CLI at image build time, never at runtime."""
import hashlib
from io import BytesIO
from pathlib import Path
import sys
import tarfile
from urllib.request import urlopen

VERSION = '0.1.6'
REVISION = 'ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47'
CHECKSUMS = {
    'amd64': ('x86_64', '2951c67366f3e3584ed9cec8d49b9f0b0eefc8cacea8b0582ac164590492f136'),
    'arm64': ('aarch64', '259452a6065c4f76e71884b84e8696cc0fec2f8a832891d333f268ca7bb55a21'),
}


def install(architecture, destination):
    target, checksum = CHECKSUMS[architecture]
    asset = f'openshell-{target}-unknown-linux-musl.tar.gz'
    with urlopen(f'https://github.com/NVIDIA/OpenShell/releases/download/v{VERSION}/{asset}', timeout=120) as response:
        archive = response.read(128 * 1024 * 1024 + 1)
    if len(archive) > 128 * 1024 * 1024 or hashlib.sha256(archive).hexdigest() != checksum:
        raise ValueError('OpenShell v0.1.6 archive checksum mismatch')
    with tarfile.open(fileobj=BytesIO(archive)) as bundle:
        members = [member for member in bundle.getmembers() if member.isfile() and Path(member.name).name == 'openshell']
        if len(members) != 1:
            raise ValueError('OpenShell archive must contain exactly one CLI')
        binary = bundle.extractfile(members[0]).read()
    destination = Path(destination)
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_bytes(binary)
    destination.chmod(0o755)


if __name__ == '__main__':
    install(sys.argv[1], sys.argv[2])
