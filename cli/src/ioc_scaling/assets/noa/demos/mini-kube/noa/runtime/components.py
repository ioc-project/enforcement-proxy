#!/usr/bin/env python3
"""Helm post-renderer: retain only components this installation manages."""
import os
import sys
import yaml
import names

PLATFORM = {'ioc-scale-db', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-plane-ui',
            'oxp-api', 'clickhouse-server', 'neo4j', 'redis', 'rabbitmq', 'otel-collector',
            'event-exporter', 'demo-platform-configs', 'demo-worker-env', 'ioc-scale-db-data',
            'clickhouse-server-data', 'neo4j-data', 'norm', 'embedding', 'mce', 'grouping',
            'hierarchical-grouping', 'analysis', 'decision-block', 'stateful-eval'}


def managed(item, environ=None):
    env = os.environ if environ is None else environ
    name = item.get('metadata', {}).get('name', '')
    if item.get('kind') == 'Deployment':
        name = names.role(name, env)
    if env.get('IOC_SETUP_CE_MODE', 'demo') == 'none' and name == 'ioc-scale-cf-demo-ce':
        return False
    if env.get('IOC_SETUP_PLATFORM_MODE', 'managed') == 'external':
        if name in PLATFORM or name.startswith(('oxp-', 'demo-postgres-init-')):
            return False
    return True


if __name__ == '__main__':
    documents = [item for item in yaml.safe_load_all(sys.stdin) if item and managed(item)]
    print(yaml.safe_dump_all(documents, sort_keys=False))
