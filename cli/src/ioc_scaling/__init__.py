# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""IoC Scaling installation helpers."""

__version__ = '0.1.0'


def __getattr__(name):
    if name == 'Setup':
        from .api import Setup
        return Setup
    raise AttributeError(name)
