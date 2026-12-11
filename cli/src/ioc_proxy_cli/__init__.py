# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Installation helpers for the IoC Enforcement Proxy."""

try:
    from ._version import __version__
except ModuleNotFoundError:
    __version__ = '0.1.0'
# Contract 2 includes scoped dependency stages and conditional owner lifecycle.
LIFECYCLE_CONTRACT_VERSION = 2


def __getattr__(name):
    if name == 'Setup':
        from .api import Setup
        return Setup
    raise AttributeError(name)
