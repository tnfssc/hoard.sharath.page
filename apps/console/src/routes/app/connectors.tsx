import { Button } from "@hoard/ui/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@hoard/ui/components/ui/empty";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { eq, useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { Plug } from "lucide-react";
import { useCallback } from "react";

import { ConnectionsTable, useConnectionRights } from "@/components/connectors/connections-table";
import { CreateConnectionDialog } from "@/components/connectors/create-connection-dialog";
import { OAuthClientsSection } from "@/components/connectors/oauth-clients";
import { useOAuthReturn } from "@/components/connectors/use-oauth-return";
import { DocsLink } from "@/components/docs-link";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { CONNECTORS_DOCS_URL } from "@/lib/apps";
import { parseOAuthReturn } from "@/lib/connectors";
import { meQuery } from "@/lib/hoard";
import { useActiveMembership, useLive } from "@/lib/live";

export const Route = createFileRoute("/app/connectors")({
  validateSearch: parseOAuthReturn,
  component: Connectors,
});

function Connectors() {
  const isAdmin = useActiveMembership()?.role === "admin";
  const navigate = useNavigate();
  const clear = useCallback(() => void navigate({ to: ".", search: {}, replace: true }), [navigate]);
  useOAuthReturn(Route.useSearch(), clear);

  return (
    <>
      <PageHeader
        title="Connectors"
        description={
          <>
            Credentials your apps' functions use to call other APIs. Tokens never reach app code.{" "}
            <DocsLink href={CONNECTORS_DOCS_URL}>Connectors docs</DocsLink>
          </>
        }
      />
      <OrgConnections isAdmin={isAdmin} />
      <OAuthClientsSection isAdmin={isAdmin} />
      {isAdmin ? <MembersConnections /> : null}
    </>
  );
}

function OrgConnections({ isAdmin }: { isAdmin: boolean }) {
  const { connections } = useLive();
  const rights = useConnectionRights();
  const list = useLiveQuery((q) =>
    q
      .from({ c: connections })
      .where(({ c }) => eq(c.scope, "org"))
      .orderBy(({ c }) => c.name, "asc"),
  );

  return (
    <Section
      title="Org connections"
      description={
        <>
          Shared by every app in this organization whose <code>hoard.json</code> names <code>org:&lt;name&gt;</code>.
          {isAdmin ? null : " Only org admins add or change them."} Your own accounts live under{" "}
          <Link to="/app/account" className="font-medium text-foreground underline-offset-4 hover:underline">
            My connections
          </Link>
          .
        </>
      }
      actions={isAdmin ? <CreateConnectionDialog scope="org" /> : null}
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
            <EmptyTitle>No org connections</EmptyTitle>
            <EmptyDescription>
              {isAdmin
                ? "Add an API key or token (Linear, Slack, any REST API) once; every app that declares it can call that API."
                : "An org admin adds shared API keys here. You can connect your own accounts under My connections."}
            </EmptyDescription>
          </EmptyHeader>
          {isAdmin ? null : (
            <Button asChild variant="outline">
              <Link to="/app/account">My connections</Link>
            </Button>
          )}
        </Empty>
      ) : (
        <ConnectionsTable connections={list.data} rights={rights} />
      )}
    </Section>
  );
}

/** Admins see members' own connections (metadata only) and may delete them. */
function MembersConnections() {
  const { connections } = useLive();
  const me = useQuery(meQuery);
  const rights = useConnectionRights();
  const uid = me.data?.user?.id ?? "";
  const list = useLiveQuery((q) =>
    q
      .from({ c: connections })
      .where(({ c }) => eq(c.scope, "owner"))
      .orderBy(({ c }) => c.ownerId, "asc")
      .orderBy(({ c }) => c.name, "asc"),
  );
  const others = (list.data ?? []).filter((c) => c.ownerId !== uid);

  return (
    <Section
      title="Members' connections"
      description="Accounts members connected for apps they deploy. You can delete them, never read or use them."
    >
      {list.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Connections could not be loaded. Refresh to retry.</p>
      ) : !list.isReady ? (
        <Skeleton className="h-32 w-full" />
      ) : others.length === 0 ? (
        <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">
          No member has connected an account yet.
        </p>
      ) : (
        <ConnectionsTable connections={others} rights={rights} showOwner />
      )}
    </Section>
  );
}
