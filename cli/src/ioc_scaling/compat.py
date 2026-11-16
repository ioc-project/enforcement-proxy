# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Import-only bridge for existing demo tooling during the package transition."""
from .resources import ASSETS


def export(namespace, relative_path):
    """Run the package implementation with the caller's native application paths.

    Old test/import locations remain stable; their files contain no setup logic.
    CLI execution uses the isolated installed view instead of these bridges.
    """
    source = ASSETS / 'noa' / relative_path
    exec(compile(source.read_text(), namespace['__file__'], 'exec'), namespace)


def source(relative_path):
    return ASSETS / 'noa' / relative_path
