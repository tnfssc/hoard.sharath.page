import type { AppRow } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@hoard/ui/components/ui/breadcrumb";
import { Button } from "@hoard/ui/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { formatBytes, relativeTime } from "@hoard/ui/lib/format";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { Link, createFileRoute } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";
import { useMemo, useState } from "react";

import { AccessBadge } from "@/components/apps/access-badge";
import { AccessPolicyCard } from "@/components/apps/access-policy-card";
import { DangerZone } from "@/components/apps/danger-zone";
import { DeployPanel } from "@/components/apps/deploy-panel";
import { DeploymentsTable } from "@/components/apps/deployments-table";
import { UsageCharts } from "@/components/apps/usage-chart";
import { PageHeader } from "@/components/page-header";
import { hostOf, lastDays, totalsByDay } from "@/lib/apps";
import { useActiveMembership, useLive } from "@/lib/live";

export const Route = createFileRoute("/app/apps/$appId")({
  component: AppDetail,
});

const CHART_DAYS = 14;

function AppDetail() {
  const { appId } = Route.useParams();
  const { apps } = useLive();
  const found = useLiveQuery((q) =>
    q
      .from({ a: apps })
      .where(({ a }) => eq(a.id, appId))
      .findOne(),
  );

  if (found.isLoadingError) {
    return <p className="text-sm text-muted-foreground">This app could not be loaded. Refresh to retry.</p>;
  }
  if (!found.isReady) {
    return (
      <div className="space-y-6" aria-busy="true" aria-label="Loading app">
        <Skeleton className="h-14 w-72" />
        <Skeleton className="h-40 w-full" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }
  if (!found.data) {
    // Deleted (maybe in another tab) or never in this org.
    return (
      <Empty className="min-h-80 border border-dashed">
        <EmptyHeader>
          <EmptyTitle>App not found</EmptyTitle>
          <EmptyDescription>It was deleted, or it belongs to another organization.</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button asChild variant="outline">
            <Link to="/app/apps">All apps</Link>
          </Button>
        </EmptyContent>
      </Empty>
    );
  }
  return <AppView app={found.data} />;
}

function AppView({ app }: { app: AppRow }) {
  const isAdmin = useActiveMembership()?.role === "admin";
  const host = hostOf(app.url);

  return (
    <>
      <Breadcrumb>
        <BreadcrumbList>
          <BreadcrumbItem>
            <BreadcrumbLink asChild>
              <Link to="/app/apps">Apps</Link>
            </BreadcrumbLink>
          </BreadcrumbItem>
          <BreadcrumbSeparator />
          <BreadcrumbItem>
            <BreadcrumbPage>{app.label}</BreadcrumbPage>
          </BreadcrumbItem>
        </BreadcrumbList>
      </Breadcrumb>
      <PageHeader
        title={app.name || app.label}
        description={
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            {host ? <span className="font-mono break-all text-foreground">{host}</span> : <span>Hosting is off</span>}
            <AccessBadge policy={app.accessPolicy} />
            <span>
              {app.activeDeployment
                ? `Deployed ${relativeTime(app.activeDeployment.createdAt)} · ${formatBytes(app.activeDeployment.size)}`
                : "Not deployed yet"}
            </span>
          </span>
        }
        actions={
          host ? (
            <>
              <CopyButton text={app.url} label="Copy URL" />
              <Button asChild size="sm">
                <a href={app.url} target="_blank" rel="noreferrer">
                  Open
                  <ExternalLink aria-hidden />
                  <span className="sr-only">(opens in a new tab)</span>
                </a>
              </Button>
            </>
          ) : null
        }
      />
      <DeployPanel appId={app.id} />
      <DeploymentsTable app={app} />
      <AppUsage appId={app.id} />
      <div className="grid gap-6 lg:grid-cols-2">
        <AccessPolicyCard key={JSON.stringify(app.accessPolicy)} app={app} canEdit={isAdmin} />
        {isAdmin ? <DangerZone app={app} /> : null}
      </div>
    </>
  );
}

function AppUsage({ appId }: { appId: string }) {
  const { usageDaily } = useLive();
  const rows = useLiveQuery((q) => q.from({ u: usageDaily }).where(({ u }) => eq(u.appId, appId)));
  // Fixed at mount; the window only moves at midnight UTC.
  const [days] = useState(() => lastDays(CHART_DAYS));
  const totals = useMemo(() => totalsByDay(rows.data ?? [], days), [rows.data, days]);

  return (
    <section className="space-y-3" aria-labelledby="usage-heading">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="usage-heading" className="text-lg font-semibold tracking-tight">
          Usage
        </h2>
        <p className="text-xs text-muted-foreground">UTC days. Live, updated at most once a minute.</p>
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
        <UsageCharts days={totals} label="This app" />
      )}
    </section>
  );
}
