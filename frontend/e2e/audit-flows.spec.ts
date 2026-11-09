/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

const flowId = "flow-123";
const summary = {
  traceId: flowId,
  firstRecordedAt: "2026-10-09T10:00:00Z",
  lastRecordedAt: "2026-10-09T10:10:00Z",
  recordCount: "12",
  spanCount: "1",
  agentIds: ["planner", "executor", "tool"],
  protocols: ["A2A", "MCP"],
  masIds: ["mas-1"],
  firstSourceAgentId: "planner",
  firstDestinationAgentId: "executor",
  firstProtocol: "A2A",
  firstRoute: "/tasks",
  outcomes: { allowed: "10", blocked: "2" },
};
const records = Array.from({ length: 12 }, (_, index) => ({
  auditRecordId: `record-${index + 1}`,
  traceId: flowId,
  spanId: "shared-span",
  recordedAt: `2026-10-09T10:${String(index).padStart(2, "0")}:00Z`,
  sourceAgentId: index < 10 ? "planner" : "executor",
  destinationAgentId: index < 10 ? "executor" : "tool",
  protocol: index < 10 ? "A2A" : "MCP",
  route: index < 10 ? "/tasks" : "/tools",
  appliedOutcome:
    index < 10 ? "APPLIED_OUTCOME_ALLOWED" : "APPLIED_OUTCOME_BLOCKED",
  returnedDisposition:
    index < 10 ? "DISPOSITION_ACTION_ALLOW" : "DISPOSITION_ACTION_BLOCK",
  upstreamInvocation:
    index < 10
      ? "UPSTREAM_INVOCATION_STATE_COMPLETED"
      : "UPSTREAM_INVOCATION_STATE_NOT_CALLED",
  submittedForm: {
    body: "ZXZpZGVuY2U=",
    contentType: "text/plain",
    originalBodyBytes: "8",
  },
}));
const connections = [
  {
    sourceAgentId: "planner",
    destinationAgentId: "executor",
    protocol: "A2A",
    route: "/tasks",
    recordCount: "10",
    outcomes: { allowed: "10" },
    upstreamCompleted: "10",
  },
  {
    sourceAgentId: "executor",
    destinationAgentId: "tool",
    protocol: "MCP",
    route: "/tools",
    recordCount: "2",
    outcomes: { blocked: "2" },
    upstreamNotCalled: "2",
  },
];
let requests: URL[] = [];
test.beforeEach(async ({ page }) => {
  requests = [];
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = { apiBaseUrl: "http://127.0.0.1:8082" };
  });
  await page.route("**/v1/**", (route) => {
    const url = new URL(route.request().url());
    requests.push(url);
    if (url.pathname === "/v1/audit-flows")
      return route.fulfill({ json: { flows: [summary], totalSize: "1" } });
    if (url.pathname === "/v1/audit-flows/filters")
      return route.fulfill({
        json: {
          sourceAgents: [{ value: "planner", count: "1" }],
          destinationAgents: [{ value: "tool", count: "1" }],
          protocols: [
            { value: "A2A", count: "1" },
            { value: "MCP", count: "1" },
          ],
          masIds: [{ value: "mas-1", count: "1" }],
          outcomes: [
            { value: "allowed", count: "1" },
            { value: "blocked", count: "1" },
            { value: "unspecified", count: "1" },
          ],
          dispositions: [
            { value: "allow", count: "1" },
            { value: "block", count: "1" },
            { value: "unspecified", count: "1" },
          ],
          totals: { flowCount: "1", recordCount: "12" },
        },
      });
    if (url.pathname === `/v1/audit-flows/${flowId}/detail`)
      return route.fulfill({ json: { summary, connections } });
    if (url.pathname === `/v1/audit-flows/${flowId}/audit-records`) {
      const size = Number(url.searchParams.get("pageSize") || 10);
      const offset = Number(url.searchParams.get("pageToken") || 0);
      return route.fulfill({
        json: {
          records: records.slice(offset, offset + size),
          totalSize: "12",
          nextPageToken: offset + size < 12 ? String(offset + size) : "",
        },
      });
    }
    const record = records.find(
      (item) => url.pathname === `/v1/audit-records/${item.auditRecordId}`,
    );
    if (record) return route.fulfill({ json: record });
    return route.fulfill({ status: 404, json: { message: "not found" } });
  });
});

test("flows use cards, direct BFF calls, whole-flow counts and list defaults", async ({
  page,
}) => {
  await page.goto("/audit-flows");
  await expect(
    page.getByRole("navigation", { name: "Main navigation" }).getByRole("link"),
  ).toHaveText(["Dashboard", "Audit flows", "Audit records", "Settings"]);
  await expect(
    page.getByRole("heading", { name: "Audit Flows", exact: true }),
  ).toBeVisible();
  await expect(page.getByTestId("audit-flow-card")).toContainText(
    "12 audit records",
  );
  await expect(page.getByTestId("audit-flow-card")).toContainText(
    "1 unique span",
  );
  await expect
    .poll(() =>
      requests.some(
        (url) =>
          url.pathname === "/v1/audit-flows" &&
          url.searchParams.get("pageSize") === "5",
      ),
    )
    .toBe(true);
  for (const url of requests) expect(url.origin).toBe("http://127.0.0.1:8082");
  await page.getByRole("link", { name: `Open audit flow ${flowId}` }).click();
  await expect(
    page.getByRole("heading", { name: "Audit Flow Details" }),
  ).toBeVisible();
  await expect(
    page.getByRole("tab", { name: "Audit records" }),
  ).toHaveAttribute("data-state", "active");
  await expect(
    page.getByRole("button", { name: /Inspect audit record/ }),
  ).toHaveCount(10);
});

