import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { formatBytes, formatNumber, relativeTime } from "@hoard/ui/lib/format";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { Link, createFileRoute } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";

import { useLive } from "@/lib/live";

export const Route = createFileRoute("/apps")({
  component: Apps,
});

const ACCESS: Record<string, string> = { public: "Public", org: "Org members", allowlist: "Allowlist" };

function hostOf(url: string): string {
  try {
    return url ? new URL(url).host : "";
  } catch {
    return "";
  }
}

function Apps() {
  const live = useLive();
  // Live join: every org's apps with their org's name.
  const apps = useLiveQuery((q) =>
    q
      .from({ a: live.apps })
      .leftJoin({ o: live.orgs }, ({ a, o }) => eq(a.orgId, o.id))
      .orderBy(({ a }) => a.createdAt, "desc"),
  );

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Apps</h1>
        <p className="text-sm text-muted-foreground">
          Every organization's apps. Storage is the active deployment plus KV; today is UTC.
        </p>
      </div>
      {apps.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Apps could not be loaded. Refresh to retry.</p>
      ) : !apps.isReady ? (
        <Skeleton className="h-64 w-full" />
      ) : apps.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">No apps yet.</p>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>App</TableHead>
                <TableHead>Organization</TableHead>
                <TableHead>Access</TableHead>
                <TableHead>Deployed</TableHead>
                <TableHead className="text-right">Storage</TableHead>
                <TableHead className="text-right">Requests today</TableHead>
                <TableHead className="text-right">Egress today</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {apps.data.map(({ a, o }) => {
                const host = hostOf(a.url);
                return (
                  <TableRow key={a.id}>
                    <TableCell>
                      <div className="font-medium">{a.name || a.label}</div>
                      {host ? (
                        <a
                          href={a.url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-1 font-mono text-xs text-muted-foreground hover:text-foreground"
                        >
                          {host}
                          <ExternalLink className="size-3" aria-hidden />
                          <span className="sr-only">(opens in a new tab)</span>
                        </a>
                      ) : (
                        <div className="font-mono text-xs text-muted-foreground">{a.label}</div>
                      )}
                    </TableCell>
                    <TableCell>
                      {o ? (
                        <Link to="/orgs" hash={o.id} className="underline-offset-4 hover:underline">
                          {o.name}
                        </Link>
                      ) : (
                        <span className="font-mono text-xs text-muted-foreground">{a.orgId}</span>
                      )}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {ACCESS[a.accessPolicy.mode] ?? a.accessPolicy.mode}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {a.activeDeployment ? relativeTime(a.activeDeployment.createdAt) : "Not deployed"}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {formatBytes((a.activeDeployment?.size ?? 0) + a.kvBytes)}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      <span
                        title={`${formatNumber(a.today.requests)} function · ${formatNumber(a.today.staticRequests)} static`}
                      >
                        {formatNumber(a.today.requests + a.today.staticRequests)}
                      </span>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{formatBytes(a.today.egressBytes)}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}
