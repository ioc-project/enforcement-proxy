import { createBrowserRouter } from "react-router-dom";
import { AppLayout } from "@/components/app-layout";
import { DashboardPage } from "@/pages/dashboard-page";
import { AuditRecordsPage } from "@/pages/audit-records-page";
import { AuditRecordDetailPage } from "@/pages/audit-record-detail-page";
import { NotFoundPage } from "@/pages/not-found-page";
import { PATHS } from "@/router/paths";

export const router = createBrowserRouter([
  {
    path: "/",
    element: <AppLayout />,
    children: [
      { index: true, element: <DashboardPage /> },
      { path: PATHS.auditRecords, element: <AuditRecordsPage /> },
      { path: PATHS.auditRecordDetail, element: <AuditRecordDetailPage /> },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
]);
