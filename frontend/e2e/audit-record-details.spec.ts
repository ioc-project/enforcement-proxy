/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

const record = {
  auditRecordId: "6bb67216-8ea1-4b5e-92ae-321c7b4ca4da",
  recordedAt: "2026-10-01T10:00:00Z",
  traceId: "Flow-AbC123",
  spanId: "Span-AbC123",
  masId: "mas-1",
  sourceAgentId: "noa-caller",
  destinationAgentId: "noa-planner",
  protocol: "http",
  route: "/noa-planner",
  itemKind: "message",
  operatingModel: "white-box",
  returnedDisposition: "DISPOSITION_ACTION_BLOCK",
  appliedOutcome: "APPLIED_OUTCOME_BLOCKED",
  upstreamInvocation: "UPSTREAM_INVOCATION_STATE_NOT_CALLED",
  submittedForm: {
    contentType: "application/json",
    body: "eyJvcGVyYXRpb24iOiJQbGFuIn0=",
    originalBodyBytes: "20",
    redacted: false,
    truncated: false,
  },
  extra: { "ioc.item.kind": "l9_message", "ioc.transport": "http" },
};
const path = `/audit-records/${record.auditRecordId}`;

test.beforeEach(async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = {
      apiBaseUrl: "http://127.0.0.1:8082",
    };
  });
  await page.route(`**/v1/audit-records/${record.auditRecordId}`, (route) =>
    route.fulfill({ json: record }),
  );
});

test("refresh awaits the response and disables the control while fetching", async ({
  page,
}) => {
  await page.goto(path);
  await expect(
    page.getByRole("heading", { name: "Mediation result" }),
  ).toBeVisible();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route(
    `**/v1/audit-records/${record.auditRecordId}`,
    async (route) => {
      await gate;
      await route.fulfill({
        json: { ...record, dispositionReason: "Policy changed" },
      });
    },
  );
  const refresh = page.getByRole("button", { name: "Refresh audit record" });
  try {
    await refresh.click();
    await expect(refresh).toBeDisabled();
    await expect(
      page.getByText("Audit record refreshed", { exact: true }),
    ).not.toBeVisible();
  } finally {
    release();
  }
  await expect(page.getByText("Policy changed", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Audit record refreshed", { exact: true }),
  ).toBeVisible();
  await expect(refresh).toBeEnabled();
});

test("failed refresh reports the page error instead of the cached record", async ({
  page,
}) => {
  await page.goto(path);
  await expect(
    page.getByRole("heading", { name: "Mediation result" }),
  ).toBeVisible();
  await page.route(`**/v1/audit-records/${record.auditRecordId}`, (route) =>
    route.fulfill({ status: 503, json: { message: "Controller unavailable" } }),
  );
  await page.getByRole("button", { name: "Refresh audit record" }).click();
  await expect(
    page.getByText("Failed to refresh audit record", { exact: true }),
  ).toBeVisible({ timeout: 12000 });
  await expect(
    page.getByText("Audit record refreshed", { exact: true }),
  ).not.toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Record unavailable", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Mediation result" }),
  ).not.toBeVisible();
});

