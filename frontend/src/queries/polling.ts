/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

// Shared polling helper for React Query hooks.
//
// `pollingInterval()` returns a `refetchInterval` callback that stops polling
// after POLLING_FAILURE_LIMIT consecutive fetch failures, so a dead backend
// doesn't generate an endless stream of failing requests. Hooks derive
// `pollingPaused` from `query.isError && query.fetchStatus === 'idle'`.

export const POLLING_FAILURE_LIMIT = 3;
export const POLLING_RETRY_COUNT = POLLING_FAILURE_LIMIT - 1;

export function pollingInterval(refetchIntervalMs: number) {
  return (q: { state: { fetchFailureCount: number } }) =>
    q.state.fetchFailureCount >= POLLING_FAILURE_LIMIT
      ? false
      : refetchIntervalMs;
}
