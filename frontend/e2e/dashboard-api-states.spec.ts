/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

const metrics = {
  window: "24h",
  generatedAt: "2026-10-09T12:00:00Z",
  observedRecords: "36",
  outcomes: [{ value: "allowed", count: "36" }],
  timeline: [{ start: "2026-10-09T11:00:00Z", count: "36" }],
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = { apiBaseUrl: "http://127.0.0.1:8082" };
  });
});

test("dashboard refresh failure replaces cached figures with the page error state, then recovers", async ({
  page,
}) => {
  await page.route("**/v1/metrics?*", (route) =>
    route.fulfill({ json: metrics }),
  );
  await page.goto("/");
  await expect(
    page.getByText("Observed records", { exact: true }),
  ).toBeVisible();
  await page.route("**/v1/metrics?*", (route) =>
    route.fulfill({
      status: 503,
      json: { message: "Controller temporarily unavailable" },
    }),
  );
  await page
    .getByRole("button", { name: "Refresh dashboard", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Dashboard unavailable", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Observed records", { exact: true }),
  ).not.toBeVisible();
  await expect(
    page.getByText("Applied outcomes", { exact: true }),
  ).not.toBeVisible();
  await expect(
    page.getByText("Live polling paused", { exact: true }),
  ).not.toBeVisible();
  const retry = page.getByRole("button", { name: "Try Again", exact: true });
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v1/metrics?*", async (route) => {
    await gate;
    await route.fulfill({ json: { ...metrics, observedRecords: "45" } });
  });
  try {
    await retry.click();
    await expect(retry).toBeDisabled();
    await expect(
      page.getByText("Observed records", { exact: true }),
    ).not.toBeVisible();
  } finally {
    release();
  }
  await expect(
    page.getByText("Observed records", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("45", { exact: true }).first()).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Dashboard unavailable", exact: true }),
  ).not.toBeVisible();
});

test("dashboard initial failure exposes retry and returns through loading to data", async ({
  page,
}) => {
  await page.route("**/v1/metrics?*", (route) =>
    route.fulfill({
      status: 503,
      json: { message: "Controller temporarily unavailable" },
    }),
  );
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Dashboard unavailable", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Observed records", { exact: true }),
  ).not.toBeVisible();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v1/metrics?*", async (route) => {
    await gate;
    await route.fulfill({ json: metrics });
  });
  try {
    await page.getByRole("button", { name: "Try Again", exact: true }).click();
    await expect(page.getByRole("status")).toHaveText("Loading metrics");
    await expect(
      page.getByRole("button", { name: "Refresh dashboard", exact: true }),
    ).toBeDisabled();
    await expect(
      page.getByText("Observed records", { exact: true }),
    ).not.toBeVisible();
  } finally {
    release();
  }
  await expect(
    page.getByText("Observed records", { exact: true }),
  ).toBeVisible();
});