test("compact flow cards keep outcomes readable without oversized summary panels", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto("/audit-flows");
  const card = page.getByTestId("audit-flow-card");
  await expect(card.getByText("Allowed 10", { exact: true })).toBeVisible();
  await expect(card.getByText("Blocked 2", { exact: true })).toBeVisible();
  await expect(card.getByText("Degraded 0", { exact: true })).toHaveCount(0);
  await expect(card.getByText("planner", { exact: true })).toHaveAttribute(
    "data-slot",
    "badge",
  );
  await expect(card.getByText("executor", { exact: true })).toHaveAttribute(
    "data-slot",
    "badge",
  );
  await expect(card.getByText("A2A", { exact: true })).toHaveCount(1);
  await expect(card.getByText("MCP", { exact: true })).toBeVisible();
  await expect(card).toContainText("12 audit records");
  await expect(card).toContainText("3 unique agents");
  await expect(card).toContainText("1 unique span");
  await expect(card.getByText("/tasks", { exact: true })).toHaveCount(0);
  const box = await card.boundingBox();
  expect(box!.height).toBeLessThan(180);
});

test("flow counters explain records, distinct agents and spans", async ({
  page,
}) => {
  await page.goto("/audit-flows");
  const card = page.getByTestId("audit-flow-card");
  await card.getByText("3 unique agents", { exact: true }).focus();
  await expect(
    page.getByRole("tooltip", { name: /^Distinct agent IDs/ }),
  ).toContainText("An agent in both roles is counted once.");
  await page.keyboard.press("Escape");
  await card.getByText("1 unique span", { exact: true }).hover();
  await expect(
    page.getByRole("tooltip", { name: /^Distinct nonempty span IDs/ }),
  ).toContainText("This is not a count of requests or completed calls.");
});

test("flow cards separate endpoint roles and expose overflow agents on hover and focus", async ({
  page,
}) => {
  const sourceAgentIds = ["planner", "executor", "reviewer", "researcher"];
  const destinationAgentIds = ["executor", "tool", "validator"];
  await page.route("**/v1/audit-flows?*", (route) =>
    route.fulfill({
      json: {
        flows: [{ ...summary, sourceAgentIds, destinationAgentIds }],
        totalSize: "1",
      },
    }),
  );
  await page.goto("/audit-flows");
  const card = page.getByTestId("audit-flow-card");
  const sources = card.getByLabel(
    `Sources: ${[...sourceAgentIds].sort().join(", ")}`,
    { exact: true },
  );
  const destinations = card.getByLabel(
    `Destinations: ${[...destinationAgentIds].sort().join(", ")}`,
    { exact: true },
  );
  await expect(sources.getByText("+2", { exact: true })).toBeVisible();
  await expect(destinations.getByText("+1", { exact: true })).toBeVisible();
  await expect(sources.getByText("executor", { exact: true })).toBeVisible();
  await expect(
    destinations.getByText("executor", { exact: true }),
  ).toBeVisible();
  await expect(sources.getByText("tool", { exact: true })).toHaveCount(0);
  await sources.hover();
  for (const agent of sourceAgentIds) {
    await expect(
      page
        .getByRole("tooltip", { name: /^Sources/ })
        .getByText(agent, { exact: true }),
    ).toBeVisible();
  }
  await page.mouse.move(0, 0);
  await destinations.focus();
  for (const agent of destinationAgentIds) {
    await expect(
      page
        .getByRole("tooltip", { name: /^Destinations/ })
        .getByText(agent, { exact: true }),
    ).toBeVisible();
  }
  await expect(card).toContainText("12 audit records");
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(sources.getByText("+2", { exact: true })).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});

