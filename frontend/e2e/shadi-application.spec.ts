/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { expect, test } from "@playwright/test";

test("shows confirmed sender application while preserving authorization-only semantics", async ({
  page,
}) => {
  const id = "d013e2dc-68ce-48ce-b85a-a23e91ac7e48";
  const record = {
    auditRecordId: id,
    recordedAt: "2026-10-20T10:00:00Z",
    traceId: "0123456789abcdef0123456789abcdef",
    spanId: "0123456789abcdef",
    returnedDisposition: "DISPOSITION_ACTION_ALLOW",
    appliedOutcome: "APPLIED_OUTCOME_ALLOWED",
    upstreamInvocation: "UPSTREAM_INVOCATION_STATE_COMPLETED",
    protocol: "a2a",
    sourceAgentId: "sender",
    destinationAgentId: "receiver",
    responseObservation: {
      authorizationRecordId: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48",
      authorization: {
        evaluationId: "evaluation",
        messageId: "message",
        sendTraceId: "0123456789abcdef0123456789abcdef",
        sendSpanId: "fedcba9876543210",
      },
      responseForm: {
        contentType: "text/plain",
        body: "cmVwbHk=",
        originalBodyBytes: "5",
      },
    },
  };
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = { apiBaseUrl: "http://127.0.0.1:8082" };
  });
  await page.route("**/v1/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith(id)) return route.fulfill({ json: record });
    if (url.pathname === "/v1/audit-records")
      return route.fulfill({ json: { records: [record], totalSize: "1" } });
    return route.fulfill({ json: {} });
  });
  await page.goto("/audit-records/" + id);
  await expect(
    page.getByRole("heading", { name: "Sender enforcement", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Allowed", { exact: true }).first(),
  ).toBeVisible();
  await expect(
    page.getByText("Completed", { exact: true }).first(),
  ).toBeVisible();
  await expect(page.getByText("Execution not observed")).toHaveCount(0);
  await page.goto("/audit-records");
  await expect(
    page.getByText("Sender enforcement", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Allowed", { exact: true }).first(),
  ).toBeVisible();
});

test("flow records distinguish sender authorization from confirmed application", async ({
  page,
}) => {
  const traceId = "0123456789abcdef0123456789abcdef";
  const authorization = {
    auditRecordId: "sender-authorization",
    traceId,
    recordedAt: "2026-10-20T10:00:00Z",
    sourceAgentId: "sender",
    destinationAgentId: "receiver",
    protocol: "a2a",
    returnedDisposition: "DISPOSITION_ACTION_ALLOW",
    appliedOutcome: "APPLIED_OUTCOME_UNSPECIFIED",
    upstreamInvocation: "UPSTREAM_INVOCATION_STATE_UNSPECIFIED",
    authorization: { evaluationId: "evaluation", messageId: "message" },
  };
  const confirmation = {
    ...authorization,
    auditRecordId: "sender-confirmation",
    authorization: undefined,
    appliedOutcome: "APPLIED_OUTCOME_ALLOWED",
    upstreamInvocation: "UPSTREAM_INVOCATION_STATE_COMPLETED",
    responseObservation: { authorizationRecordId: authorization.auditRecordId },
  };
  await page.addInitScript(() => {
    window.__IOC_ENFORCEMENT_CONFIG__ = { apiBaseUrl: "http://127.0.0.1:8082" };
  });
  await page.route("**/v1/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith("/detail"))
      return route.fulfill({
        json: {
          summary: { traceId, recordCount: "2", outcomes: { allowed: "1" } },
          connections: [],
        },
      });
    if (url.pathname.endsWith("/audit-records"))
      return route.fulfill({
        json: {
          records: [authorization, confirmation],
          totalSize: "2",
        },
      });
    return route.fulfill({ json: {} });
  });
  await page.goto("/audit-flows/" + traceId);
  const auth = page.getByRole("button", {
    name: "Inspect audit record sender-authorization",
    exact: true,
  });
  await expect(
    auth.getByText("Sender authorization", { exact: true }),
  ).toBeVisible();
  await expect(auth).not.toContainText(/Unspecified/i);
  await expect(auth).toContainText("Execution not observed");
  const applied = page.getByRole("button", {
    name: "Inspect audit record sender-confirmation",
    exact: true,
  });
  await expect(applied).toContainText("Sender enforcement");
  await expect(applied).toContainText("Allowed");
  await expect(applied).toContainText("Upstream completed");
});
