/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import {
  LayoutDashboard,
  Logs,
  Menu,
  Settings,
  Workflow,
  X,
} from "lucide-react";
import { useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router-dom";
import { Toaster } from "@/components/ui/sonner";
import { Button } from "@/components/ui/button";
import { PATHS } from "@/router/paths";

const navigation = [
  { to: PATHS.dashboard, label: "Dashboard", icon: LayoutDashboard },
  { to: PATHS.auditFlows, label: "Audit flows", icon: Workflow },
  { to: PATHS.auditRecords, label: "Audit records", icon: Logs },
  { to: PATHS.settings, label: "Settings", icon: Settings },
];

export function AppLayout() {
  const [menuOpen, setMenuOpen] = useState(false);
  const location = useLocation();
  const detail = location.pathname.startsWith(`${PATHS.auditRecords}/`);

  return (
    <div className="flex h-screen flex-col overflow-hidden text-foreground">
      <header className="flex h-14 shrink-0 items-center justify-between border-b border-[rgba(255,255,255,0.07)] bg-background px-5">
        <Link
          to="/"
          aria-label="IoC Enforcement Proxy home"
          className="flex min-w-0 items-center gap-2.5"
          onClick={() => setMenuOpen(false)}
        >
          <img src="/favicon.svg" alt="" className="h-8 w-8 shrink-0" />
          <span className="truncate text-base font-semibold tracking-tight text-foreground/90">
            IoC Enforcement Proxy
          </span>
        </Link>
        <div className="flex items-center gap-2">
          <Button
            variant="ghost"
            size="icon-sm"
            className="md:hidden"
            aria-label={menuOpen ? "Close navigation" : "Open navigation"}
            onClick={() => setMenuOpen(!menuOpen)}
          >
            {menuOpen ? <X /> : <Menu />}
          </Button>
        </div>
      </header>
      <div className="flex flex-1 overflow-hidden">
        <aside
          className={`${menuOpen ? "block" : "hidden"} absolute z-20 w-full border-b border-sidebar-border bg-background p-3 md:static md:block md:w-60 md:shrink-0 md:border-b-0 md:border-r md:bg-transparent`}
        >
          <nav aria-label="Main navigation" className="space-y-1 capitalize">
            {navigation.map(({ to, label, icon: Icon }) => (
              <NavLink
                key={to}
                to={to}
                end={to === "/"}
                onClick={() => setMenuOpen(false)}
                className={({ isActive }) =>
                  `flex items-center gap-3 rounded-md px-3 py-2 text-sm transition-colors ${isActive || (to === PATHS.auditRecords && detail) ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`
                }
              >
                <Icon className="h-4 w-4" />
                {label}
              </NavLink>
            ))}
          </nav>
        </aside>
        <main id="main-content" className="min-w-0 flex-1 overflow-y-auto">
          <div className="@container/main flex flex-1 flex-col gap-2 p-4 md:p-6">
            <Outlet />
          </div>
        </main>
      </div>
      <Toaster />
    </div>
  );
}
