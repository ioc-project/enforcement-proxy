# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Generate documentation from maintained README sections and the CLI parser."""
from pathlib import Path
import re
import sys
ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'src'))

GROUPS = {
    'import-baseline': ('Imported runtime baseline',),
    'installation': ('Install and start',),
    'noa': ('Ready NOA setup',),
    'application-profiles': ('Ready profiles for another MAS',),
    'configuration': ('Installation choices',),
    'identities': ('Existing MAS', 'Register a MAS'),
    'infrastructure': ('Docker Compose proxy', 'Kubernetes and Minikube'),
    'platform-and-ce': ('Optional CF and OXP', 'Optional Cognition Engine'),
    'lifecycle': ('Inspection and retirement',),
    'python-api': ('Python API and JSON',),
    'releases': ('Development and provenance', 'Documentation development'),
}

def generate():
    def write(name, content):
        path = ROOT / "docs" / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
    text = (ROOT / 'README.md').read_text()
    sections = dict(re.findall(r'^## ([^\n]+)\n(.*?)(?=^## |\Z)', text, re.M | re.S))
    for slug, titles in GROUPS.items():
        chunks = []
        for title in titles:
            if title not in sections:
                raise ValueError(f'Missing maintained README section: {title}')
            body = sections[title]
            body = re.sub(r'\]\((examples/[^)]+|src/[^)]+)\)', r'](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/\1)', body)
            chunks.append(('## ' if chunks else '# ') + title + '\n' + body)
        write(f'guide/{slug}.md', '\n'.join(chunks))
    from ioc_scaling.cli import parser
    cli = parser()
    commands = next(action for action in cli._actions if hasattr(action, 'choices') and isinstance(action.choices, dict))
    page = '# CLI reference\n\nGenerated from the command parser in this revision. Commands vary by application profile; see the supported flows in the guides.\n\n```text\n' + cli.format_help() + '```\n'
    for name, command in commands.choices.items():
        page += f'\n## {name}\n\n```text\n{command.format_help()}```\n'
    write('reference/cli.md', page)


if __name__ == "__main__":
    generate()
