#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

set -euo pipefail

expected_version=${1:-}
config=cli/pyproject.toml
read_version() {
    PYTHONPATH=cli/src python -B -c 'from ioc_proxy_cli import __version__; print(__version__)'
}

source_version=$(read_version)
last_release=$(semantic-release -c "$config" version --print-last-released)
if [[ -z "$last_release" ]]; then
    # The renamed distribution starts with its checked-in version.
    next_version=$source_version
else
    next_version=$(semantic-release -c "$config" version --print)
fi

if [[ ! $next_version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    printf 'Could not determine a final CLI release version.\n' >&2
    exit 1
fi
if [[ -n "$expected_version" && "$expected_version" != "$next_version" ]]; then
    printf 'Expected version must match the CLI release version %s.\n' "$next_version" >&2
    exit 1
fi
if [[ "$next_version" == "$last_release" ]]; then
    printf 'No changes warrant a CLI release after %s.\n' "$last_release" >&2
    exit 0
fi
if [[ "$next_version" != "$source_version" ]]; then
    semantic-release -c "$config" version --no-changelog --skip-build \
        --no-commit --no-tag --no-push --no-vcs-release >&2
    test "$(read_version)" = "$next_version"
fi
printf '%s\n' "$next_version"