test("compact flow cards expose full identifiers on hover", async ({
  page,
}) => {
  const traceId = "0123456789abcdef0123456789abcdef";
  const masIds = [
    "11111111-2222-3333-4444-555555555555",
    "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
  ];
  await page.route("**/v1/audit-flows?*", (route) =>
    route.fulfill({
      json: {
        flows: [{ ...summary, traceId, masIds }],
        totalSize: "1",
      },
    }),
  );
  await page.goto("/audit-flows");
  const card = page.getByTestId("audit-flow-card");
  await card.getByLabel(`Trace ID ${traceId}`, { exact: true }).hover();
  await expect(
    page.getByRole("tooltip").getByText(traceId, { exact: true }),
  ).toBeVisible();
  await card.getByLabel(`MAS ${masIds.join(", ")}`, { exact: true }).hover();
  await expect(
    page.getByRole("tooltip").getByText(masIds[0], { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("tooltip").getByText(masIds[1], { exact: true }),
  ).toBeVisible();
});

test("detail summary keeps flow context compact with a single header identity", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/audit-flows/${flowId}`);
  const detail = page.getByTestId("audit-flow-card");
  await expect(detail.getByText("Allowed 10", { exact: true })).toBeVisible();
  await expect(detail.getByText("Blocked 2", { exact: true })).toBeVisible();
  await expect(detail).toContainText("12 audit records");
  await expect(detail).toContainText("3 unique agents");
  await expect(detail.getByText("MCP", { exact: true })).toBeVisible();
  await expect(
    page.getByText(`Trace ID ${flowId}`, { exact: true }),
  ).toHaveCount(1);
  await expect(detail.getByText("mas-1", { exact: true })).toBeVisible();
  await expect(detail.getByText("/tasks", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("tab", { name: "Audit records 12" }),
  ).toBeVisible();
  expect((await detail.boundingBox())!.height).toBeLessThan(180);
});

for (const view of ["sheet", "page"] as const) {
  test(`metadata columns stay readable in the ${view}`, async ({ page }) => {
    const key = "ioc.observe.message_id";
    await page.route("**/v1/audit-records/record-2", (route) =>
      route.fulfill({
        json: {
          ...records[1],
          extra: { [key]: "7a143ca2-21e6-4e4e-894c-385b37c81dc0" },
        },
      }),
    );
    await page.setViewportSize({ width: 900, height: 1000 });
    await page.goto(
      view === "sheet"
        ? `/audit-flows/${flowId}?record=record-2&record_tab=metadata`
        : "/audit-records/record-2?tab=metadata",
    );
    const scope =
      view === "sheet"
        ? page.getByRole("dialog", { name: "Selected audit record" })
        : page.getByRole("tabpanel");
    const label = scope.locator("dt").filter({ hasText: key });
    const value = label.locator("../dd");
    await expect(label).toBeVisible();
    // Layout widths are fractional (319.99994 happens); compare whole pixels.
    expect(
      Math.round((await label.boundingBox())!.width),
    ).toBeGreaterThanOrEqual(320);
    expect(
      Math.round((await value.boundingBox())!.width),
    ).toBeGreaterThanOrEqual(400);
    await expect(label.getByRole("button")).toHaveCount(0);
    await expect(label.locator("..").getByRole("button")).toHaveCount(1);
    await expect(
      value.getByRole("button", { name: `Copy ${key}`, exact: true }),
    ).toHaveCount(1);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(label).toBeVisible();
    const keyBox = (await label.boundingBox())!;
    const valueBox = (await value.boundingBox())!;
    expect(valueBox.y).toBeGreaterThanOrEqual(keyBox.y + keyBox.height);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  });
}

test("record sheet preserves selection, full evidence and list focus on close", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/audit-flows/${flowId}?records_page_size=25`);
  const record = page.getByRole("button", {
    name: "Inspect audit record record-2",
    exact: true,
  });
  await record.click();
  const sheet = page.getByRole("dialog", { name: "Selected audit record" });
  await expect(sheet).toBeVisible();
  await expect(page).toHaveURL(/record=record-2/);
  await expect.poll(async () => (await sheet.boundingBox())?.width).toBe(1024);
  await sheet.getByRole("tab", { name: "Captures", exact: true }).click();
  await expect(page).toHaveURL(/record_tab=captures/);
  await expect(sheet.getByText("evidence", { exact: true })).toBeVisible();
  await sheet.getByRole("tab", { name: "Metadata", exact: true }).click();
  await expect(
    sheet.getByRole("tab", { name: "Metadata", exact: true }),
  ).toHaveAttribute("data-state", "active");
  await expect(page).toHaveURL(/record_tab=metadata/);
  await page.reload();
  await expect(
    sheet.getByRole("tab", { name: "Metadata", exact: true }),
  ).toHaveAttribute("data-state", "active");
  await expect(
    sheet.getByRole("link", { name: "Open full details" }),
  ).toHaveAttribute("href", "/audit-records/record-2?tab=metadata");
  await page.keyboard.press("Escape");
  await expect(sheet).not.toBeVisible();
  await expect(page).not.toHaveURL(/record=record-2/);
  await expect(page).not.toHaveURL(/record_tab=/);
  await expect(page).toHaveURL(/records_page_size=25/);
  await expect(record).toBeFocused();
  await record.click();
  await expect(
    sheet.getByRole("tab", { name: "Record", exact: true }),
  ).toHaveAttribute("data-state", "active");
  await sheet.getByRole("button", { name: "Close", exact: true }).click();
  await expect(sheet).not.toBeVisible();
});

