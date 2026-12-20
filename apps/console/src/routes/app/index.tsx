import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { formatBytes, formatNumber, percentUsed } from "@hoard/ui/lib/format";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useMemo, useState } from "react";

import { PageHeader } from "@/components/page-header";
import { UsageCharts } from "@/components/apps/usage-chart";
import { FilesWorkspace } from "@/components/files/files-workspace";
import { lastDays, totalsByDay, utcDay } from "@/lib/apps";
import { configQuery, meQuery } from "@/lib/hoard";
import { useLive } from "@/lib/live";

export const Route = createFileRoute("/app/")({
  component: AppIndex,
});

function AppIndex() {
  const config = useQuery(configQuery);
  if (config.isPending) {
    return (
      <div className="space-y-6" aria-busy="true" aria-label="Loading">
        <Skeleton className="h-14 w-64" />
        <Skeleton className="h-44 w-full rounded-xl" />
      </div>
    );
  }
  if (!config.data?.appsEnabled) {
    return <FilesWorkspace />;
  }
  return <Overview />;
}

function Meter({
  label,
  used,
  limit,
  format,
}: {
  label: string;
  used: number;
  limit: number;
  format: (n: number) => string;
}) {
  const pct = percentUsed(used, limit);
  return (
    <Card>
      <CardHeader>
        <CardDescription>{label}</CardDescription>
        <CardTitle className="text-2xl tabular-nums">
          {format(used)} <span className="text-base font-normal text-muted-foreground">/ {format(limit)}</span>
        </CardTitle>
      </CardHeader>
      <CardContent>
        <div
          className="h-2 overflow-hidden rounded-full bg-muted"
          role="meter"
          aria-label={`${label} used`}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={pct}
        >
          <div
            className={pct >= 90 ? "h-full bg-destructive" : "h-full bg-primary"}
            style={{ width: `${pct}%`, transition: "width var(--dur-base) var(--ease)" }}
          />
        </div>
      </CardContent>
    </Card>
  );
}

function Overview() {
  const me = useQuery(meQuery);
  const org = me.data?.activeOrg;
  // Live: an admin's quota change or new usage shows without a reload.
  const { usage: usageRows, quotas, usageDaily } = useLive();
  const usageQ = useLiveQuery((q) => q.from({ u: usageRows }).findOne());
  const quotaQ = useLiveQuery((q) => q.from({ q: quotas }).findOne());
  // org_usage.fnRequestsToday isn't on the feed (it churns per request);
  // today's usage_daily rows are, throttled to about once a minute.
  const [today] = useState(() => utcDay(Date.now()));
  const todayQ = useLiveQuery((q) => q.from({ d: usageDaily }).where(({ d }) => eq(d.day, today)));
  const fnRequestsToday = todayQ.isReady
    ? todayQ.data.reduce((n, d) => n + d.requests, 0)
    : (usageQ.data?.fnRequestsToday ?? 0);
  const usage = usageQ.data;
  const limits = quotaQ.data?.limits;

  return (
    <>
      <PageHeader title={org?.name ?? "Overview"} description="Usage against this organization's quota." />
      {usageQ.isLoadingError || quotaQ.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Usage could not be loaded. Refresh to retry.</p>
      ) : !usage || !limits ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4" aria-busy="true" aria-label="Loading usage">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-32" />
          ))}
        </div>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <Meter label="Storage" used={usage.storageBytes} limit={limits.storageBytes} format={formatBytes} />
          <Meter label="Apps" used={usage.apps} limit={limits.maxApps} format={formatNumber} />
          <Meter
            label="Function requests today"
            used={fnRequestsToday}
            limit={limits.fnRequestsPerDay}
            format={formatNumber}
          />
          <Card>
            <CardHeader>
              <CardDescription>CPU time per request</CardDescription>
              <CardTitle className="text-2xl tabular-nums">{formatNumber(limits.cpuMsPerRequest)} ms</CardTitle>
            </CardHeader>
            <CardContent className="text-sm text-muted-foreground">Hard limit for each function call.</CardContent>
          </Card>
        </div>
      )}
      <OrgUsage />
    </>
  );
}

const CHART_DAYS = 14;

/** Every app's daily usage summed: the same charts as an app's page. */
function OrgUsage() {
  const { usageDaily } = useLive();
  const rows = useLiveQuery((q) => q.from({ d: usageDaily }));
  const [days] = useState(() => lastDays(CHART_DAYS));
  const totals = useMemo(() => totalsByDay(rows.data ?? [], days), [rows.data, days]);
  return (
    <section className="space-y-3" aria-labelledby="org-usage-heading">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="org-usage-heading" className="text-lg font-semibold tracking-tight">
          Usage
        </h2>
        <p className="text-xs text-muted-foreground">All apps, UTC days. Live, updated at most once a minute.</p>
      </div>
      {rows.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Usage could not be loaded. Refresh to retry.</p>
      ) : !rows.isReady ? (
        <div className="grid gap-4 md:grid-cols-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-56" />
          ))}
        </div>
      ) : (
        <UsageCharts days={totals} label="All apps" />
      )}
    </section>
  );
}
