import type { AppRow } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Button } from "@hoard/ui/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@hoard/ui/components/ui/empty";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { formatNumber, relativeTime } from "@hoard/ui/lib/format";
import { useLiveQuery } from "@tanstack/react-db";
import { Link, createFileRoute } from "@tanstack/react-router";
import { Boxes, ExternalLink, Plus } from "lucide-react";

import { AccessBadge } from "@/components/apps/access-badge";
import { CreateAppDialog } from "@/components/apps/create-app-dialog";
import { PageHeader } from "@/components/page-header";
import { CLI_DEPLOY, SKILL_URL, hostOf } from "@/lib/apps";
import { useLive } from "@/lib/live";

export const Route = createFileRoute("/app/apps/")({
  component: Apps,
});

function Apps() {
  const { apps } = useLive();
  // Live: a deploy from the CLI, a rollback or a new app elsewhere shows here.
  const list = useLiveQuery((q) => q.from({ a: apps }).orderBy(({ a }) => a.createdAt, "desc"));

  return (
    <>
      <PageHeader
        title="Apps"
        description="Static sites and functions deployed by this organization."
        actions={list.data?.length ? <CreateAppDialog /> : null}
      />
      {list.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Apps could not be loaded. Refresh to retry.</p>
      ) : !list.isReady ? (
        <Skeleton className="h-48 w-full" aria-label="Loading apps" />
      ) : list.data.length === 0 ? (
        <NoApps />
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>App</TableHead>
                <TableHead>Access</TableHead>
                <TableHead>Deployed</TableHead>
                <TableHead className="text-right">Requests today</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.data.map((app) => (
                <AppListRow key={app.id} app={app} />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

function AppListRow({ app }: { app: AppRow }) {
  const host = hostOf(app.url);
  return (
    <TableRow>
      <TableCell className="max-w-0 min-w-48 sm:max-w-none">
        <Link
          to="/app/apps/$appId"
          params={{ appId: app.id }}
          className="block truncate font-medium underline-offset-4 hover:underline"
        >
          {app.name || app.label}
        </Link>
        {host ? (
          <a
            href={app.url}
            target="_blank"
            rel="noreferrer"
            className="inline-flex max-w-full items-center gap-1 font-mono text-xs text-muted-foreground hover:text-foreground"
          >
            <span className="truncate">{host}</span>
            <ExternalLink className="size-3 shrink-0" aria-hidden />
            <span className="sr-only">(opens in a new tab)</span>
          </a>
        ) : (
          <div className="font-mono text-xs text-muted-foreground">{app.label}</div>
        )}
      </TableCell>
      <TableCell>
        <AccessBadge policy={app.accessPolicy} />
      </TableCell>
      <TableCell className="text-muted-foreground">
        {app.activeDeployment ? relativeTime(app.activeDeployment.createdAt) : "Not deployed"}
      </TableCell>
      <TableCell className="text-right tabular-nums">
        {formatNumber(app.today.requests + app.today.staticRequests)}
      </TableCell>
    </TableRow>
  );
}

function NoApps() {
  return (
    <Empty className="min-h-80 border border-dashed">
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <Boxes />
        </EmptyMedia>
        <EmptyTitle>No apps yet</EmptyTitle>
        <EmptyDescription>
          An app is a folder of static files plus optional functions in <code>api/</code>. Create one here and upload
          it, or deploy from a terminal or coding agent with an API key.
        </EmptyDescription>
      </EmptyHeader>
      <EmptyContent className="max-w-lg">
        <div className="flex w-full items-center gap-2 rounded-md border bg-muted/50 py-1 pr-1 pl-3">
          <code className="min-w-0 flex-1 truncate text-left font-mono text-xs">{CLI_DEPLOY}</code>
          <CopyButton text={CLI_DEPLOY} size="xs" variant="ghost" />
        </div>
        <div className="flex flex-wrap justify-center gap-2">
          <CreateAppDialog
            trigger={
              <Button>
                <Plus />
                New app
              </Button>
            }
          />
          <Button asChild variant="outline">
            <a href={SKILL_URL} target="_blank" rel="noreferrer">
              Agent skill
              <ExternalLink aria-hidden />
            </a>
          </Button>
        </div>
      </EmptyContent>
    </Empty>
  );
}
