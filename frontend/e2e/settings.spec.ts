/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

const prefix = "AUDIT_PERSISTENCE_MODE_";

test("settings edits all four destinations and discards cancelled changes", async ({
  page,
}) => {
  let mode = `${prefix}INTERNAL`;
  const writes: unknown[] = [];
  await page.route("**/v1/settings", async (route) => {
    if (route.request().method() === "PATCH") {
      const body = route.request().postDataJSON();
      writes.push(body);
      mode = body.auditPersistenceMode;
    }
    await route.fulfill({ json: { settings: { auditPersistenceMode: mode } } });
  });
  await page.goto("/settings");
  await expect(
    page.getByRole("heading", { name: "Settings", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Settings", exact: true }),
  ).toHaveAttribute("aria-current", "page");
  const card = page.getByTestId("audit-persistence-setting");
  await expect(
    card.getByText("Internal database", { exact: true }),
  ).toBeVisible();
  await expect(
    card.getByText("Internal storage", { exact: true }),
  ).toBeVisible();
  await expect(card.getByText("Enabled", { exact: true })).toBeVisible();
  await expect(card.getByText("Not selected", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Edit audit persistence" }).click();
  const sheet = page.getByRole("dialog", { name: "Edit audit persistence" });
  await expect(
    sheet.getByRole("button", { name: "Save changes" }),
  ).toBeDisabled();
  await sheet.getByRole("combobox", { name: "Persistence mode" }).click();
  await page.getByRole("option", { name: "None", exact: true }).click();
  await sheet.getByRole("button", { name: "Cancel", exact: true }).click();
  expect(writes).toHaveLength(0);
  for (const [value, label] of [
    ["NONE", "None"],
    ["CFN", "CFN"],
    ["INTERNAL_AND_CFN", "Internal database and CFN"],
    ["INTERNAL", "Internal database"],
  ]) {
    await page.getByRole("button", { name: "Edit audit persistence" }).click();
    await expect(sheet.getByRole("combobox")).toHaveText(
      writes.length
        ? ["None", "CFN", "Internal database and CFN"][writes.length - 1]
        : "Internal database",
    );
    await sheet.getByRole("combobox", { name: "Persistence mode" }).click();
    await page.getByRole("option", { name: label, exact: true }).click();
    if (value.includes("CFN"))
      await expect(sheet.getByText(/Delivery is best effort/)).toBeVisible();
    await sheet.getByRole("button", { name: "Save changes" }).click();
    await expect(sheet).not.toBeVisible();
    await expect(card.getByText(label, { exact: true })).toBeVisible();
    await expect(
      page
        .locator("[data-sonner-toast]")
        .filter({ hasText: "Audit persistence updated" })
        .last(),
    ).toBeVisible();
    expect(writes.at(-1)).toEqual({
      auditPersistenceMode: `${prefix}${value}`,
    });
  }
  await expect(
    page.getByText("Resets on backend restart", { exact: true }).first(),
  ).toBeVisible();
});

test("failed activation keeps the form open, preserves the active mode and supports retry", async ({
  page,
}) => {
  let attempts = 0;
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v1/settings", async (route) => {
    if (route.request().method() !== "PATCH")
      return route.fulfill({
        json: { settings: { auditPersistenceMode: `${prefix}NONE` } },
      });
    attempts++;
    if (attempts === 1) {
      await gate;
      return route.fulfill({
        status: 503,
        json: { message: "Internal audit storage is unavailable" },
      });
    }
    return route.fulfill({
      json: { settings: { auditPersistenceMode: `${prefix}INTERNAL` } },
    });
  });
  await page.goto("/settings");
  await page.getByRole("button", { name: "Edit audit persistence" }).click();
  const sheet = page.getByRole("dialog");
  await sheet.getByRole("combobox").click();
  await page
    .getByRole("option", { name: "Internal database", exact: true })
    .click();
  await sheet.getByRole("button", { name: "Save changes" }).click();
  await expect(sheet.getByRole("button", { name: "Saving…" })).toBeDisabled();
  await expect(sheet.getByRole("combobox")).toBeDisabled();
  await expect(
    sheet.getByRole("status", { name: "Updating audit persistence" }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(sheet).toBeVisible();
  release();
  await expect(sheet.getByRole("alert")).toContainText(
    "Internal audit storage is unavailable",
  );
  await expect(sheet.getByTestId("api-error-state")).toBeVisible();
  await expect(
    page
      .locator("[data-sonner-toast]")
      .filter({ hasText: "Could not update audit persistence" }),
  ).toBeVisible();
  await expect(
    page
      .getByTestId("audit-persistence-setting")
      .getByText("None", { exact: true }),
  ).toBeVisible();
  await sheet.getByRole("button", { name: "Retry save" }).click();
  await expect(sheet).not.toBeVisible();
  await expect(
    page
      .getByTestId("audit-persistence-setting")
      .getByText("Internal database", { exact: true }),
  ).toBeVisible();
  expect(attempts).toBe(2);
});

test("unavailable or invalid settings show retry instead of inventing an active mode", async ({
  page,
}) => {
  let response: unknown = {
    settings: { auditPersistenceMode: `${prefix}UNSPECIFIED` },
  };
  await page.route("**/v1/settings", (route) =>
    route.fulfill({ json: response }),
  );
  await page.goto("/settings");
  await expect(
    page.getByRole("heading", { name: "Settings unavailable" }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Edit audit persistence" }),
  ).not.toBeVisible();
  response = { settings: { auditPersistenceMode: `${prefix}CFN` } };
  await page.getByRole("button", { name: "Try Again" }).click();
  await expect(
    page
      .getByTestId("audit-persistence-setting")
      .getByText("CFN", { exact: true }),
  ).toBeVisible();
});

test("mobile navigation and keyboard editing fit the viewport", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.route("**/v1/**", (route) =>
    route.fulfill({
      json: {
        settings: { auditPersistenceMode: `${prefix}INTERNAL_AND_CFN` },
        records: [],
        flows: [],
      },
    }),
  );
  await page.goto("/audit-records");
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page.getByRole("link", { name: "Settings", exact: true }).click();
  await expect(page).toHaveURL(/\/settings$/);
  const edit = page.getByRole("button", { name: "Edit audit persistence" });
  await edit.focus();
  await page.keyboard.press("Enter");
  const sheet = page.getByRole("dialog");
  await expect(sheet).toBeVisible();
  expect(await sheet.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
    true,
  );
  await page.keyboard.press("Escape");
  await expect(sheet).not.toBeVisible();
  await expect(edit).toBeFocused();
  expect(
    await page
      .locator("body")
      .evaluate((el) => el.scrollWidth <= window.innerWidth),
  ).toBe(true);
});
