# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Read dotenv quoting/comments as data, without interpolation or shell execution."""
import argparse
from pathlib import Path
import re
import sys

_ASSIGNMENT = re.compile(r'^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*[=:](.*)$')
_ESCAPES = {'n': '\n', 'r': '\r', 't': '\t', '\\': '\\', '"': '"'}


def load(paths):
    result = {}
    for path in paths:
        path = Path(path)
        if not path.is_file():
            continue
        lines = path.read_text().splitlines()
        index = 0
        while index < len(lines):
            line_number = index + 1
            match = _ASSIGNMENT.match(lines[index].strip())
            index += 1
            if not match:
                continue
            key, raw = match.groups()
            value = raw.lstrip()
            if not value.startswith(('"', "'")):
                result[key] = re.split(r'\s+#', raw, maxsplit=1)[0].strip()
                continue
            quote, cursor, chars = value[0], 1, []
            while True:
                if cursor == len(value):
                    if index == len(lines):
                        raise ValueError(f'{path}:{line_number}: unterminated quoted value for {key}')
                    chars.append('\n')
                    value, cursor = lines[index], 0
                    index += 1
                    continue
                char = value[cursor]
                cursor += 1
                if char == quote:
                    tail = value[cursor:].strip()
                    if tail and not tail.startswith('#'):
                        raise ValueError(f'{path}:{line_number}: unexpected text after quoted value for {key}')
                    break
                if char == '\\' and cursor < len(value):
                    following = value[cursor]
                    if following == quote or quote == '"' and following in _ESCAPES:
                        chars.append(_ESCAPES.get(following, following))
                        cursor += 1
                        continue
                chars.append(char)
            result[key] = ''.join(chars)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--key', required=True)
    parser.add_argument('files', nargs='*')
    args = parser.parse_args()
    try:
        sys.stdout.write(load(args.files).get(args.key, ''))
    except (OSError, ValueError) as error:
        parser.exit(2, str(error) + '\n')


if __name__ == '__main__':
    main()
