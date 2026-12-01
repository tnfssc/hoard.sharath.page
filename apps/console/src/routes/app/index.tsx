import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { formatBytes, formatNumber, percentUsed } from "@hoard/ui/lib/format";
import { useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";

import { PageHeader } from "@/components/page-header";
import { meQuery } from "@/lib/hoard";
import { useLive } from "@/lib/live";

export const Route = createFileRoute("/app/")({
  component: Overview,
});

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
  const { usage: usageRows, quotas } = useLive();
  const usageQ = useLiveQuery((q) => q.from({ u: usageRows }).findOne());
  const quotaQ = useLiveQuery((q) => q.from({ q: quotas }).findOne());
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
            used={usage.fnRequestsToday}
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
    </>
  );
}
