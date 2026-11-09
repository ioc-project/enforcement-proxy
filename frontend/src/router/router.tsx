/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { createBrowserRouter } from "react-router-dom";
import { AppLayout } from "@/components/app-layout";
import { DashboardPage } from "@/pages/dashboard-page";
import { AuditRecordsPage } from "@/pages/audit-records-page";
import { AuditRecordDetailPage } from "@/pages/audit-record-detail-page";
import { NotFoundPage } from "@/pages/not-found-page";
import { AuditFlowsPage } from "@/pages/audit-flows-page";
import { AuditFlowDetailPage } from "@/pages/audit-flow-detail-page";
import { PATHS } from "@/router/paths";
import { SettingsPage } from "@/pages/settings-page";

export const router = createBrowserRouter([
  {
    path: "/",
    element: <AppLayout />,
    children: [
      { index: true, element: <DashboardPage /> },
      { path: PATHS.auditRecords, element: <AuditRecordsPage /> },
      { path: PATHS.auditRecordDetail, element: <AuditRecordDetailPage /> },
      { path: PATHS.auditFlows, element: <AuditFlowsPage /> },
      { path: PATHS.auditFlowDetail, element: <AuditFlowDetailPage /> },
      { path: PATHS.settings, element: <SettingsPage /> },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
]);
