/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  await page.route("**/v1/**", (route) =>
    route.fulfill({ json: { records: [], flows: [], totalSize: "0" } }),
  );
});

test("404 provides recovery cards in sidebar order with the entire card clickable", async ({
  page,
}) => {
  await page.goto("/Missing/Workspace");
  const main = page.getByRole("main");
  await expect(
    main.getByRole("heading", { name: "Route not found", exact: true }),
  ).toBeVisible();
  await expect(main.locator("code")).toHaveText("/Missing/Workspace");
  await expect(main.locator("code")).toHaveCSS("text-transform", "none");
  const recovery = main.getByRole("navigation", { name: "Recovery pages" });
  await expect(main.getByRole("link")).toHaveCount(3);
  await expect(recovery.getByRole("link")).toHaveCount(3);
  expect(
    await recovery
      .getByRole("link")
      .evaluateAll((links) => links.map((link) => link.getAttribute("href"))),
  ).toEqual(["/", "/audit-flows", "/audit-records"]);
  const flow = recovery.getByRole("link", { name: /Audit flows/ });
  const box = (await flow.boundingBox())!;
  await page.mouse.click(box.x + box.width - 12, box.y + box.height - 12);
  await expect(page).toHaveURL(/\/audit-flows$/);
});

test("404 keeps long mixed-case paths readable without horizontal overflow", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const path = "/Missing/" + "AbC123-".repeat(50);
  await page.goto(path);
  const code = page.getByRole("main").locator("code");
  await expect(code).toHaveText(path);
  await expect(code).toHaveCSS("text-overflow", "clip");
  expect(
    await code.evaluate(
      (element) => element.scrollWidth <= element.clientWidth,
    ),
  ).toBe(true);
  expect(
    await page
      .getByRole("main")
      .evaluate((element) => element.scrollWidth <= element.clientWidth),
  ).toBe(true);
});

test("404 recovery cards have keyboard focus and return to audit records", async ({
  page,
}) => {
  await page.goto("/Missing/Workspace");
  const recovery = page.getByRole("navigation", { name: "Recovery pages" });
  const dashboard = recovery.getByRole("link", { name: /Dashboard/ });
  await dashboard.focus();
  await page.keyboard.press("Tab");
  await expect(
    recovery.getByRole("link", { name: /Audit flows/ }),
  ).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(
    recovery.getByRole("link", { name: /Audit records/ }),
  ).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/audit-records$/);
});
