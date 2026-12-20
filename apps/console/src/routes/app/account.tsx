import type { AppSession } from "@hoard/sdk";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@hoard/ui/components/ui/alert-dialog";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute } from "@tanstack/react-router";
import { AppWindow, Plug } from "lucide-react";
import { useMemo } from "react";
import { toast } from "sonner";

import { ConnectionsTable, useConnectionRights } from "@/components/connectors/connections-table";
import { CreateConnectionDialog } from "@/components/connectors/create-connection-dialog";
import { DocsLink } from "@/components/docs-link";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { ACCESS_DOCS_URL } from "@/lib/apps";
import { appSessionsQuery, configQuery, hoard, meQuery } from "@/lib/hoard";
import { useActiveMembership, useLive } from "@/lib/live";

export const Route = createFileRoute("/app/account")({
  component: Account,
});

function Account() {
  const me = useQuery(meQuery);
  const appsEnabled = useQuery(configQuery).data?.appsEnabled ?? false;
  const user = me.data?.user;

  return (
    <>
      <PageHeader title="Account" description={user ? `${user.name} · ${user.email}` : "Your account."} />
      {appsEnabled ? (
        <>
          <MyConnections />
          <SignedInApps />
        </>
      ) : (
        <Card className="max-w-lg">
          <CardHeader>
            <CardTitle>{user?.name ?? "Signed in"}</CardTitle>
            <CardDescription>{user?.email}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            <Button asChild variant="outline" size="sm">
              <Link to="/app/api-keys">Manage API keys</Link>
            </Button>
            <Button asChild variant="outline" size="sm">
              <Link to="/app">Back to files</Link>
            </Button>
          </CardContent>
        </Card>
      )}
    </>
  );
}

function MyConnections() {
  const { connections } = useLive();
  const me = useQuery(meQuery);
  const org = useActiveMembership();
  const rights = useConnectionRights();
  const uid = me.data?.user?.id ?? "";
  const list = useLiveQuery((q) =>
    q
      .from({ c: connections })
      .where(({ c }) => eq(c.ownerId, uid))
      .orderBy(({ c }) => c.name, "asc"),
  );

  return (
    <Section
      title="My connections"
      description={
        <>
          Your own accounts in {org?.name ?? "this organization"}. Apps you deploy reach them as{" "}
          <code>owner:&lt;name&gt;</code>; nobody else's deployments can.
        </>
      }
      actions={<CreateConnectionDialog scope="owner" />}
    >
      {list.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Connections could not be loaded. Refresh to retry.</p>
      ) : !list.isReady ? (
        <Skeleton className="h-40 w-full" aria-label="Loading connections" />
      ) : list.data.length === 0 ? (
        <Empty className="min-h-56 border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <Plug />
            </EmptyMedia>
            <EmptyTitle>No connections of your own</EmptyTitle>
            <EmptyDescription>
              Connect GitHub, Slack or any API with your own key so the apps you deploy act as you. Shared keys are
              under <Link to="/app/connectors">Connectors</Link>.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <ConnectionsTable connections={list.data} rights={rights} />
      )}
    </Section>
  );
}

/** "Firefox on Linux" from a user agent; the raw string goes in the title. */
function device(ua: string): string {
  const browser = /Edg\//.test(ua)
    ? "Edge"
    : /Firefox\//.test(ua)
      ? "Firefox"
      : /Chrome\//.test(ua)
        ? "Chrome"
        : /Safari\//.test(ua)
          ? "Safari"
          : /curl\//.test(ua)
            ? "curl"
            : "";
  const os = /Android/.test(ua)
    ? "Android"
    : /iPhone|iPad/.test(ua)
      ? "iOS"
      : /Mac OS X/.test(ua)
        ? "macOS"
        : /Windows/.test(ua)
          ? "Windows"
          : /Linux/.test(ua)
            ? "Linux"
            : "";
  if (browser && os) return `${browser} on ${os}`;
  return browser || os || "Unknown browser";
}

