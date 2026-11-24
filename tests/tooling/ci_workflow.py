# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Inspect local composite steps through their caller bindings for CI contracts."""
from pathlib import Path
import re
import yaml

ROOT = Path(__file__).resolve().parents[2]


def workflow():
    result = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
    for job in result['jobs'].values():
        expanded = []
        for step in job.get('steps', []):
            action = step.get('uses', '')
            if not action.startswith('./.github/actions/ci/'):
                expanded.append(step)
                continue
            spec = yaml.safe_load((ROOT / action / 'action.yml').read_text())
            bindings = step.get('with', {})
            def resolve(value):
                if isinstance(value, dict):
                    return {k: resolve(v) for k, v in value.items()}
                if isinstance(value, list):
                    return [resolve(v) for v in value]
                if not isinstance(value, str):
                    return value
                for key in spec.get('inputs', {}):
                    selected = bindings.get(key, spec['inputs'][key].get('default', ''))
                    token = 'inputs.' + key
                    if token not in value:
                        continue
                    if selected.startswith('${{ ') and selected.endswith(' }}'):
                        expression = selected[4:-3].strip()
                        if expression.startswith('toJSON(') and expression.endswith(')'):
                            value = value.replace('fromJSON(' + token + ')', expression[7:-1])
                        # Composite inputs are strings even when the caller passes
                        # a boolean expression; preserve that comparison in tests.
                        replacement = ("format('{0}', (" + expression + "))"
                                       if token + " == 'true'" in value else expression)
                        value = value.replace(token, replacement)
                    elif value == '${{ ' + token + ' }}':
                        return selected
                    else:
                        value = value.replace(token, "'" + selected.replace("'", "''") + "'")
                return value
            expanded.extend(resolve(spec['runs']['steps']))
        job['steps'] = expanded
    return result
