#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Add the repository license header to text formats unsupported by addlicense."""

from datetime import date
from pathlib import Path
import re
import sys


LICENSE_MARKER = re.compile(rb'copyright|mozilla public|spdx-license-identifier', re.I)
DOCKER_DIRECTIVE = re.compile(rb'#\s*(syntax|escape|check)\s*=', re.I)
UTF8_BOM = b'\xef\xbb\xbf'


def preamble_length(path, lines):
    if not lines:
        return 0
    if path.name.lower().startswith('dockerfile.'):
        for index, line in enumerate(lines):
            if not DOCKER_DIRECTIVE.match(line):
                return index
        return len(lines)
    if lines[0].startswith((b'#!', b'<?xml ')):
        return 1
    if path.suffix.lower() == '.md' and lines[0].rstrip() == b'---':
        for index, line in enumerate(lines[1:], 1):
            if line.rstrip() in (b'---', b'...'):
                return index + 1
    return 0


def add_header(path, template):
    original = path.read_bytes()
    if LICENSE_MARKER.search(original[:1000]):
        return
    bom = UTF8_BOM if original.startswith(UTF8_BOM) else b''
    content = original[len(bom):]
    newline = b'\r\n' if b'\r\n' in content else b'\n'
    lines = content.splitlines(keepends=True)
    offset = preamble_length(path, lines)
    prefix = b''.join(lines[:offset])
    if prefix and not prefix.endswith(b'\n'):
        prefix += newline
    if path.suffix.lower() in ('.md', '.svg'):
        header = [b'<!--', *template, b'-->']
    else:
        comment = b'// ' if path.name == 'go.mod' else b'# '
        header = [comment + line for line in template]
    path.write_bytes(bom + prefix + newline.join([*header, b'', b'']) + b''.join(lines[offset:]))


def main():
    template = Path('.github/license-header.txt').read_bytes()
    template = template.replace(b'{{.Year}}', str(date.today().year).encode()).splitlines()
    for filename in sys.argv[1:]:
        add_header(Path(filename), template)


if __name__ == '__main__':
    main()