test("record deep link opens the sheet and reports failed reads inside it", async ({
  page,
}) => {
  await page.route("**/v1/audit-records/record-2", (route) =>
    route.fulfill({ status: 503, json: { message: "Unavailable" } }),
  );
  await page.goto(`/audit-flows/${flowId}?record=record-2`);
  const sheet = page.getByRole("dialog", { name: "Selected audit record" });
  await expect(sheet).toBeVisible();
  await expect(
    sheet.getByRole("heading", { name: "Record unavailable" }),
  ).toBeVisible();
  await page.route("**/v1/audit-records/record-2", (route) =>
    route.fulfill({ json: records[1] }),
  );
  await sheet.getByRole("button", { name: "Try Again", exact: true }).click();
  await expect(
    sheet.getByRole("tab", { name: "Record", exact: true }),
  ).toBeVisible();
});

test("compact flow cards preserve long agent names and date hover without clipping", async ({
  page,
}) => {
  const source =
    "planner-with-a-long-agent-identifier-for-this-enforcement-operation";
  const destination =
    "executor-with-an-equally-long-agent-identifier-for-this-enforcement-operation";
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.route("**/v1/audit-flows?*", (route) =>
    route.fulfill({
      json: {
        flows: [
          {
            ...summary,
            firstSourceAgentId: source,
            firstDestinationAgentId: destination,
          },
        ],
        totalSize: "1",
      },
    }),
  );
  await page.goto("/audit-flows");
  const card = page.getByTestId("audit-flow-card");
  await expect(card.getByText(source, { exact: true })).toBeVisible();
  await expect(card.getByText(destination, { exact: true })).toBeVisible();
  for (const name of [source, destination]) {
    const badge = card.getByText(name, { exact: true });
    expect(
      await badge.evaluate((node) => node.scrollWidth <= node.clientWidth),
    ).toBe(true);
  }
  await card
    .getByText("First recorded", { exact: false })
    .last()
    .locator('[data-slot="tooltip-trigger"]')
    .hover();
  await expect(page.getByRole("tooltip")).toContainText("9 October 2026");
  const link = page.getByRole("link", { name: `Open audit flow ${flowId}` });
  await link.focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("heading", { name: "Audit Flow Details" }),
  ).toBeVisible();
});

test("compact flow cards label missing context without inventing an outcome", async ({
  page,
}) => {
  await page.route("**/v1/audit-flows?*", (route) =>
    route.fulfill({
      json: {
        flows: [
          {
            ...summary,
            recordCount: "1",
            spanCount: "0",
            agentIds: [],
            protocols: [],
            masIds: [],
            firstProtocol: "",
            firstRoute: "",
            firstSourceAgentId: "",
            firstDestinationAgentId: "",
            outcomes: {},
          },
        ],
        totalSize: "1",
      },
    }),
  );
  await page.goto("/audit-flows");
  const card = page.getByTestId("audit-flow-card");
  await expect(card).toContainText("1 audit record");
  await expect(card).toContainText("0 unique spans");
  for (const text of [
    "Unknown source",
    "Unknown destination",
    "Protocol not recorded",
    "MAS not recorded",
    "No outcomes recorded",
  ]) {
    await expect(card.getByText(text, { exact: true })).toBeVisible();
  }
  await expect(card.getByText(/Allowed|Blocked/)).toHaveCount(0);
});

test("UI copy is capitalized across pages and portals while identifiers retain their case", async ({
  page,
}) => {
  for (const path of ["/", "/audit-records", "/audit-flows", "/missing-page"]) {
    await page.goto(path);
    await expect(page.locator("body")).toHaveCSS(
      "text-transform",
      "capitalize",
    );
    await expect(page.getByRole("heading", { level: 1 })).toHaveCSS(
      "text-transform",
      "capitalize",
    );
  }
  await expect(
    page.getByText("404 / Route not found", { exact: true }),
  ).toHaveCSS("text-transform", "capitalize");
  await expect(page.locator("code")).toHaveCSS("text-transform", "none");
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  await expect(
    page.getByText("Source in 10 records", { exact: true }),
  ).toHaveCSS("text-transform", "capitalize");
  await expect(page.getByRole("heading", { level: 1 })).toHaveCSS(
    "text-transform",
    "capitalize",
  );
  const refresh = page.getByRole("button", {
    name: "Refresh audit flow",
    exact: true,
  });
  await refresh.hover();
  await expect(page.locator('[data-slot="tooltip-content"]:visible')).toHaveCSS(
    "text-transform",
    "capitalize",
  );
});

test("flow filters use the audit record sheet layout", async ({ page }) => {
  await page.goto("/audit-flows");
  await page.getByRole("button", { name: "Other filters" }).click();
  const sheet = page.getByRole("dialog");
  await expect(sheet).toHaveCSS("width", "440px");
  await expect(sheet.locator('[data-slot="sheet-header"]')).toHaveCSS(
    "padding",
    "16px 20px",
  );
  await expect(sheet.locator('[data-slot="sheet-header"]')).toHaveCSS(
    "border-bottom-width",
    "1px",
  );
  await expect(
    sheet.getByRole("button", { name: "Clear filters" }),
  ).toBeDisabled();
});

