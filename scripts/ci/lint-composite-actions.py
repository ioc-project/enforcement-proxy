#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Lint composite bodies as non-executed workflows with declared string inputs."""
import argparse
from pathlib import Path
import subprocess
import yaml

ROOT = Path(__file__).resolve().parents[2]


def validation_workflow():
    env = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text()).get('env', {})
    inputs, jobs = {}, {}
    for path in sorted((ROOT / '.github/actions/ci').glob('*/action.yml')):
        action = yaml.safe_load(path.read_text())
        assert action['runs']['using'] == 'composite'
        for name in action.get('inputs', {}):
            inputs[name] = {'type': 'string', 'required': False}
        steps = action['runs']['steps']
        assert all(step.get('shell') == 'bash' for step in steps if 'run' in step)
        jobs[path.parent.name] = {'runs-on': 'ubuntu-latest', 'steps': steps}
    assert jobs, 'No CI composite actions were found'
    return {'name': 'Composite validation only', 'on': {'workflow_dispatch': {'inputs': inputs}}, 'env': env, 'jobs': jobs}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--actionlint', default='actionlint')
    args = parser.parse_args()
    result = subprocess.run([args.actionlint, '-shellcheck=', '-'], cwd=ROOT,
                            input=yaml.safe_dump(validation_workflow(), sort_keys=False), text=True)
    raise SystemExit(result.returncode)


if __name__ == '__main__':
    main()
