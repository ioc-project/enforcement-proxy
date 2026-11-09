/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";
import {
  middlewareTarget,
  requestStatus,
  type AuditRecord,
} from "../src/types/api/audit";

const context = {
  evaluationId: "evaluation-1",
  requestId: "request-1",
  gatewayId: "gateway-1",
  sandboxId: "sandbox-1",
  method: "POST",
  scheme: "https",
  host: "tool.example",
  path: "/rpc",
  port: 443,
};
const authorization = {
  auditRecordId: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48",
  recordedAt: "2026-11-03T10:00:00Z",
  traceId: "0123456789abcdef0123456789abcdef",
  spanId: "0123456789abcdef",
  masId: "mas-1",
  sourceAgentId: "sender",
  destinationAgentId: "tool",
  protocol: "http",
  route: "/rpc",
  returnedDisposition: "DISPOSITION_ACTION_ALLOW",
  appliedOutcome: "APPLIED_OUTCOME_UNSPECIFIED",
  upstreamInvocation: "UPSTREAM_INVOCATION_STATE_UNSPECIFIED",
  middlewareAuthorization: { context, latencyMs: "9" },
  submittedForm: {
    contentType: "text/plain",
    body: "b2JzZXJ2ZWQgcmVxdWVzdA==",
    originalBodyBytes: "16",
    redacted: true,
  },
};
const response = {
  ...authorization,
  auditRecordId: "d013e2dc-68ce-48ce-b85a-a23e91ac7e48",
  middlewareAuthorization: undefined,
  returnedDisposition: "DISPOSITION_ACTION_UNSPECIFIED",
  submittedForm: {},
  middlewareResponseObservation: {
    context,
    authorizationRecordId: authorization.auditRecordId,
    startedAt: "2026-11-03T10:00:00Z",
    completedAt: "2026-11-03T10:00:01Z",
    latencyMs: "1000",
    statusCode: 200,
    terminal: "MIDDLEWARE_SESSION_END_REASON_NORMAL",
    bodyObserved: true,
    streamComplete: true,
    responseForm: {
      contentType: "text/plain",
      body: "cmVwbHk=",
      originalBodyBytes: "5",
    },
  },
};

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = { apiBaseUrl: "http://127.0.0.1:8082" };
  });
  await page.route("**/v1/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === `/v1/audit-records/${authorization.auditRecordId}`)
      return route.fulfill({ json: authorization });
    if (url.pathname === `/v1/audit-records/${response.auditRecordId}`)
      return route.fulfill({ json: response });
    if (url.pathname.endsWith("/detail"))
      return route.fulfill({
        json: {
          summary: {
            traceId: authorization.traceId,
            recordCount: "2",
            outcomes: { unspecified: "1" },
          },
          connections: [],
        },
      });
    if (url.pathname.endsWith("/audit-records")) {
      const linked = url.searchParams.has("authorizationRecordId");
      if (linked)
        expect(url.searchParams.get("authorizationRecordId")).toBe(
          authorization.auditRecordId,
        );
      return route.fulfill({
        json: {
          records: linked ? [response] : [authorization, response],
          totalSize: linked ? "1" : "2",
        },
      });
    }
    return route.fulfill({ json: {} });
  });
});

test("request status schema counts one CF decision and preserves the exact observation link", () => {
  const statuses = [authorization, response].map((record) =>
    requestStatus(record as AuditRecord),
  );
  expect(statuses.filter((status) => status.isDecision)).toHaveLength(1);
  expect(statuses[1]).toMatchObject({
    isDecision: false,
    isObservation: true,
    applicationObserved: false,
    authorizationRecordId: authorization.auditRecordId,
    statusCode: 200,
    latencyMs: "1000",
  });
  expect(middlewareTarget({ middlewareAuthorization: { context: {} } })).toBe(
    "",
  );
  const legacyResponse = requestStatus({
    responseObservation: { authorizationRecordId: authorization.auditRecordId },
    appliedOutcome: "APPLIED_OUTCOME_ALLOWED",
  });
  expect(legacyResponse.isDecision).toBe(false);
  expect(legacyResponse.applicationObserved).toBe(true);
});

