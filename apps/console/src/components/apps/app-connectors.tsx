import type { AppRow, BindingStatus } from "@hoard/sdk";
import { Alert, AlertDescription, AlertTitle } from "@hoard/ui/components/ui/alert";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleAlert, CircleCheck } from "lucide-react";
import { useMemo } from "react";

import { DocsLink } from "@/components/docs-link";
import { Section } from "@/components/section";
import { CONNECTORS_DOCS_URL } from "@/lib/apps";
import { appConnectorsQuery } from "@/lib/hoard";
import { useLive } from "@/lib/live";

/**
 * The connectors the active deployment's hoard.json declares and whether a
 * call through each would reach its API right now. The server resolves them
 * (owner connections are the deployer's, which the viewer may not see); the
 * query refetches when the deployment, policy or any visible connection
 * changes on the feed.
 */
export function AppConnectors({ app }: { app: AppRow }) {
  const { connections } = useLive();
  const conns = useLiveQuery((q) => q.from({ c: connections }));
  const depends = useMemo(
    () =>
      JSON.stringify([
        app.activeDeploymentId,
        app.accessPolicy,
        (conns.data ?? []).map((c) => `${c.id}:${c.status}:${c.updatedAt}`).sort(),
      ]),
    [app.activeDeploymentId, app.accessPolicy, conns.data],
  );
  const status = useQuery({ ...appConnectorsQuery(app.id, depends), enabled: conns.isReady });
  const bindings = status.data?.bindings ?? [];

  if (!app.activeDeploymentId) return null;
  if (status.isSuccess && bindings.length === 0) {
    return (
      <Section title="Connectors">
        <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
          This deployment calls no other APIs. Declare connectors in <code>hoard.json</code> to give its functions
          credentials they never see. <DocsLink href={CONNECTORS_DOCS_URL}>How</DocsLink>
        </p>
      </Section>
    );
  }

  return (
    <Section
      title="Connectors"
      description={
        <>
          Declared by the active deployment's <code>hoard.json</code>, resolved now.{" "}
          <Link to="/app/connectors" className="font-medium text-foreground underline-offset-4 hover:underline">
            Manage connections
          </Link>
        </>
      }
    >
      {status.isError ? (
        <p className="text-sm text-muted-foreground">Connectors could not be checked. Refresh to retry.</p>
      ) : !status.data ? (
        <Skeleton className="h-28 w-full" aria-label="Checking connectors" />
      ) : (
        <>
          {status.data.error ? (
            <Alert variant="destructive">
              <CircleAlert />
              <AlertTitle>Every connector call fails</AlertTitle>
              <AlertDescription>{status.data.error.message}</AlertDescription>
            </Alert>
          ) : null}
          <div className="rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Binding</TableHead>
                  <TableHead>Connection</TableHead>
                  <TableHead>Rules</TableHead>
                  <TableHead>Resolves</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {bindings.map((b) => (
                  <BindingRow key={b.name} binding={b} />
                ))}
              </TableBody>
            </Table>
          </div>
        </>
      )}
    </Section>
  );
}

function BindingRow({ binding: b }: { binding: BindingStatus }) {
  const rules = [
    b.as === "viewer" ? "as each visitor" : b.as === "app" ? "as the app" : null,
    b.readOnly ? "read-only" : null,
    b.allow.length ? b.allow.join(", ") : "any path",
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <TableRow>
      <TableCell className="font-mono text-sm">env.CONNECTORS.{b.name}</TableCell>
      <TableCell className="font-mono text-sm">{b.connection}</TableCell>
      <TableCell className="max-w-64 truncate text-xs text-muted-foreground" title={rules}>
        {rules}
      </TableCell>
      <TableCell>
        {b.ok ? (
          <Badge variant="secondary">
            <CircleCheck aria-hidden />
            Yes
          </Badge>
        ) : (
          <>
            <Badge variant="destructive" title={b.error?.message}>
              <CircleAlert aria-hidden />
              {b.error?.code ?? "No"}
            </Badge>
            {b.error ? <div className="mt-1 max-w-80 text-xs text-muted-foreground">{b.error.message}</div> : null}
          </>
        )}
      </TableCell>
    </TableRow>
  );
}
