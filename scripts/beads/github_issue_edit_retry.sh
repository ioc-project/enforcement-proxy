#!/usr/bin/env bash
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Label edits are idempotent. Do not use this retry loop for issue/comment
# creation: a timed-out write may already have succeeded on GitHub.
#
# gh reports a transient server error in two shapes: "HTTP 504: ..." (GraphQL)
# and "non-200 OK status code: 502 Bad Gateway ..." (REST update). Both retry.
github_issue_edit_with_retry() (
  local attempt status errors
  errors=$(mktemp)
  trap 'rm -f "$errors"' EXIT
  for attempt in 1 2 3 4; do
    if gh issue edit "$@" 2>"$errors"; then
      cat "$errors" >&2
      return 0
    else
      status=$?
    fi
    cat "$errors" >&2
    if [ "$attempt" -eq 4 ] || ! grep -Eq 'HTTP 5[0-9]{2}:|non-200 OK status code: 5[0-9]{2}' "$errors"; then
      return "$status"
    fi
    echo "GitHub label edit failed temporarily; retrying (attempt $((attempt + 1))/4)." >&2
    sleep "$((attempt * 5))"
  done
)
