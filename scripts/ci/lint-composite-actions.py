#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Validate composite metadata, then lint expressions in synthetic workflow jobs."""
import argparse
from pathlib import Path
import subprocess
import yaml

ROOT = Path(__file__).resolve().parents[2]


# GitHub runner composite-step schema (run-step / uses-step):
# https://github.com/actions/runner/blob/v2.338.2/src/Runner.Worker/action_yaml.json
# Workflow steps accept extra keys such as timeout-minutes, so validate the
# original composite metadata before adapting its steps into workflow jobs.
COMMON_STEP_KEYS = {'name', 'id', 'if', 'env', 'continue-on-error'}
RUN_STEP_KEYS = COMMON_STEP_KEYS | {'run', 'shell', 'working-directory'}
USES_STEP_KEYS = COMMON_STEP_KEYS | {'uses', 'with'}


def validate_composite(path, action):
    runs = action.get('runs', {})
    if runs.get('using') != 'composite':
        raise ValueError(f'{path}: expected a composite action')
    steps = runs.get('steps')
    if not isinstance(steps, list) or not steps:
        raise ValueError(f'{path}: composite action requires steps')
    for index, step in enumerate(steps, start=1):
        location = f'{path}: step {index}'
        if not isinstance(step, dict) or ('run' in step) == ('uses' in step):
            raise ValueError(f'{location}: require exactly one of run or uses')
        allowed = RUN_STEP_KEYS if 'run' in step else USES_STEP_KEYS
        unsupported = set(step) - allowed
        if unsupported:
            raise ValueError(f'{location}: unsupported composite fields: {", ".join(sorted(unsupported))}')
        if 'run' in step and not step.get('shell'):
            raise ValueError(f'{location}: composite run steps require shell')


def validation_workflow():
    env = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text()).get('env', {})
    inputs, jobs = {}, {}
    for path in sorted((ROOT / '.github/actions/ci').glob('*/action.yml')):
        action = yaml.safe_load(path.read_text())
        validate_composite(path, action)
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
