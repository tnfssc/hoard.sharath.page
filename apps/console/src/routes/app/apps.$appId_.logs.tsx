import { Button } from "@hoard/ui/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { Link, createFileRoute } from "@tanstack/react-router";

import { AppTabs } from "@/components/apps/app-tabs";
import { LogsPanel } from "@/components/apps/logs-panel";
import { PageHeader } from "@/components/page-header";
import { useLive } from "@/lib/live";

// Not nested under the overview route (the trailing "_"): a sibling page
// at /app/apps/<id>/logs sharing the tab bar.
export const Route = createFileRoute("/app/apps/$appId_/logs")({
  component: AppLogs,
});

function AppLogs() {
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
        <Skeleton className="h-28 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }
  const app = found.data;
  if (!app) {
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
  return (
    <>
      <PageHeader title={app.name || app.label} description="Function logs" />
      <AppTabs appId={app.id} current="logs" />
      <LogsPanel app={app} />
    </>
  );
}
