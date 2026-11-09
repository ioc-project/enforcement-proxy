/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

const record = {
  auditRecordId: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48",
  recordedAt: "2026-10-01T10:00:00Z",
  traceId: "trace-123",
  spanId: "0123456789abcdef",
  masId: "mas-1",
  sourceAgentId: "planner",
  destinationAgentId: "executor",
  protocol: "A2A",
  route: "/tasks",
  itemKind: "message",
  operatingModel: "white-box",
  returnedDisposition: "DISPOSITION_ACTION_BLOCK",
  appliedOutcome: "APPLIED_OUTCOME_BLOCKED",
  upstreamInvocation: "UPSTREAM_INVOCATION_STATE_NOT_CALLED",
  submittedForm: {
    contentType: "text/plain",
    body: "cmVkYWN0ZWQ=",
    redacted: true,
    truncated: false,
    originalBodyBytes: "22",
  },
  modifiedForm: {
    contentType: "application/octet-stream",
    body: "/wA=",
    originalBodyBytes: "2",
  },
  injectedForms: [
    {
      contentType: "text/plain",
      body: "aW5qZWN0ZWQ=",
      fabricOriginId: "fabric-1",
      fabricOriginAttestation: "signed-assertion",
    },
  ],
  extra: { "ioc.transport": "a2a" },
};

let bffRequestUrls: string[] = [];

test.beforeEach(async ({ page }) => {
  bffRequestUrls = [];
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = {
      apiBaseUrl: "http://127.0.0.1:8082",
    };
  });
  await page.route("**/v1/**", async (route) => {
    const url = new URL(route.request().url());
    bffRequestUrls.push(url.toString());
    const json = (body: unknown) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(body),
      });
    if (url.pathname === "/v1/metrics") {
      return json({
        window: url.searchParams.get("window") || "24h",
        generatedAt: "2026-10-01T12:00:00Z",
        observedRecords: url.searchParams.get("window") === "24h" ? "3" : "12",
        outcomes: [
          { value: "allowed", count: "2" },
          { value: "blocked", count: "1" },
        ],
        dispositions: [
          { value: "allow", count: "2" },
          { value: "block", count: "1" },
        ],
        upstreamInvocations: [
          { value: "completed", count: "2" },
          { value: "not_called", count: "1" },
        ],
        timeline: [
          { start: "2026-10-01T10:00:00Z", count: "1" },
          { start: "2026-10-01T11:00:00Z", count: "2" },
        ],
      });
    }
    if (url.pathname === "/v1/audit-records/filters") {
      return json({
        sourceAgents: [{ value: "planner", count: "1" }],
        destinationAgents: [{ value: "executor", count: "1" }],
        dispositions: [{ value: "block", count: "1" }],
        outcomes: [{ value: "blocked", count: "1" }],
      });
    }
    if (url.pathname === "/v1/audit-records") {
      const matches =
        !url.searchParams.get("sourceAgentId") ||
        url.searchParams.get("sourceAgentId") === "planner";
      return json({
        records: matches ? [record] : [],
        totalSize: matches ? "1" : "0",
      });
    }
    if (url.pathname === "/v1/audit-records/" + record.auditRecordId)
      return json(record);
    return route.fulfill({
      status: 404,
      contentType: "application/json",
      body: '{"message":"not found"}',
    });
  });
});

