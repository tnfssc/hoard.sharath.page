import type { AppRow, Deployment } from "@hoard/sdk";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Button } from "@hoard/ui/components/ui/button";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { formatBytes, formatNumber, relativeTime } from "@hoard/ui/lib/format";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { CircleCheck } from "lucide-react";
import { useMemo } from "react";

import { toastOnFailure, useLive } from "@/lib/live";

const SOURCE: Record<Deployment["source"], string> = {
  bundle: "Bundle upload",
  file: "File edit",
  delete: "File delete",
};

/**
 * Live: a deploy from the CLI or another tab appears here, and the active
 * marker follows the app row. Rollback is optimistic: the marker moves now
 * and moves back if the server refuses.
 */
export function DeploymentsTable({ app }: { app: AppRow }) {
  const { deployments, apps, members } = useLive();
  const list = useLiveQuery((q) =>
    q
      .from({ d: deployments })
      .where(({ d }) => eq(d.appId, app.id))
      .orderBy(({ d }) => d.createdAt, "desc"),
  );
  const people = useLiveQuery((q) => q.from({ m: members }));
  const names = useMemo(() => new Map((people.data ?? []).map((m) => [m.userId, m.name])), [people.data]);
  const active = list.data?.find((d) => d.id === app.activeDeploymentId);

  function activate(d: Deployment) {
    toastOnFailure(
      apps.update(app.id, (draft) => {
        draft.activeDeploymentId = d.id;
        draft.activeDeployment = { id: d.id, createdAt: d.createdAt, size: d.size, fileCount: d.fileCount };
      }),
      "Could not switch deployments. Try again.",
    );
  }

  return (
    <section className="space-y-3" aria-labelledby="deployments-heading">
      <h2 id="deployments-heading" className="text-lg font-semibold tracking-tight">
        Deployments
      </h2>
      {list.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Deployments could not be loaded. Refresh to retry.</p>
      ) : !list.isReady ? (
        <Skeleton className="h-32 w-full" />
      ) : list.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">Nothing deployed yet. Upload a bundle above.</p>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Deployment</TableHead>
                <TableHead>Created</TableHead>
                <TableHead className="text-right">Files</TableHead>
                <TableHead className="text-right">Size</TableHead>
                <TableHead className="w-32 text-right">
                  <span className="sr-only">Status and actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.data.map((d) => {
                const isActive = d.id === app.activeDeploymentId;
                return (
                  <TableRow key={d.id} data-state={isActive ? "selected" : undefined}>
                    <TableCell>
                      <div className="font-mono text-xs">{d.id}</div>
                      <div className="text-xs text-muted-foreground">
                        {SOURCE[d.source] ?? d.source}
                        {d.note ? ` · ${d.note}` : ""}
                      </div>
                    </TableCell>
                    <TableCell>
                      <div>{relativeTime(d.createdAt)}</div>
                      <div className="text-xs text-muted-foreground">{names.get(d.createdBy) ?? "Former member"}</div>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{formatNumber(d.fileCount)}</TableCell>
                    <TableCell className="text-right tabular-nums">{formatBytes(d.size)}</TableCell>
                    <TableCell className="text-right">
                      {isActive ? (
                        <Badge>
                          <CircleCheck aria-hidden />
                          Active
                        </Badge>
                      ) : (
                        <Button variant="outline" size="xs" onClick={() => activate(d)}>
                          {active && d.createdAt > active.createdAt ? "Activate" : "Roll back"}
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
      <p className="text-xs text-muted-foreground">
        The newest 10 inactive deployments are kept for rollback; older ones are pruned.
      </p>
    </section>
  );
}
