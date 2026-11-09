/*
 * Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
 * SPDX-License-Identifier: Apache-2.0
 */

import { useState } from "react";
import {
  Activity,
  Ban,
  CheckCircle2,
  RefreshCw,
  ShieldAlert,
} from "lucide-react";
import {
  Area,
  AreaChart,
  CartesianGrid,
  Cell,
  Pie,
  PieChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { ApiStateHandler } from "@/components/api-state-handler";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Tooltip as UiTooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { useMetrics, type MetricsWindow } from "@/queries/metrics";
import { formatTimestamp } from "@/types/api/audit";
import type { Metrics } from "@/types/api/metrics";
import { toast } from "sonner";

const palette: Record<string, string> = {
  allowed: "#22c7a5",
  blocked: "#e2415b",
  degraded: "#fbbf24",
  unsupported: "#8b99aa",
  unspecified: "#55738f",
};

function metricValue(
  metrics: Metrics,
  group: "outcomes" | "dispositions",
  value: string,
) {
  return metrics[group].find((item) => item.value === value)?.count ?? 0;
}

function StatCard({
  label,
  value,
  icon: Icon,
  hint,
  tone,
}: {
  label: string;
  value: number;
  icon: typeof Activity;
  hint: string;
  tone: "cyan" | "emerald" | "red" | "amber";
}) {
  const styles = {
    cyan: {
      icon: "border-cyan-400/25 bg-cyan-400/10 text-cyan-200",
      value: "text-cyan-50",
    },
    emerald: {
      icon: "border-emerald-400/25 bg-emerald-400/10 text-emerald-200",
      value: "text-emerald-50",
    },
    red: {
      icon: "border-red-400/25 bg-red-400/10 text-red-200",
      value: "text-red-50",
    },
    amber: {
      icon: "border-amber-400/25 bg-amber-400/10 text-amber-200",
      value: "text-amber-50",
    },
  }[tone];

  return (
    <Card className="min-w-0 gap-0 py-5">
      <CardContent className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-3 px-5 py-0">
        <div>
          <p className="text-sm font-medium text-muted-foreground">{label}</p>
          <p
            className={`mt-2 text-3xl font-semibold tabular-nums ${styles.value}`}
          >
            {value.toLocaleString()}
          </p>
          <p className="mt-2 text-xs text-muted-foreground">{hint}</p>
        </div>
        <span className={`rounded-lg border p-2.5 ${styles.icon}`}>
          <Icon className="h-5 w-5" />
        </span>
      </CardContent>
    </Card>
  );
}

export function DashboardPage() {
  const [window, setWindow] = useState<MetricsWindow>("24h");
  const [isRefreshing, setIsRefreshing] = useState(false);
  const metricsQuery = useMetrics(window);
  const metrics = metricsQuery.data;
  const chart =
    metrics?.timeline.map((point) => ({
      ...point,
      label: new Date(point.start).toLocaleString(
        [],
        window.endsWith("h")
          ? { hour: "2-digit", minute: "2-digit" }
          : { month: "short", day: "numeric" },
      ),
    })) ?? [];
  const outcomeChart = metrics?.outcomes.filter((item) => item.count > 0) ?? [];
  const outcomeTotal = outcomeChart.reduce(
    (total, item) => total + item.count,
    0,
  );

  const handleRefresh = async () => {
    setIsRefreshing(true);
    try {
      const result = await metricsQuery.refetch();
      if (result.error) {
        toast.error("Failed to refresh dashboard");
        return;
      }
      toast.success("Dashboard refreshed");
    } catch {
      toast.error("Failed to refresh dashboard");
    } finally {
      setIsRefreshing(false);
    }
  };

  return (
    <div className="space-y-6 capitalize">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold">Dashboard</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Persisted audit records
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Tabs
            value={window}
            onValueChange={(value) => setWindow(value as MetricsWindow)}
          >
            <TabsList aria-label="Metrics period">
              <TabsTrigger value="1h" aria-label="Last hour">
                1h
              </TabsTrigger>
              <TabsTrigger value="12h" aria-label="Last 12 hours">
                12h
              </TabsTrigger>
              <TabsTrigger value="24h" aria-label="Last 24 hours">
                24h
              </TabsTrigger>
              <TabsTrigger value="3d" aria-label="Last 3 days">
                3d
              </TabsTrigger>
              <TabsTrigger value="7d" aria-label="Last 7 days">
                7d
              </TabsTrigger>
            </TabsList>
          </Tabs>
          <UiTooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                aria-label="Refresh dashboard"
                onClick={() => void handleRefresh()}
                disabled={isRefreshing || metricsQuery.isPending}
                className="cursor-pointer"
              >
                <RefreshCw
                  className={`h-4 w-4 ${isRefreshing ? "animate-spin" : ""}`}
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              <p>Refresh</p>
            </TooltipContent>
          </UiTooltip>
        </div>
      </div>

      {metricsQuery.isPending && (
        <p role="status" className="text-sm text-muted-foreground">
          Loading metrics
        </p>
      )}
      <ApiStateHandler
        isLoading={metricsQuery.isPending}
        isError={metricsQuery.isError}
        error={metricsQuery.error}
        errorTitle="Dashboard unavailable"
        onRetry={() => void handleRefresh()}
        isRetrying={isRefreshing}
      >
        {metrics && (
          <>
            <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
              <StatCard
                label="Observed records"
                value={metrics.observedRecords}
                icon={Activity}
                hint={`Persisted in the last ${window}`}
                tone="cyan"
              />
              <StatCard
                label="Allowed"
                value={metricValue(metrics, "outcomes", "allowed")}
                icon={CheckCircle2}
                hint="Applied outcome"
                tone="emerald"
              />
              <StatCard
                label="Blocked"
                value={metricValue(metrics, "outcomes", "blocked")}
                icon={Ban}
                hint="Applied outcome"
                tone="red"
              />
              <StatCard
                label="Degraded"
                value={metricValue(metrics, "outcomes", "degraded")}
                icon={ShieldAlert}
                hint="Includes CF and local failures"
                tone="amber"
              />
            </div>
            <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(280px,1fr)]">
              <Card className="gap-0 py-0">
                <CardHeader className="flex flex-row items-start justify-between space-y-0 px-5 pt-5 pb-3">
                  <div className="flex items-start gap-3">
                    <span className="rounded-lg border border-cyan-400/20 bg-cyan-400/10 p-2 text-cyan-200">
                      <Activity className="h-4 w-4" />
                    </span>
                    <div>
                      <CardTitle className="text-base font-medium">
                        Record volume
                      </CardTitle>
                      <CardDescription className="mt-1">
                        Items recorded over the selected period
                      </CardDescription>
                    </div>
                  </div>
                  <span className="rounded-md border border-border bg-muted/30 px-2 py-1 font-mono text-xs text-muted-foreground">
                    {window}
                  </span>
                </CardHeader>
                <CardContent className="h-64 px-5 pb-5">
                  {metrics.observedRecords === 0 ? (
                    <div className="flex h-full flex-col items-center justify-center gap-3 text-muted-foreground">
                      <Activity
                        className="h-8 w-8 opacity-40"
                        aria-hidden="true"
                      />
                      <p className="text-sm">No records in this period</p>
                    </div>
                  ) : (
                    <ResponsiveContainer width="100%" height="100%">
                      <AreaChart
                        data={chart}
                        margin={{ top: 8, right: 8, left: -22, bottom: 0 }}
                      >
                        <defs>
                          <linearGradient
                            id="volume-fill"
                            x1="0"
                            y1="0"
                            x2="0"
                            y2="1"
                          >
                            <stop
                              offset="0%"
                              stopColor="#00bceb"
                              stopOpacity={0.35}
                            />
                            <stop
                              offset="100%"
                              stopColor="#00bceb"
                              stopOpacity={0}
                            />
                          </linearGradient>
                        </defs>
                        <CartesianGrid
                          stroke="rgba(255,255,255,.07)"
                          vertical={false}
                        />
                        <XAxis
                          dataKey="label"
                          stroke="#7890a8"
                          tickLine={false}
                          axisLine={false}
                          minTickGap={20}
                          fontSize={11}
                        />
                        <YAxis
                          stroke="#7890a8"
                          tickLine={false}
                          axisLine={false}
                          allowDecimals={false}
                          fontSize={11}
                        />
                        <Tooltip
                          contentStyle={{
                            background: "#0c1b35",
                            border: "1px solid rgba(255,255,255,.12)",
                            borderRadius: 8,
                          }}
                        />
                        <Area
                          dataKey="count"
                          type="monotone"
                          stroke="#00bceb"
                          strokeWidth={2}
                          fill="url(#volume-fill)"
                        />
                      </AreaChart>
                    </ResponsiveContainer>
                  )}
                </CardContent>
              </Card>
              <Card className="gap-0 py-0">
                <CardHeader className="px-5 pt-5 pb-3">
                  <div className="flex items-start gap-3">
                    <span className="rounded-lg border border-violet-400/20 bg-violet-400/10 p-2 text-violet-200">
                      <CheckCircle2 className="h-4 w-4" />
                    </span>
                    <div>
                      <CardTitle className="text-base font-medium">
                        Applied outcomes
                      </CardTitle>
                      <CardDescription className="mt-1">
                        Final results persisted by the controller
                      </CardDescription>
                    </div>
                  </div>
                </CardHeader>
                <CardContent className="h-64 px-5 pb-5">
                  {outcomeChart.length ? (
                    <div className="flex h-full items-center justify-center gap-3">
                      <div className="relative h-[148px] w-[148px] shrink-0">
                        <div className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center">
                          <span
                            className="max-w-[92px] truncate text-center text-2xl font-bold tabular-nums"
                            aria-label={`${outcomeTotal.toLocaleString()} total records`}
                            title={`${outcomeTotal.toLocaleString()} total records`}
                          >
                            {Intl.NumberFormat(undefined, {
                              notation: "compact",
                              maximumFractionDigits: 1,
                            }).format(outcomeTotal)}
                          </span>
                        </div>
                        <ResponsiveContainer width="100%" height="100%">
                          <PieChart>
                            <Pie
                              data={outcomeChart}
                              dataKey="count"
                              nameKey="value"
                              innerRadius={56}
                              outerRadius={68}
                              paddingAngle={outcomeChart.length > 1 ? 3 : 0}
                            >
                              {outcomeChart.map((item) => (
                                <Cell
                                  key={item.value}
                                  fill={palette[item.value] || "#00bceb"}
                                  stroke="none"
                                />
                              ))}
                            </Pie>
                            <Tooltip
                              contentStyle={{
                                background: "#0c1b35",
                                border: "1px solid rgba(255,255,255,.12)",
                                borderRadius: 8,
                                color: "#f1f5f9",
                              }}
                              itemStyle={{ color: "#f1f5f9" }}
                              labelStyle={{ color: "#f1f5f9" }}
                            />
                          </PieChart>
                        </ResponsiveContainer>
                      </div>
                      <div className="flex min-w-0 flex-col gap-3">
                        {outcomeChart.map((item) => (
                          <div
                            key={item.value}
                            className="flex items-center gap-2.5"
                          >
                            <i
                              className="h-2.5 w-2.5 shrink-0 rounded-full"
                              style={{
                                background: palette[item.value] || "#00bceb",
                              }}
                            />
                            <div className="min-w-0">
                              <span className="text-sm font-medium capitalize text-slate-100">
                                {item.value}
                              </span>
                              <p className="mt-1 whitespace-nowrap text-xs text-muted-foreground tabular-nums">
                                {item.count.toLocaleString()}{" "}
                                {item.count === 1 ? "record" : "records"} ·{" "}
                                {Math.round((item.count / outcomeTotal) * 100)}%
                              </p>
                            </div>
                          </div>
                        ))}
                      </div>
                    </div>
                  ) : (
                    <div className="flex h-full flex-col items-center justify-center gap-3 text-muted-foreground">
                      <CheckCircle2
                        className="h-8 w-8 opacity-40"
                        aria-hidden="true"
                      />
                      <p className="text-sm">No records in this period</p>
                    </div>
                  )}
                </CardContent>
              </Card>
            </div>
            <p className="text-xs text-muted-foreground">
              Updated {formatTimestamp(metrics.generatedAt)}. Counts cover
              persisted records only. Journal loss or bypassed traffic is not
              represented.
            </p>
          </>
        )}
      </ApiStateHandler>
    </div>
  );
}
