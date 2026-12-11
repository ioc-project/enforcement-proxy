# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

class SetupError(Exception):
    """A public, sanitized diagnostic."""

    def __init__(self, message, code='invalid_config'):
        super().__init__(message)
        self.code = code
