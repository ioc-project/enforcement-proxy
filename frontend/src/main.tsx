/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { createRoot } from "react-dom/client";
import { ThemeProvider } from "@/providers/theme-provider";
import { ErrorBoundary } from "@/providers/error-boundary";
import { QueryProvider } from "@/providers/query-provider";
import App from "./app";
import "./styles/globals.css";

createRoot(document.getElementById("root")!).render(
  <ErrorBoundary>
    <ThemeProvider
      attribute="class"
      defaultTheme="ioc"
      enableSystem={false}
      themes={["ioc"]}
    >
      <QueryProvider>
        <App />
      </QueryProvider>
    </ThemeProvider>
  </ErrorBoundary>,
);
