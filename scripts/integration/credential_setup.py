# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run root-only credential setup for disposable integration tests."""
import runpy
import os
import sys


def setup_credentials(script, credentials, uid, gid):
    try:
        runpy.run_path(str(script), run_name="__main__")
    finally:
        # Linux bind mounts retain root-created directory ownership. Return only
        # directories to the runner so TemporaryDirectory can unlink their files.
        # Keep private files owned by the runtime UID, with their original modes.
        for directory, _, _ in os.walk(credentials, followlinks=False):
            os.chown(directory, uid, gid, follow_symlinks=False)


if __name__ == "__main__":
    setup_credentials(sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4]))
