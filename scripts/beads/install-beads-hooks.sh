#!/usr/bin/env sh
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Install the repository-owned main-snapshot guards, without Dolt remote hooks.
set -eu
cd "$(git rev-parse --show-toplevel)"
if ! python3 scripts/beads/main_sync.py check; then
    python3 scripts/beads/main_sync.py sync
fi
git config core.hooksPath .beads/hooks
printf '%s\n' 'Installed main-based Beads hooks in .beads/hooks.'
