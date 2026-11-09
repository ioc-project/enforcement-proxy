# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Read generated local transport bindings; canonical identities stay in the host."""
import json
import os
import re


def peer(name):
    try:
        bindings = json.loads(os.environ.get("SHADI_PEERS", ""))
        destination = bindings[name]
        if not isinstance(destination, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", destination):
            raise ValueError("invalid transport alias")
        return destination
    except (ValueError, KeyError, TypeError):
        raise RuntimeError("SHADi peer binding unavailable") from None