test("dashboard calls the BFF directly without a frontend proxy", async ({
  page,
}) => {
  await page.goto("/");
  await expect(
    page.getByRole("link", { name: "IoC Enforcement Proxy home" }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await expect(page.getByText("Enforcement evidence")).not.toBeVisible();
  await expect(page.getByText("Observed records")).toBeVisible();
  await expect(page.getByText("3", { exact: true }).first()).toBeVisible();
  for (const label of [
    "Last hour",
    "Last 12 hours",
    "Last 24 hours",
    "Last 3 days",
    "Last 7 days",
  ]) {
    await expect(page.getByRole("tab", { name: label })).toBeVisible();
  }
  expect(bffRequestUrls).toContain(
    "http://127.0.0.1:8082/v1/metrics?window=24h",
  );
  await page.getByRole("tab", { name: "Last 3 days" }).click();
  await expect(page.getByText("12", { exact: true }).first()).toBeVisible();
  await expect(page.getByRole("tab", { name: "Last 3 days" })).toHaveAttribute(
    "data-state",
    "active",
  );
  expect(bffRequestUrls).toContain(
    "http://127.0.0.1:8082/v1/metrics?window=3d",
  );
});

test("dashboard donut shows the outcome total and percentage breakdown", async ({
  page,
}) => {
  await page.goto("/");
  const outcomes = page
    .locator('[data-slot="card"]')
    .filter({ hasText: "Applied outcomes" });
  await expect(outcomes.getByLabel("3 total records")).toHaveText("3");
  await expect(
    outcomes.getByText("2 records · 67%", { exact: true }),
  ).toBeVisible();
  await expect(
    outcomes.getByText("1 record · 33%", { exact: true }),
  ).toBeVisible();
  await expect(outcomes.locator(".recharts-pie-sector path")).toHaveCount(2);
  for (const segment of await outcomes
    .locator(".recharts-pie-sector path")
    .all()) {
    await expect(segment).toHaveAttribute("stroke", "none");
  }
});

test("dashboard empty period replaces both charts with an empty state", async ({
  page,
}) => {
  await page.route("**/v1/metrics?*", (route) =>
    route.fulfill({
      json: {
        window: "24h",
        generatedAt: "2026-10-01T12:00:00Z",
        observedRecords: "0",
        outcomes: [],
        dispositions: [],
        upstreamInvocations: [],
        protocols: [],
        timeline: [{ start: "2026-10-01T11:00:00Z", count: "0" }],
      },
    }),
  );
  await page.goto("/");
  const volume = page
    .locator('[data-slot="card"]')
    .filter({ hasText: "Record volume" });
  await expect(volume.getByText("No records in this period")).toBeVisible();
  await expect(volume.locator(".recharts-wrapper")).toHaveCount(0);
  await expect(
    page.getByText("No records in this period", { exact: true }),
  ).toHaveCount(2);
});

test("dashboard period change hides stale figures until the new response arrives", async ({
  page,
}) => {
  let releaseResponse!: () => void;
  const responseGate = new Promise<void>((resolve) => {
    releaseResponse = resolve;
  });
  await page.route("**/v1/metrics?window=12h", async (route) => {
    await responseGate;
    await route.fulfill({
      json: {
        window: "12h",
        generatedAt: "2026-10-01T12:00:00Z",
        observedRecords: "8",
        outcomes: [{ value: "allowed", count: "8" }],
        dispositions: [],
        upstreamInvocations: [],
        protocols: [],
        timeline: [{ start: "2026-10-01T11:00:00Z", count: "8" }],
      },
    });
  });
  await page.goto("/");
  await expect(
    page.getByText("Persisted in the last 24h", { exact: true }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Last 12 hours" }).click();
  try {
    await expect(page.getByRole("status")).toHaveText("Loading metrics");
    await expect(
      page.getByText("Persisted in the last 12h", { exact: true }),
    ).not.toBeVisible();
    await expect(page.getByText("3", { exact: true })).toHaveCount(0);
  } finally {
    releaseResponse();
  }
  await expect(
    page.getByText("Persisted in the last 12h", { exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("8 total records")).toHaveText("8");
  await expect(page.getByRole("status")).not.toBeVisible();
});

test("audit DataTable retains its columns inside the flow page template", async ({
  page,
}) => {
  await page.goto("/audit-records");
  await expect(
    page.locator("tbody").getByText("planner", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("table")).toBeVisible();
  await expect(page.locator('[data-slot="card"]')).toHaveCount(1);
  const search = await page
    .getByRole("textbox", { name: "Search audit records" })
    .boundingBox();
  const table = await page
    .locator('[data-slot="table-container"]')
    .boundingBox();
  const footer = await page.getByText("Rows per page").boundingBox();
  expect(search).not.toBeNull();
  expect(table).not.toBeNull();
  expect(footer).not.toBeNull();
  expect(Math.abs(table!.x - search!.x)).toBeLessThanOrEqual(2);
  expect(Math.abs(footer!.x - search!.x)).toBeLessThanOrEqual(2);
  expect(table!.y - (search!.y + search!.height)).toBeGreaterThanOrEqual(16);
  const row = await page.locator("tbody tr").first().boundingBox();
  expect(row!.height).toBeGreaterThanOrEqual(44);
  for (const cell of await page.locator("th, tbody td").all()) {
    await expect(cell).toHaveCSS("text-align", "center");
  }
  await expect(page.getByRole("columnheader")).toHaveText([
    "Recorded",
    "Source → destination",
    "Protocol / route",
    "Observation",
    "CF disposition",
    "Outcome",
  ]);
  await expect(
    page.getByText("1 audit records", { exact: true }),
  ).toBeVisible();
  await expect(
    page
      .locator('[data-slot="card-header"]')
      .getByRole("button", { name: "Refresh audit records" }),
  ).toBeVisible();

  expect(bffRequestUrls).toEqual(
    expect.arrayContaining([
      "http://127.0.0.1:8082/v1/audit-records/filters",
      "http://127.0.0.1:8082/v1/audit-records?pageSize=10",
    ]),
  );
  for (const requestUrl of bffRequestUrls) {
    expect(new URL(requestUrl).origin).toBe("http://127.0.0.1:8082");
  }
});

test("audit badges distinguish returned disposition from applied outcome with coherent colors", async ({
  page,
}) => {
  await page.route("**/v1/audit-records?*", (route) =>
    route.fulfill({
      json: {
        records: [
          record,
          {
            ...record,
            auditRecordId: "allowed-record",
            returnedDisposition: "DISPOSITION_ACTION_ALLOW",
            appliedOutcome: "APPLIED_OUTCOME_ALLOWED",
          },
          {
            ...record,
            auditRecordId: "degraded-record",
            returnedDisposition: "DISPOSITION_ACTION_ALLOW",
            appliedOutcome: "APPLIED_OUTCOME_DEGRADED",
          },
          {
            ...record,
            auditRecordId: "unsupported-record",
            returnedDisposition: "DISPOSITION_ACTION_MODIFY",
            appliedOutcome: "APPLIED_OUTCOME_UNSUPPORTED",
          },
          {
            ...record,
            auditRecordId: "unspecified-record",
            returnedDisposition: "DISPOSITION_ACTION_UNSPECIFIED",
            appliedOutcome: "APPLIED_OUTCOME_UNSPECIFIED",
          },
        ],
        totalSize: "5",
      },
    }),
  );
  await page.goto("/audit-records");
  const rows = page.locator("tbody tr");
  await expect(rows).toHaveCount(5);
  const disposition = (index: number) => rows.nth(index).locator("td").nth(4);
  const outcome = (index: number) => rows.nth(index).locator("td").nth(5);
  await expect(disposition(0)).toHaveText("Block");
  await expect(outcome(0)).toHaveText("Blocked");
  await expect(disposition(1)).toHaveText("Allow");
  await expect(outcome(1)).toHaveText("Allowed");
  await expect(disposition(2)).toHaveText("Allow");
  await expect(outcome(2)).toHaveText("Degraded");
  await expect(disposition(3)).toHaveText("Modify");
  await expect(outcome(3)).toHaveText("Unsupported");
  await expect(disposition(4)).toHaveText("Unspecified");
  await expect(outcome(4)).toHaveText("Unspecified");
  for (const index of [0, 1]) {
    const color = await outcome(index)
      .locator('[data-slot="badge"]')
      .evaluate((badge) => getComputedStyle(badge).color);
    await expect(disposition(index).locator('[data-slot="badge"]')).toHaveCSS(
      "color",
      color,
    );
  }
  const allowedColor = await outcome(1)
    .locator('[data-slot="badge"]')
    .evaluate((badge) => getComputedStyle(badge).color);
  await expect(outcome(2).locator('[data-slot="badge"]')).not.toHaveCSS(
    "color",
    allowedColor,
  );
});

test("audit empty states distinguish no persisted records from a filtered result", async ({
  page,
}) => {
  await page.route("**/v1/audit-records?*", (route) =>
    route.fulfill({ json: { records: [], totalSize: "0" } }),
  );
  await page.goto("/audit-records");
  await expect(
    page.getByText("No audit records yet", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("No audit records match these filters."),
  ).not.toBeVisible();
  await page.goto("/audit-records?source=missing-agent");
  await expect(
    page.getByText("No audit records match these filters."),
  ).toBeVisible();
  await expect(
    page.getByText("Try adjusting the search or filters."),
  ).toBeVisible();
  await expect(
    page.getByText("No audit records yet", { exact: true }),
  ).not.toBeVisible();
  await page.goto("/audit-records?search=missing-record");
  await expect(
    page.getByText("No audit records match these filters."),
  ).toBeVisible();
});

test("audit global search applies after a short debounce", async ({ page }) => {
  await page.goto("/audit-records");

  await page
    .getByRole("textbox", { name: "Search audit records" })
    .fill("executor");

  await expect
    .poll(() =>
      bffRequestUrls.includes(
        "http://127.0.0.1:8082/v1/audit-records?pageSize=10&search=executor",
      ),
    )
    .toBe(true);
});

test("audit secondary filters open in a sheet", async ({ page }) => {
  await page.goto("/audit-records");

  await page.getByRole("button", { name: "Other filters" }).click();

  await expect(
    page.getByRole("heading", { name: "Other filters" }),
  ).toBeVisible();
  await expect(
    page.getByRole("combobox", { name: "Source agent" }),
  ).toBeVisible();
  await expect(
    page.getByRole("combobox", { name: "Destination agent" }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Clear filters" }),
  ).toBeDisabled();
});

test("audit table page size is configurable from the footer", async ({
  page,
}) => {
  await page.goto("/audit-records");

  await expect(page.getByText("Rows per page")).toBeVisible();
  await page.getByRole("combobox", { name: "Rows per page" }).click();
  await page.getByRole("option", { name: "50", exact: true }).click();
  await expect
    .poll(() =>
      bffRequestUrls.includes(
        "http://127.0.0.1:8082/v1/audit-records?pageSize=50",
      ),
    )
    .toBe(true);
});

test("audit refresh shows the dashboard-style tooltip and success toast", async ({
  page,
}) => {
  await page.goto("/audit-records");

  const refresh = page.getByRole("button", { name: "Refresh audit records" });
  await refresh.hover();
  await expect(
    page
      .locator('[data-slot="tooltip-content"]:visible > p')
      .filter({ hasText: "Refresh" }),
  ).toBeVisible();

  await refresh.click();
  await expect(page.getByText("Audit records refreshed")).toBeVisible();
});

test("audit recorded time shows the full date on hover", async ({ page }) => {
  await page.goto("/audit-records");

  await page.locator("tbody tr").first().locator("td").first().hover();
  await expect(
    page
      .locator('[data-slot="tooltip-content"]:visible > p')
      .filter({ hasText: "1 October 2026" }),
  ).toBeVisible();
});

test("audit DataTable opens complete record detail", async ({ page }) => {
  await page.goto("/audit-records");
  await expect(
    page.getByRole("heading", { name: "Audit records" }),
  ).toBeVisible();
  await expect(page.getByText("Mediated items")).not.toBeVisible();
  await expect(
    page.locator("tbody").getByText("planner", { exact: true }),
  ).toBeVisible();
  await page.locator("tbody tr").getByText("planner", { exact: true }).click();
  await expect(page).toHaveURL(
    new RegExp("/audit-records/" + record.auditRecordId),
  );
  await expect(
    page
      .getByRole("navigation", { name: "Breadcrumb" })
      .getByText("Details", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("tab", { name: "Captures" })).toBeVisible();
  await page.getByRole("tab", { name: "Captures" }).click();
  await expect(
    page.getByText("Blocked: no message was forwarded upstream."),
  ).toBeVisible();
  await expect(page.getByText("redacted", { exact: true })).toBeVisible();
  await expect(page.getByText("/wA=")).toBeVisible();
  await expect(page.getByText("fabric-1")).toBeVisible();
  await page.getByRole("tab", { name: "Metadata" }).click();
  await expect(page.getByText("ioc.transport")).toBeVisible();
});

test("unknown route shows the 404 page", async ({ page }) => {
  await page.goto("/does-not-exist");
  await expect(
    page.getByRole("heading", { name: "Route not found", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("navigation", { name: "Recovery pages" })
    .getByRole("link", { name: /^Dashboard/ })
    .click();
  await expect(page).toHaveURL(/\/\/?$/);
});

test("rapid activity filter edits preserve both fields", async ({ page }) => {
  await page.goto("/audit-records");
  await page.getByRole("button", { name: "Other filters" }).click();
  await page.evaluate(
    ({ traceId, spanId }) => {
      const setter = Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )!.set!;
      for (const [label, value] of [
        ["Trace ID", traceId],
        ["Activity span ID", spanId],
      ]) {
        const input = document.querySelector<HTMLInputElement>(
          `input[aria-label="${label}"]`,
        )!;
        setter.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      }
    },
    { traceId: record.traceId, spanId: record.spanId },
  );
  await expect(
    page.getByRole("textbox", { name: "Trace ID", exact: true }),
  ).toHaveValue(record.traceId);
  await expect(
    page.getByRole("textbox", { name: "Activity span ID", exact: true }),
  ).toHaveValue(record.spanId);
  await expect
    .poll(() =>
      bffRequestUrls.some((raw) => {
        const url = new URL(raw);
        return (
          url.searchParams.get("traceId") === record.traceId &&
          url.searchParams.get("spanId") === record.spanId
        );
      }),
    )
    .toBe(true);
});

test("activity filters reach the BFF and the detail displays the span", async ({
  page,
}) => {
  await page.goto("/audit-records");
  await page.getByRole("button", { name: "Other filters" }).click();
  await page
    .getByRole("textbox", { name: "Trace ID", exact: true })
    .fill(record.traceId);
  await page
    .getByRole("textbox", { name: "Activity span ID", exact: true })
    .fill(record.spanId);
  await expect
    .poll(() =>
      bffRequestUrls.some((raw) => {
        const url = new URL(raw);
        return (
          url.pathname === "/v1/audit-records" &&
          url.searchParams.get("traceId") === record.traceId &&
          url.searchParams.get("spanId") === record.spanId
        );
      }),
    )
    .toBe(true);
  await page.goto("/audit-records/" + record.auditRecordId);
  await expect(
    page.getByText("Activity span ID", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(record.spanId, { exact: true })).toBeVisible();
});

test("historical audit records show an unavailable activity span", async ({
  page,
}) => {
  await page.route("**/v1/audit-records/" + record.auditRecordId, (route) =>
    route.fulfill({ json: { ...record, spanId: undefined } }),
  );
  await page.goto("/audit-records/" + record.auditRecordId);
  await expect(
    page.getByText("Activity span ID", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Not available", { exact: true })).toBeVisible();
});

test("sender authorization and replies have distinct evidence and navigation", async ({
  page,
}) => {
  const authorization = {
    evaluationId: "eval-123",
    messageId: "message-123",
    sendTraceId: "0123456789abcdef0123456789abcdef",
    sendSpanId: "fedcba9876543210",
    latencyMs: "15",
  };
  const auth = {
    ...record,
    authorization,
    returnedDisposition: "DISPOSITION_ACTION_ALLOW",
    appliedOutcome: "APPLIED_OUTCOME_UNSPECIFIED",
    upstreamInvocation: "UPSTREAM_INVOCATION_STATE_UNSPECIFIED",
    submittedForm: {},
    modifiedForm: undefined,
    injectedForms: undefined,
  };
  const replyId = "d013e2dc-68ce-48ce-b85a-a23e91ac7e48";
  const reply = {
    ...auth,
    auditRecordId: replyId,
    authorization: undefined,
    returnedDisposition: "DISPOSITION_ACTION_UNSPECIFIED",
    responseObservation: {
      authorizationRecordId: record.auditRecordId,
      authorization,
      latencyMs: "123",
      responseForm: {
        contentType: "text/plain",
        body: "cmVwbHk=",
        originalBodyBytes: "5",
      },
    },
  };
  await page.route(/\/v1\/audit-records/, (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith("/" + record.auditRecordId))
      return route.fulfill({ json: auth });
    if (url.pathname.endsWith("/" + replyId))
      return route.fulfill({ json: reply });
    if (url.pathname === "/v1/audit-records") {
      expect(url.searchParams.get("authorizationRecordId")).toBe(
        record.auditRecordId,
      );
      return route.fulfill({ json: { records: [reply], totalSize: "1" } });
    }
    return route.fallback();
  });
  await page.goto("/audit-records/" + record.auditRecordId);
  await expect(
    page.getByRole("heading", { name: "Sender authorization", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Execution not observed").first()).toBeVisible();
  await expect(
    page.getByText(authorization.sendSpanId, { exact: true }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Captures" }).click();
  await expect(
    page.getByText("Metadata-only authorization. No request content retained."),
  ).toBeVisible();
  await expect(
    page.getByText("Observed capture", { exact: true }),
  ).not.toBeVisible();
  await page.screenshot({
    path: "test-results/sender-authorization-desktop.png",
    fullPage: true,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: "test-results/sender-authorization-mobile.png",
    fullPage: true,
  });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.getByRole("link", { name: "View linked replies" }).click();
  await expect(page.getByText("Sender reply", { exact: true })).toBeVisible();
  await page.locator("tbody tr").first().click();
  await expect(
    page.getByRole("heading", { name: "Sender reply", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Not a decision", { exact: true })).toHaveCount(
    2,
  );
  await expect(
    page.getByText("Execution not observed", { exact: true }),
  ).toHaveCount(2);
  await page.getByRole("tab", { name: "Captures" }).click();
  await expect(
    page.getByRole("heading", { name: "Sender response capture" }),
  ).toBeVisible();
  await expect(page.getByText("reply", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Modified form", { exact: true }),
  ).not.toBeVisible();
  await page.getByRole("link", { name: "View authorization" }).click();
  await expect(page).toHaveURL(new RegExp(record.auditRecordId));
});
