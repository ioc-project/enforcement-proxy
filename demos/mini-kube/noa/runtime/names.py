# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Stable resource names for the NOA Deployments and Services."""
import re
import importlib.util
from pathlib import Path

_settings = None

SUFFIXES = {'noa': 'api', 'noa-moderator': 'moderator', 'noa-schedule-agent': 'schedule-agent',
            'noa-itinerary-agent': 'itinerary-agent', 'noa-concierge-agent': 'concierge-agent',
            'noa-mcp': 'mcp', 'noa-ui': 'ui', 'operator': 'enforcement-operator',
            'event-exporter': 'event-exporter'}
PLATFORM = {name: 'ioc-' + suffix for name, suffix in {
    'rabbitmq': 'rabbitmq', 'ioc-analytics-api': 'scope-api', 'redis': 'redis', 'neo4j': 'neo4j',
    'clickhouse-server': 'clickhouse', 'otel-collector': 'otel-collector',
    'norm': 'norm', 'ioc-scale-db': 'db', 'ioc-scale-cfn-svc': 'cfn-svc',
    'ioc-scale-cf-mgmt-svc': 'cf-mgmt-svc', 'ioc-scale-cf-mgmt-plane-ui': 'cf-mgmt-plane-ui',
    'ioc-scale-cf-demo-ce': 'cf-demo-ce', 'demo-registry': 'demo-registry'}.items()}
DEFAULT_PREFIX = 'ioc-noa'


def prefix(env=None):
    if env is None:
        global _settings
        if _settings is None:
            spec = importlib.util.spec_from_file_location('noa_names_settings', Path(__file__).with_name('settings.py'))
            _settings = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(_settings)
        env = _settings.environment()
    value = env.get('DEMO_CONTAINER_PREFIX', DEFAULT_PREFIX)
    if not isinstance(value, str) or len(value) > 27 or not re.fullmatch(r'[a-z0-9](?:[a-z0-9-]*[a-z0-9])?', value):
        raise ValueError('DEMO_CONTAINER_PREFIX must be a lowercase DNS label of 1 to 27 characters')
    return value


def deployment(name, env=None):
    if name in PLATFORM:
        return PLATFORM[name]
    return prefix(env) + '-' + SUFFIXES[name] if name in SUFFIXES else name


def service(name):
    return deployment(name, {'DEMO_CONTAINER_PREFIX': DEFAULT_PREFIX})


def role(name, env=None):
    if name in SUFFIXES or name in PLATFORM:
        return name
    fixed = next((key for key, value in PLATFORM.items() if value == name), None)
    if fixed:
        return fixed
    selected = prefix(env) + "-"
    return next((key for key, suffix in SUFFIXES.items() if selected + suffix == name), name)
