# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Physical demo names, independent from logical Service DNS aliases."""
PREFIX = "ioc-scale-demo-example-mas"
ROLES = ("coordinator", "worker", "mcp")
PLATFORM = {
    "rabbitmq": "rabbitmq",
    "oxp-api": "api",
    "redis": "redis",
    "neo4j": "neo4j",
    "clickhouse-server": "clickhouse",
    "otel-collector": "otel-collector",
    **{
        name: name
        for name in (
            "norm",
            "embedding",
            "mce",
            "grouping",
            "hierarchical-grouping",
            "analysis",
            "decision-block",
            "stateful-eval",
        )
    },
}


def deployment(name):
    if name in ROLES or name == "event-exporter":
        return PREFIX + "-" + name
    if name == "operator":
        return PREFIX + "-enforcement-operator"
    if name in PLATFORM:
        return "ioc-scale-oxp-" + PLATFORM[name]
    return name
