#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

set -euo pipefail

expected_version=${1:-}
config=cli/pyproject.toml
last_tag=$(semantic-release -c "$config" version --print-last-released-tag)
last_release=${last_tag#ioc-proxy-cli-v}
if [[ -z "$last_tag" ]]; then
    next_version=$(python -c 'import tomllib; from pathlib import Path; print(tomllib.loads(Path("cli/pyproject.toml").read_text())["tool"]["setuptools_scm"]["fallback_version"])')
elif [[ "$last_tag" == ioc-proxy-cli-v0.9.0 &&
        "$(git rev-parse "$last_tag^{commit}")" == c6cf8afb750107133219561c83a2566b7c19746d &&
        "$(git show -s --format=%P HEAD)" == 0aa02510b9effcf5d5541f663ce0a76706e1510b ]]; then
    # 0.9.0 was published before its main commit was amended. Only the
    # immediate successor of the replacement can bridge this exact split.
    next_version=0.10.0
elif ! git merge-base --is-ancestor "$last_tag^{commit}" HEAD; then
    printf 'The latest CLI version %s was released from a newer or different revision.\n' "$last_release" >&2
    exit 1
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
printf '%s\n' "$next_version"
