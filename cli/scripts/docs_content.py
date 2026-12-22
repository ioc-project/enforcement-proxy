# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Generate documentation from maintained README sections and the CLI parser."""
from pathlib import Path
import re
import sys
ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'src'))

GROUPS = {
    'installation': ('Install and start',),
    'python-quickstart': ('Quickstart for an existing Python application',),
    'openshell': ('OpenShell with one YAML',),
    'python-examples': ('Python examples',),
    'python-advanced': ('Advanced Python onboarding',),
    'mas-setup': ('Configure your MAS', 'Declarative selection files', 'Check application compatibility', 'Track live qualification separately'),
    'configuration': ('Installation choices',),
    'identities': ('Existing MAS', 'Register a MAS'),
    'infrastructure': ('Docker Compose proxy', 'Kubernetes and Minikube'),
    'platform-and-ce': ('External CF and SCOPE', 'Optional Cognition Engine'),
    'lifecycle': ('Inspection and retirement', 'Application-owned setup sequencing'),
    'python-api': ('Python API and JSON',),
    'development': ('Development and provenance', 'Documentation development'),
}

def generate():
    def write(name, content):
        path = ROOT / "docs" / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
    # These directories contain generated output only. Remove retired pages so
    # strict builds cannot retain orphaned guides from an older navigation.
    for directory, expected in (
        ('guide', {slug + '.md' for slug in GROUPS}),
        ('reference', {'cli.md'}),
    ):
        for path in (ROOT / 'docs' / directory).glob('*.md'):
            if path.name not in expected:
                path.unlink()
    text = (ROOT / 'README.md').read_text()
    sections = dict(re.findall(r'^## ([^\n]+)\n(.*?)(?=^## |\Z)', text, re.M | re.S))
    # Links within the single README can cross pages in the generated site.
    anchors = {}
    for slug, titles in GROUPS.items():
        for title in titles:
            for heading in [title, *re.findall(r'^### (.+)$', sections.get(title, ''), re.M)]:
                anchor = re.sub(r'[^\w -]', '', heading.lower()).replace(' ', '-')
                anchors[anchor] = slug
    for slug, titles in GROUPS.items():
        chunks = []
        for title in titles:
            if title not in sections:
                raise ValueError(f'Missing maintained README section: {title}')
            body = sections[title]
            for anchor, target in anchors.items():
                if target != slug:
                    body = body.replace(f'](#{anchor})', f']({target}.md#{anchor})')
            body = re.sub(r'\]\((examples/[^)]+|src/[^)]+)\)', r'](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/\1)', body)
            body = re.sub(r'\]\(\.\./(docs/[^)]+)\)',
                          r'](https://github.com/ioc-project/enforcement-proxy/blob/main/\1)', body)
            chunks.append(('## ' if chunks else '# ') + title + '\n' + body)
        write(f'guide/{slug}.md', '\n'.join(chunks))
    from ioc_proxy_cli.cli import parser
    cli = parser()
    commands = next(action for action in cli._actions if hasattr(action, 'choices') and isinstance(action.choices, dict))
    page = '# CLI reference\n\nGenerated from the command parser in this revision. Supply native MAS deployment and identity inputs; see the guides for prerequisites.\n\n```text\n' + cli.format_help() + '```\n'
    for name, command in commands.choices.items():
        page += f'\n## {name}\n\n```text\n{command.format_help()}```\n'
    write('reference/cli.md', page)


if __name__ == "__main__":
    generate()