test("tabs survive reload and support direct links without dropping other query parameters", async ({
  page,
}) => {
  await page.goto(path + "?source=caller");
  await page.getByRole("tab", { name: "Metadata", exact: true }).click();
  await expect(page).toHaveURL(/tab=metadata/);
  await expect(page).toHaveURL(/source=caller/);
  await page.reload();
  await expect(
    page.getByRole("tab", { name: "Metadata", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("tabpanel")).toContainText("ioc.item.kind");
  await page.goto(path + "?tab=captures");
  await expect(
    page.getByRole("tab", { name: "Captures", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await page.goto(path + "?tab=unknown");
  await expect(
    page.getByRole("tab", { name: "Record", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
});

test("compact summary has readable semantic labels and optional identity remains accessible", async ({
  page,
}) => {
  await page.goto(path);
  const summary = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: /^Audit record / }) });
  await expect(summary.getByText("Block", { exact: true })).toBeVisible();
  await expect(summary.getByText("Blocked", { exact: true })).toBeVisible();
  await expect(summary.getByText("Not Called", { exact: true })).toBeVisible();
  expect((await summary.boundingBox())!.height).toBeLessThan(230);
  await expect(summary.getByText("noa-caller", { exact: true })).toHaveCSS(
    "text-transform",
    "none",
  );
  await expect(summary.getByText("http", { exact: true })).toHaveCSS(
    "text-transform",
    "none",
  );
  await expect(
    page.getByText("Episode URN", { exact: true }),
  ).not.toBeVisible();
  await expect(
    page.getByRole("button", { name: /Additional correlation/ }),
  ).toHaveCSS("text-transform", "capitalize");
  await page.getByRole("button", { name: /Additional correlation/ }).click();
  await expect(page.getByText("Episode URN", { exact: true })).toBeVisible();
  const date = page.getByRole("tabpanel").locator("time");
  await date.hover();
  await expect(page.getByRole("tooltip")).toContainText("2026");
});

test("observed capture uses the full width when no modified form exists", async ({
  page,
}) => {
  await page.goto(path + "?tab=captures");
  const panel = page.getByRole("tabpanel");
  const observed = panel.locator("section").filter({
    has: page.getByRole("heading", { name: "Observed capture", exact: true }),
  });
  await expect(
    observed.getByRole("region", { name: "Retained body", exact: true }),
  ).toContainText('"Plan"');
  expect((await observed.boundingBox())!.width).toBeGreaterThan(
    (await panel.boundingBox())!.width * 0.9,
  );
  const modified = panel.getByRole("button", { name: /Modified form/ });
  await expect(modified).toHaveAttribute("aria-expanded", "false");
  await modified.click();
  await expect(
    panel.getByText("No modified form recorded.", { exact: true }),
  ).toBeVisible();
  const injected = panel.getByRole("button", { name: /Injected forms/ });
  await expect(injected).toHaveAttribute("aria-expanded", "false");
  await injected.click();
  await expect(
    panel.getByText("No injected forms recorded.", { exact: true }),
  ).toBeVisible();
});

test("metadata count and copy preserve the exact raw keys and values", async ({
  page,
}) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: async (value: string) => {
          (window as unknown as { copied: string }).copied = value;
        },
      },
    });
  });
  await page.goto(path);
  await page
    .getByRole("button", { name: "Copy Audit record ID", exact: true })
    .first()
    .click();
  expect(
    await page.evaluate(() => (window as unknown as { copied: string }).copied),
  ).toBe(record.auditRecordId);
  await page.getByRole("tab", { name: "Metadata", exact: true }).click();
  const panel = page.getByRole("tabpanel");
  await expect(panel.getByText("2 entries", { exact: true })).toBeVisible();
  await expect(panel.locator("dt").getByRole("button")).toHaveCount(0);
  await expect(panel.getByRole("button", { name: /^Copy / })).toHaveCount(2);
  await expect(panel.getByText("ioc.item.kind", { exact: true })).toHaveCSS(
    "text-transform",
    "none",
  );
  await panel
    .getByRole("button", { name: "Copy ioc.item.kind", exact: true })
    .click();
  expect(
    await page.evaluate(() => (window as unknown as { copied: string }).copied),
  ).toBe("l9_message");
  await expect(
    page.getByText("ioc.item.kind copied", { exact: true }),
  ).toBeVisible();
});

test("clipboard failure shows an error and never a success message", async ({
  page,
}) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: async () => {
          throw new Error("Clipboard denied");
        },
      },
    });
  });
  await page.goto(path + "?tab=metadata");
  await page
    .getByRole("button", { name: "Copy ioc.transport", exact: true })
    .click();
  await expect(
    page.getByText("Failed to copy ioc.transport", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("ioc.transport copied", { exact: true }),
  ).not.toBeVisible();
});
