#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Render demo CE inputs from complete owner IDs without consulting CFN."""
import argparse
import importlib.util
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'demos/docker-compose/noa'
sys.path.insert(0, str(DEMO / 'verification'))
from deployment_identity import load_deployment_identity


def attach(adapter, identity, project, output):
    expected = load_deployment_identity(adapter, identity, project=project)
    spec = importlib.util.spec_from_file_location('noa_provision', DEMO / 'bootstrap/provision.py')
    provision = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(provision)
    aliases = ('noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent', 'noa-mcp', 'noa-llm')
    aliases += ('noa-caller', 'noa-planner')
    mapping = {alias: expected.route(alias, alias)[0] for alias in aliases}
    configuration = provision.render_demo_ce(json.loads((DEMO / 'config/config.json').read_text()), mapping, adapter)
    output = Path(output)
    if (output / provision.RECEIPT_NAME).exists():
        raise ValueError('External attachment cannot overwrite owned provisioning artifacts')
    output.mkdir(parents=True, exist_ok=True)
    provision._atomic_write(output / 'ce-config.json', provision._json_bytes(configuration))
    provision._atomic_write(output / 'mas-id', (expected.mas_id + '\n').encode())


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--adapter', choices=('envoy', 'shadi', 'openshell'), required=True)
    for key in ('identity', 'project', 'output'):
        parser.add_argument('--' + key, required=True)
    try:
        attach(**vars(parser.parse_args()))
    except (OSError, ValueError) as error:
        parser.exit(2, str(error) + '\n')
