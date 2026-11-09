/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test, type Page } from "@playwright/test";

const record = {
  auditRecordId: "record-1",
  recordedAt: "2026-10-09T12:00:00Z",
  traceId: "flow-1",
  spanId: "span-1",
  sourceAgentId: "planner",
  destinationAgentId: "executor",
  protocol: "http",
  route: "/tasks",
  appliedOutcome: "APPLIED_OUTCOME_ALLOWED",
  returnedDisposition: "DISPOSITION_ACTION_ALLOW",
  upstreamInvocation: "UPSTREAM_INVOCATION_STATE_COMPLETED",
};
const summary = {
  traceId: "flow-1",
  recordCount: "1",
  activitySpanCount: "1",
  agentCount: "2",
  sourceAgentIds: ["planner"],
  destinationAgentIds: ["executor"],
  protocols: ["http"],
  firstRecordedAt: record.recordedAt,
  lastRecordedAt: record.recordedAt,
  outcomeCounts: [{ value: "allowed", count: "1" }],
};

const cases = [
  {
    title: "Audit Records",
    path: "/audit-records",
    endpoint: "/v1/audit-records",
    error: "Audit records unavailable",
    refresh: "Refresh audit records",
    json: { records: [record], totalSize: "1" },
    surface: (page: Page) => page.getByRole("table"),
    listing: true,
  },
  {
    title: "Audit Flows",
    path: "/audit-flows",
    endpoint: "/v1/audit-flows",
    error: "Audit flows unavailable",
    refresh: "Refresh audit flows",
    json: { flows: [summary], totalSize: "1" },
    surface: (page: Page) =>
      page.getByRole("link", { name: "Open audit flow flow-1", exact: true }),
    listing: true,
  },
  {
    title: "Audit Record Details",
    path: "/audit-records/record-1",
    endpoint: "/v1/audit-records/record-1",
    error: "Record unavailable",
    refresh: "Refresh audit record",
    json: record,
    surface: (page: Page) =>
      page.getByRole("tab", { name: "Record", exact: true }),
    listing: false,
  },
  {
    title: "Audit Flow Details",
    path: "/audit-flows/flow-1",
    endpoint: "/v1/audit-flows/flow-1/detail",
    error: "Audit flow unavailable",
    refresh: "Refresh audit flow",
    json: { summary, connections: [] },
    surface: (page: Page) => page.getByRole("tab", { name: /^Audit records/ }),
    listing: false,
  },
];

for (const scenario of cases) {
  test(`${scenario.title} replaces all API content on failed refresh and recovers through retry`, async ({
    page,
  }) => {
    await page.addInitScript(() => {
      window.__IOC_ENFORCEMENT_CONFIG__ = {
        apiBaseUrl: "http://127.0.0.1:8082",
      };
    });
    await page.route("**/v1/**", (route) => {
      const path = new URL(route.request().url()).pathname;
      const json =
        path === scenario.endpoint
          ? scenario.json
          : path === "/v1/audit-flows/filters"
            ? { totals: { flowCount: "1", recordCount: "1" } }
            : path === "/v1/audit-flows/flow-1/audit-records" ||
                path === "/v1/audit-records"
              ? { records: [record], totalSize: "1" }
              : {};
      return route.fulfill({ json });
    });
    await page.goto(scenario.path);
    await expect(scenario.surface(page)).toBeVisible();
    await page.route("**/v1/**", (route) =>
      new URL(route.request().url()).pathname === scenario.endpoint
        ? route.fulfill({
            status: 503,
            json: { message: "Controller temporarily unavailable" },
          })
        : route.fallback(),
    );
    await page
      .getByRole("button", { name: scenario.refresh, exact: true })
      .click();
    await expect(
      page.getByRole("heading", { name: scenario.error, exact: true }),
    ).toBeVisible({ timeout: 12000 });
    await expect(scenario.surface(page)).not.toBeVisible();
    await expect(
      page.getByText(/Showing the last successful/),
    ).not.toBeVisible();
    if (scenario.listing)
      await expect(
        page.getByRole("button", { name: scenario.refresh, exact: true }),
      ).not.toBeVisible();
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/v1/**", async (route) => {
      if (new URL(route.request().url()).pathname !== scenario.endpoint)
        return route.fallback();
      await gate;
      return route.fulfill({ json: scenario.json });
    });
    const retry = page.getByRole("button", { name: "Try Again", exact: true });
    try {
      await retry.click();
      await expect(
        page.locator('[data-testid="api-error-state"] button:not([disabled])'),
      ).toHaveCount(0);
      await expect(scenario.surface(page)).not.toBeVisible();
    } finally {
      release();
    }
    await expect(scenario.surface(page)).toBeVisible();
    await expect(
      page.getByRole("heading", { name: scenario.error, exact: true }),
    ).not.toBeVisible();
  });
}