function SignedInApps() {
  const sessions = useQuery(appSessionsQuery);
  const queryClient = useQueryClient();
  const { apps } = useLive();
  const appList = useLiveQuery((q) => q.from({ a: apps }));
  const ownApps = useMemo(() => new Set((appList.data ?? []).map((a) => a.id)), [appList.data]);
  const revokeAll = useMutation({
    mutationFn: () => hoard.access.revokeAllSessions(),
    onSuccess: () => toast.success("Signed out of every app."),
    onError: (err) => toast.error(humanError(err)),
    onSettled: () => queryClient.invalidateQueries({ queryKey: appSessionsQuery.queryKey }),
  });
  const list = sessions.data?.sessions ?? [];

  return (
    <Section
      title="Signed-in apps"
      description={
        <>
          Browsers signed in to protected apps with your hoard account. Each sign-in lasts 24 hours.{" "}
          <DocsLink href={ACCESS_DOCS_URL}>About app sign-in</DocsLink>
        </>
      }
      actions={
        list.length > 1 ? (
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button variant="outline" disabled={revokeAll.isPending}>
                Sign out of all apps
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Sign out of every app?</AlertDialogTitle>
                <AlertDialogDescription>
                  Every browser signed in to a protected app with your account is signed out on its next request. Your
                  console session stays.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={() => revokeAll.mutate()}>Sign out everywhere</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        ) : null
      }
    >
      {sessions.isError ? (
        <p className="text-sm text-muted-foreground">Sign-ins could not be loaded. Refresh to retry.</p>
      ) : sessions.isPending ? (
        <Skeleton className="h-32 w-full" aria-label="Loading sign-ins" />
      ) : list.length === 0 ? (
        <Empty className="min-h-48 border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <AppWindow />
            </EmptyMedia>
            <EmptyTitle>Not signed in to any app</EmptyTitle>
            <EmptyDescription>
              Opening an app protected by Access signs you in to it with this account. Those sign-ins show here.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>App</TableHead>
                <TableHead>Device</TableHead>
                <TableHead>Signed in</TableHead>
                <TableHead>Expires</TableHead>
                <TableHead className="w-24">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.map((s) => (
                <SessionRow key={s.id} session={s} linkable={ownApps.has(s.appId)} />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </Section>
  );
}

function SessionRow({ session: s, linkable }: { session: AppSession; linkable: boolean }) {
  const queryClient = useQueryClient();
  const revoke = useMutation({
    mutationFn: () => hoard.access.revokeSession(s.id),
    // The row leaves now; a refusal brings it back with the refetch.
    onMutate: () =>
      queryClient.setQueryData(appSessionsQuery.queryKey, (old) =>
        old ? { sessions: old.sessions.filter((x) => x.id !== s.id) } : old,
      ),
    onError: (err) => toast.error(humanError(err, "Could not sign out of the app.")),
    onSettled: () => queryClient.invalidateQueries({ queryKey: appSessionsQuery.queryKey }),
  });
  const name = s.appName || s.appHost || "Deleted app";

  return (
    <TableRow>
      <TableCell className="max-w-0 min-w-40 sm:max-w-none">
        {linkable ? (
          <Link
            to="/app/apps/$appId"
            params={{ appId: s.appId }}
            className="block truncate font-medium underline-offset-4 hover:underline"
          >
            {name}
          </Link>
        ) : (
          <div className="truncate font-medium">{name}</div>
        )}
        {s.appHost ? <div className="truncate font-mono text-xs text-muted-foreground">{s.appHost}</div> : null}
      </TableCell>
      <TableCell>
        <div title={s.userAgent}>{device(s.userAgent)}</div>
        {s.ip ? <div className="font-mono text-xs text-muted-foreground">{s.ip}</div> : null}
      </TableCell>
      <TableCell className="text-muted-foreground">{relativeTime(s.createdAt)}</TableCell>
      <TableCell className="text-muted-foreground">{relativeTime(s.expiresAt)}</TableCell>
      <TableCell className="text-right">
        <Button variant="ghost" size="sm" disabled={revoke.isPending} onClick={() => revoke.mutate()}>
          Sign out
        </Button>
      </TableCell>
    </TableRow>
  );
}