test("local route rejection retains canonical source without inventing activity or target", async ({
  page,
}) => {
  await page.route(
    `**/v1/audit-records/${authorization.auditRecordId}`,
    (route) =>
      route.fulfill({
        json: {
          ...authorization,
          traceId: "",
          spanId: "",
          destinationAgentId: "",
          route: "",
          returnedDisposition: "DISPOSITION_ACTION_UNSPECIFIED",
          degradationReason: "local_validation",
          submittedForm: {},
          middlewareAuthorization: {
            context: {
              evaluationId: "evaluation-1",
              requestId: "request-1",
              gatewayId: "gateway-1",
              sandboxId: "sandbox-1",
            },
            latencyMs: "0",
          },
        },
      }),
  );
  await page.goto(`/audit-records/${authorization.auditRecordId}`);
  await expect(
    page.getByRole("heading", {
      name: "OpenShell request authorization",
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.getByText("Route not recorded", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("http://", { exact: true })).toHaveCount(0);
  await expect(
    page.getByText(authorization.traceId, { exact: true }),
  ).toHaveCount(0);
  await expect(page.getByText("Execution not observed").first()).toBeVisible();
});

test("OpenShell authorization retains request evidence and links to observations", async ({
  page,
}) => {
  await page.goto(`/audit-records/${authorization.auditRecordId}`);
  await expect(
    page.getByRole("heading", {
      name: "OpenShell request authorization",
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByText("Execution not observed").first()).toBeVisible();
  await expect(
    page
      .getByText("POST https://tool.example:443/rpc", { exact: true })
      .first(),
  ).toBeVisible();
  await expect(page.getByText("gateway-1", { exact: true })).toBeVisible();
  await page.getByRole("tab", { name: "Captures" }).click();
  await expect(
    page.getByRole("heading", {
      name: "Observed request capture",
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.getByText("observed request", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/original message was forwarded/)).toHaveCount(0);
  await page.getByRole("link", { name: "View linked observations" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await expect(page.locator("tbody tr")).toContainText(
    "OpenShell response observation",
  );
  await expect(page.locator("tbody tr")).toContainText("HTTP 200 / 1000 ms");
  await expect(page.locator("tbody tr")).toContainText("Not a decision");
  await page.locator("tbody tr").click();
  await expect(
    page.getByRole("heading", {
      name: "OpenShell response observation",
      exact: true,
    }),
  ).toBeVisible();
  await page.getByRole("link", { name: "View authorization" }).click();
  await expect(page).toHaveURL(new RegExp(authorization.auditRecordId));
});

for (const width of [1440, 390]) {
  test(`OpenShell response capture and status remain observation-only at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`/audit-records/${response.auditRecordId}`);
    await expect(page.getByText("Not a decision", { exact: true })).toHaveCount(
      2,
    );
    await expect(
      page.getByText("Execution not observed", { exact: true }),
    ).toHaveCount(2);
    await expect(page.getByText("200", { exact: true })).toBeVisible();
    await expect(page.getByText("1000", { exact: true })).toBeVisible();
    await page.screenshot({
      path: `test-results/openshell-response-${width}.png`,
      fullPage: true,
    });
    await page
      .getByText(response.middlewareResponseObservation.terminal, {
        exact: true,
      })
      .scrollIntoViewIfNeeded();
    await page.screenshot({
      path: `test-results/openshell-response-facts-${width}.png`,
      fullPage: true,
    });
    await page.getByRole("tab", { name: "Captures" }).click();
    await expect(
      page.getByRole("heading", {
        name: "OpenShell response capture",
        exact: true,
      }),
    ).toBeVisible();
    await expect(page.getByText("reply", { exact: true })).toBeVisible();
    await expect(page.getByText("Modified form", { exact: true })).toHaveCount(
      0,
    );
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  });
}

test("headers-only upstream status is visible without inventing response content", async ({
  page,
}) => {
  await page.route(`**/v1/audit-records/${response.auditRecordId}`, (route) =>
    route.fulfill({
      json: {
        ...response,
        middlewareResponseObservation: {
          ...response.middlewareResponseObservation,
          statusCode: 503,
          terminal: "stream_error",
          bodyObserved: false,
          streamComplete: false,
          responseForm: undefined,
        },
      },
    }),
  );
  await page.goto(`/audit-records/${response.auditRecordId}`);
  await expect(page.getByText("503", { exact: true })).toBeVisible();
  await expect(page.getByText("stream_error", { exact: true })).toBeVisible();
  await page.getByRole("tab", { name: "Captures" }).click();
  await expect(
    page.getByRole("heading", {
      name: "OpenShell response capture",
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByText("reply", { exact: true })).toHaveCount(0);
});

test("flow explorer distinguishes OpenShell authorization and response evidence", async ({
  page,
}) => {
  await page.goto(`/audit-flows/${authorization.traceId}`);
  for (const record of [authorization, response]) {
    const item = page.getByRole("button", {
      name: `Inspect audit record ${record.auditRecordId}`,
      exact: true,
    });
    await expect(item).toContainText(
      record.middlewareAuthorization
        ? "OpenShell request authorization"
        : "OpenShell response observation",
    );
    await expect(item).toContainText("Execution not observed");
    await expect(item).toContainText("POST https://tool.example:443/rpc");
    await expect(item).not.toContainText("Upstream completed");
  }
});