test("search debounces and sheet filters map domain values to protobuf enums", async ({
  page,
}) => {
  await page.clock.install({ time: new Date("2026-10-09T10:00:00Z") });
  await page.goto("/audit-flows");
  await expect(page.getByTestId("audit-flow-card")).toBeVisible();
  // Keep CI scheduling from consuming the 300ms debounce between edits.
  await page.clock.pauseAt(new Date("2026-10-09T10:01:00Z"));
  const input = page.getByRole("textbox", { name: "Search audit flows..." });
  await input.fill("pl");
  await expect(page).toHaveURL(/\?search=pl$/);
  await expect(input).toHaveValue("pl");
  await page.clock.runFor(150);
  await input.fill("planner");
  await expect(page).toHaveURL(/\?search=planner$/);
  await expect(input).toHaveValue("planner");
  await page.clock.runFor(299);
  expect(requests.some((url) => url.searchParams.has("selection.search"))).toBe(
    false,
  );
  const searchResponse = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return (
      url.pathname === "/v1/audit-flows" &&
      url.searchParams.get("selection.search") === "planner" &&
      response.ok()
    );
  });
  await page.clock.runFor(1);
  await searchResponse;
  expect(
    requests.some((url) => url.searchParams.get("selection.search") === "pl"),
  ).toBe(false);
  await page.clock.resume();
  await page.getByRole("button", { name: "Other filters" }).click();
  await page.getByRole("combobox", { name: "Applied outcome" }).click();
  await page
    .getByRole("option", { name: "blocked (1 flows)", exact: true })
    .click();
  await expect
    .poll(() =>
      requests.some(
        (url) =>
          url.pathname === "/v1/audit-flows" &&
          url.searchParams.get("selection.outcome") ===
            "APPLIED_OUTCOME_BLOCKED",
      ),
    )
    .toBe(true);
  await page.getByRole("combobox", { name: "Returned disposition" }).click();
  await page
    .getByRole("option", { name: "unspecified (1 flows)", exact: true })
    .click();
  await expect
    .poll(() =>
      requests.some(
        (url) =>
          url.pathname === "/v1/audit-flows" &&
          url.searchParams.get("selection.unspecifiedDispositionOnly") ===
            "true",
      ),
    )
    .toBe(true);
  await page.getByRole("combobox", { name: "Applied outcome" }).click();
  await page
    .getByRole("option", { name: "unspecified (1 flows)", exact: true })
    .click();
  await expect
    .poll(() =>
      requests.some(
        (url) =>
          url.pathname === "/v1/audit-flows" &&
          url.searchParams.get("selection.unspecifiedOutcomeOnly") === "true",
      ),
    )
    .toBe(true);
});

test("records sharing a span stay separate, selection opens captures and pagination works", async ({
  page,
}) => {
  await page.goto(`/audit-flows/${flowId}`);
  await page
    .getByRole("button", { name: "Inspect audit record record-2", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Selected audit record" }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Captures", exact: true }).click();
  await expect(page.getByText("evidence", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Open full details" }).click();
  await expect(
    page.getByRole("heading", { name: "Audit Record Details" }),
  ).toBeVisible();
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("link", { name: "Audit flows", exact: true })
    .click();
  await page
    .getByRole("dialog", { name: "Selected audit record" })
    .getByRole("button", { name: "Close", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Audit Flow Details" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Next page", exact: true }).click();
  await expect(
    page.getByRole("button", { name: /Inspect audit record/ }),
  ).toHaveCount(2);
  await expect(
    page.getByRole("button", {
      name: "Inspect audit record record-11",
      exact: true,
    }),
  ).toBeVisible();
  await expect
    .poll(() =>
      requests.some(
        (url) =>
          url.pathname.endsWith("/audit-records") &&
          url.searchParams.get("pageToken") === "10",
      ),
    )
    .toBe(true);
});

test("retained JSON is highlighted and formatted without changing original values", async ({
  page,
}) => {
  const body =
    '{"count":9007199254740993,"text":"<script>alert(1)</script>","items":[true,null],"id":"first","id":"second"}';
  await page.route("**/v1/audit-records/record-2", (route) =>
    route.fulfill({
      json: {
        ...records[1],
        submittedForm: {
          body: Buffer.from(body).toString("base64"),
          contentType: "application/json",
          originalBodyBytes: String(Buffer.byteLength(body)),
          redacted: true,
          truncated: true,
        },
      },
    }),
  );
  await page.goto(`/audit-flows/${flowId}?record=record-2`);
  const sheet = page.getByRole("dialog");
  await sheet.getByRole("tab", { name: "Captures", exact: true }).click();
  const viewer = sheet.getByRole("region", { name: "Retained body" });
  await expect(viewer).toBeVisible();
  const code = viewer.locator("pre");
  await expect(code).toContainText("9007199254740993");
  await expect(code).toContainText('"id": "first"');
  await expect(code).toContainText('"id": "second"');
  await expect(code).toContainText('\n  "count":');
  await expect(code.locator("span").first()).toBeVisible();
  await expect(code).toHaveCSS("text-transform", "none");
  await expect(viewer.locator("script")).toHaveCount(0);
  await viewer.getByRole("button", { name: "Raw", exact: true }).click();
  await expect(code).toHaveText(body);
  await expect(sheet.getByText("Yes", { exact: true })).toHaveCount(2);
});

test("malformed JSON retained body stays readable as original text", async ({
  page,
}) => {
  const body = '{"partial":"Case Sensitive"';
  await page.route("**/v1/audit-records/record-2", (route) =>
    route.fulfill({
      json: {
        ...records[1],
        submittedForm: {
          body: Buffer.from(body).toString("base64"),
          contentType: "application/json",
        },
      },
    }),
  );
  await page.goto(`/audit-records/record-2`);
  await page.getByRole("tab", { name: "Captures", exact: true }).click();
  const viewer = page.getByRole("region", { name: "Retained body" });
  await expect(viewer.locator("pre")).toHaveText(body);
  await expect(
    viewer.getByRole("button", { name: "Formatted", exact: true }),
  ).toHaveCount(0);
});

test("record rows keep flow badges and readable states while full IDs remain in the sheet", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.goto(`/audit-flows/${flowId}`);
  const row = page.getByRole("button", {
    name: "Inspect audit record record-2",
    exact: true,
  });
  await expect(row.getByText("planner", { exact: true })).toHaveAttribute(
    "data-slot",
    "badge",
  );
  await expect(row.getByText("executor", { exact: true })).toHaveAttribute(
    "data-slot",
    "badge",
  );
  await expect(row.getByText("Allowed", { exact: true })).toBeVisible();
  await expect(
    row.getByText("Upstream completed", { exact: true }),
  ).toBeVisible();
  await expect(row.getByText("/tasks", { exact: true })).toBeVisible();
  await expect(row).not.toContainText("shared-span");
  expect((await row.boundingBox())!.height).toBeLessThan(100);
  await row.locator('[data-slot="tooltip-trigger"]').hover();
  await expect(page.getByRole("tooltip")).toContainText("9 October 2026");
  await row.click();
  await expect(
    page.getByRole("dialog").getByText("shared-span", { exact: true }),
  ).toBeVisible();
});

test("an empty record page does not claim an observed range", async ({
  page,
}) => {
  await page.route(`**/v1/audit-flows/${flowId}/audit-records?*`, (route) =>
    route.fulfill({ json: { records: [], totalSize: "12" } }),
  );
  await page.goto(`/audit-flows/${flowId}?records_page=2`);
  await expect(
    page.getByText("No audit records on this page.", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("0–0 of 12 records · First to last", { exact: true }),
  ).toBeVisible();
});

test("connection evidence uses an accessible accordion without losing graph context", async ({
  page,
}) => {
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  const trigger = page.getByRole("button", {
    name: "Connection evidence · 2 connections",
    exact: true,
  });
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByTestId("flow-connection-evidence")).toHaveCount(2);
  await trigger.click();
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
  await expect(
    page.getByTestId("flow-connection-evidence").first(),
  ).not.toBeVisible();
  await expect(page.getByTestId("audit-flow-graph")).toBeVisible();
  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  await expect(
    page
      .getByTestId("flow-connection-evidence")
      .last()
      .getByText("Blocked 2", { exact: true }),
  ).toBeVisible();
});

test("graph legend and connection evidence follow the selected protocol without conflating outcomes and upstream", async ({
  page,
}) => {
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  const totals = page.getByTestId("flow-graph-summary");
  await expect(totals).toContainText("12 audit records");
  await expect(totals).toContainText("3 endpoints");
  const legend = page.getByTestId("flow-graph-legend");
  await expect(legend.getByText("A2A", { exact: true })).toBeVisible();
  await expect(legend.getByText("MCP", { exact: true })).toBeVisible();
  const rows = page.getByTestId("flow-connection-evidence");
  await expect(rows).toHaveCount(2);
  await expect(
    rows.first().getByText("Allowed 10", { exact: true }),
  ).toBeVisible();
  await expect(
    rows.first().getByText("Completed 10", { exact: true }),
  ).toBeVisible();
  await expect(
    rows.last().getByText("Blocked 2", { exact: true }),
  ).toBeVisible();
  await expect(
    rows.last().getByText("Not called 2", { exact: true }),
  ).toBeVisible();
  await page.getByRole("combobox", { name: "Graph protocol" }).click();
  await page.getByRole("option", { name: "MCP", exact: true }).click();
  await expect(totals).toContainText("2 audit records");
  await expect(totals).toContainText("2 endpoints");
  await expect(rows).toHaveCount(1);
  await expect(legend.getByText("A2A", { exact: true })).toHaveCount(0);
});

test("graph represents HTTP and unspecified upstream without presenting an allow as delivery", async ({
  page,
}) => {
  await page.route(`**/v1/audit-flows/${flowId}/detail`, (route) =>
    route.fulfill({
      json: {
        summary,
        connections: [
          {
            sourceAgentId: "planner",
            destinationAgentId: "executor",
            protocol: "http",
            route: "/tasks",
            recordCount: "3",
            outcomes: { degraded: "3" },
            upstreamAttempted: "1",
            upstreamNotCalled: "1",
            upstreamUnspecified: "1",
          },
        ],
      },
    }),
  );
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  await expect(
    page.getByTestId("flow-graph-legend").getByText("http", { exact: true }),
  ).toBeVisible();
  const row = page.getByTestId("flow-connection-evidence");
  await expect(row.getByText("Degraded 3", { exact: true })).toBeVisible();
  await expect(row.getByText("Attempted 1", { exact: true })).toBeVisible();
  await expect(row.getByText("Not called 1", { exact: true })).toBeVisible();
  await expect(row.getByText("Unspecified 1", { exact: true })).toBeVisible();
  await expect(row.getByText(/Completed/)).toHaveCount(0);
});

test("graph renders an empty state instead of a blank canvas", async ({
  page,
}) => {
  await page.route(`**/v1/audit-flows/${flowId}/detail`, (route) =>
    route.fulfill({ json: { summary, connections: [] } }),
  );
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  await expect(
    page.getByText("No connection evidence recorded", { exact: true }),
  ).toBeVisible();
  await expect(page.getByTestId("audit-flow-graph")).toHaveCount(0);
});

test("agent cards can be dragged while their connections follow", async ({
  page,
}) => {
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  const nodes = page.locator(".react-flow__node");
  await expect(nodes).toHaveCount(3);
  const planner = nodes.filter({ hasText: "planner" });
  const executor = nodes.filter({ hasText: "executor" });
  const edge = page.locator(".react-flow__edge-path").first();
  await expect(edge).toHaveAttribute("d", /M/);
  await planner.scrollIntoViewIfNeeded();
  // Let the initial fit animation finish before using screen coordinates.
  await page.waitForTimeout(300);
  const originalPosition = await planner.getAttribute("style");
  const otherPosition = await executor.getAttribute("style");
  const originalPath = await edge.getAttribute("d");
  const box = await planner.boundingBox();
  if (!box) throw new Error("Planner card is not visible");
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(
    box.x + box.width / 2 + 70,
    box.y + box.height / 2 + 60,
    { steps: 12 },
  );
  await page.mouse.up();
  await expect(planner).not.toHaveAttribute("style", originalPosition!);
  await expect(executor).toHaveAttribute("style", otherPosition!);
  await expect(edge).not.toHaveAttribute("d", originalPath!);
});

test("agent graph uses full-flow connections, not paginated records, and marks blocked pairs", async ({
  page,
}) => {
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  await expect(page.getByTestId("audit-flow-graph")).toBeVisible();
  await expect(page.locator(".react-flow__node")).toHaveCount(3);
  await expect(
    page.getByText("2 upstream not called", { exact: true }),
  ).toBeVisible();
  await expect(
    page
      .getByTestId("flow-connection-evidence")
      .last()
      .getByText("Not called 2", { exact: true }),
  ).toBeVisible();
  expect(requests.some((url) => url.pathname.endsWith("/audit-records"))).toBe(
    false,
  );
  await page.getByRole("combobox", { name: "Graph protocol" }).click();
  await page.getByRole("option", { name: "MCP", exact: true }).click();
  await expect(page.locator(".react-flow__node")).toHaveCount(2);
  await expect(
    page.getByText("Destination in 2 records", { exact: true }),
  ).toBeVisible();
  await page.getByTestId("audit-flow-graph").scrollIntoViewIfNeeded();
  await expect(page.getByRole("listbox")).not.toBeVisible();
  await page.getByTestId("audit-flow-graph").screenshot({
    path: "test-results/audit-flow-graph.png",
  });
});

test("back navigation preserves filters and refresh emits toast", async ({
  page,
}) => {
  await page.goto("/audit-flows?source=planner");
  await page
    .getByRole("button", { name: "Refresh audit flows", exact: true })
    .click();
  await expect(
    page.getByText("Audit flows refreshed", { exact: true }),
  ).toBeVisible();
  await page.getByRole("link", { name: `Open audit flow ${flowId}` }).click();
  await expect(
    page.getByRole("link", { name: "Back to audit flows", exact: true }),
  ).toHaveCount(0);
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("link", { name: "Audit flows", exact: true })
    .click();
  await expect(page).toHaveURL(/\/audit-flows\?source=planner$/);
  await page.screenshot({
    path: "test-results/audit-flows-desktop.png",
    fullPage: true,
  });
});

test("list handles empty and failed reads; detail handles unknown flow", async ({
  page,
}) => {
  await page.route("**/v1/audit-flows?**", (route) =>
    route.fulfill({ json: { flows: [], totalSize: "0" } }),
  );
  await page.goto("/audit-flows");
  await expect(
    page.getByText("No audit flows match these filters."),
  ).toBeVisible();
  await page.route("**/v1/audit-flows?**", (route) =>
    route.fulfill({ status: 500, json: { message: "unavailable" } }),
  );
  await page
    .getByRole("button", { name: "Refresh audit flows", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Audit flows unavailable" }),
  ).toBeVisible();
  await expect(
    page.getByText("Failed to refresh audit flows", { exact: true }),
  ).toBeVisible();
  await page.goto("/audit-flows/missing");
  await expect(
    page.getByRole("heading", { name: "Audit flow not found" }),
  ).toBeVisible();
});

test("mobile cards and detail stay within viewport and tabs are keyboard accessible", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/audit-flows");
  await expect(page.getByTestId("audit-flow-card")).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.screenshot({
    path: "test-results/audit-flows-mobile.png",
    fullPage: true,
  });
  await page.getByRole("link", { name: `Open audit flow ${flowId}` }).click();
  await page.getByRole("tab", { name: "Audit records" }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("tab", { name: "Agent flow" })).toHaveAttribute(
    "data-state",
    "active",
  );
  await expect(page.locator(".react-flow__node")).toHaveCount(3);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});

test("opaque flow IDs preserve slash, literal percent escapes and unicode", async ({
  page,
}) => {
  const opaqueId = "legacy/%2F-50%-α";
  await page.route("**/v1/audit-flows**", (route) => {
    const url = new URL(route.request().url());
    const path = decodeURIComponent(url.pathname);
    if (path === "/v1/audit-flows")
      return route.fulfill({
        json: { flows: [{ ...summary, traceId: opaqueId }], totalSize: "1" },
      });
    if (path === `/v1/audit-flows/${opaqueId}/detail`)
      return route.fulfill({
        json: { summary: { ...summary, traceId: opaqueId }, connections },
      });
    if (path === `/v1/audit-flows/${opaqueId}/audit-records`)
      return route.fulfill({ json: { records: [], totalSize: "0" } });
    return route.fulfill({
      status: 404,
      json: { message: "exact identity not found" },
    });
  });
  await page.goto("/audit-flows");
  await page.getByRole("link", { name: `Open audit flow ${opaqueId}` }).click();
  await expect(
    page.getByText(`Trace ID ${opaqueId}`, { exact: true }),
  ).toBeVisible();
});

test("flow pagination uses group offsets and changing page size resets the page", async ({
  page,
}) => {
  await page.route("**/v1/audit-flows?**", (route) => {
    const url = new URL(route.request().url());
    requests.push(url);
    const traceId =
      url.searchParams.get("pageToken") === "5" ? "next-flow" : flowId;
    return route.fulfill({
      json: { flows: [{ ...summary, traceId }], totalSize: "6" },
    });
  });
  await page.goto("/audit-flows");
  await page.getByRole("button", { name: "Next page", exact: true }).click();
  await expect(page.getByTestId("audit-flow-card")).toContainText("next-flow");
  await expect(page).toHaveURL(/page=2/);
  await page.getByRole("combobox", { name: "Rows per page" }).click();
  await page.getByRole("option", { name: "25", exact: true }).click();
  await expect(page).not.toHaveURL(/page=2/);
  await expect
    .poll(() =>
      requests.some(
        (url) =>
          url.pathname === "/v1/audit-flows" &&
          url.searchParams.get("pageSize") === "25" &&
          !url.searchParams.has("pageToken"),
      ),
    )
    .toBe(true);
});

test("inline inspector rejects a record belonging to another flow", async ({
  page,
}) => {
  await page.route("**/v1/audit-records/record-1", (route) =>
    route.fulfill({ json: { ...records[0], traceId: "different-flow" } }),
  );
  await page.goto(`/audit-flows/${flowId}?record=record-1`);
  await expect(page.getByRole("alert")).toHaveText(
    "This audit record does not belong to the selected flow.",
  );
});

test("shortcut and self connections remain routed outside opaque agent cards", async ({
  page,
}) => {
  const pairs = [
    ["A", "B"],
    ["B", "C"],
    ["A", "C"],
    ["A", "A"],
  ];
  await page.route(`**/v1/audit-flows/${flowId}/detail`, (route) =>
    route.fulfill({
      json: {
        summary,
        connections: pairs.map(
          ([sourceAgentId, destinationAgentId], index) => ({
            sourceAgentId,
            destinationAgentId,
            protocol: "MCP",
            route: `/operation-${index}`,
            recordCount: String(index + 1),
            outcomes: { blocked: String(index + 1) },
            upstreamNotCalled: String(index + 1),
          }),
        ),
      },
    }),
  );
  await page.goto(`/audit-flows/${flowId}?view=graph`);
  await expect(page.locator(".react-flow__node")).toHaveCount(3);
  const labels = page.locator(".react-flow__edgelabel-renderer > div");
  await expect(labels).toHaveCount(4);
  const overlap = await page.evaluate(() => {
    const nodes = [...document.querySelectorAll(".react-flow__node")].map(
      (node) => node.getBoundingClientRect(),
    );
    return [
      ...document.querySelectorAll(".react-flow__edgelabel-renderer > div"),
    ].some((label) => {
      const r = label.getBoundingClientRect();
      return nodes.some(
        (node) =>
          r.right > node.left &&
          r.left < node.right &&
          r.bottom > node.top &&
          r.top < node.bottom,
      );
    });
  });
  expect(overlap).toBe(false);
});
