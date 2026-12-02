import type { Connection } from "@hoard/sdk";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@hoard/ui/components/ui/alert-dialog";
import { Button } from "@hoard/ui/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useRouterState } from "@tanstack/react-router";
import { MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { ConnectionStatusBadge } from "@/components/connectors/connection-status";
import { ReplaceSecretDialog } from "@/components/connectors/replace-secret-dialog";
import { TestConnectionDialog } from "@/components/connectors/test-connection-dialog";
import { authSummary } from "@/lib/connectors";
import { hoard, meQuery } from "@/lib/hoard";
import { toastOnFailure, useActiveMembership, useLive } from "@/lib/live";

export interface ConnectionRights {
  /** Test, connect, replace the secret: admins for org connections, the owner for owner ones. */
  manage: (c: Connection) => boolean;
  /** Managers, plus org admins for members' connections. */
  remove: (c: Connection) => boolean;
}

/** The server's role rules (connectors-ownership); it enforces them too. */
export function useConnectionRights(): ConnectionRights {
  const me = useQuery(meQuery);
  const isAdmin = useActiveMembership()?.role === "admin";
  const uid = me.data?.user?.id;
  return {
    manage: (c) => (c.scope === "org" ? isAdmin : c.ownerId === uid),
    remove: (c) => isAdmin || (c.scope === "owner" && c.ownerId === uid),
  };
}

/** Sends the browser to the provider; the callback returns to this page. */
export function useStartOAuth() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  return useMutation({
    mutationFn: (id: string) => hoard.connectors.authorize(id, pathname),
    onSuccess: (res) => window.location.assign(res.authorizeUrl),
    onError: (err) => toast.error(humanError(err, "Could not start connecting.")),
  });
}

export function ConnectionsTable({
  connections,
  rights,
  showOwner = false,
}: {
  connections: Connection[];
  rights: ConnectionRights;
  showOwner?: boolean;
}) {
  return (
    <div className="rounded-lg border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Connection</TableHead>
            {showOwner ? <TableHead>Owner</TableHead> : null}
            <TableHead>API</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Last used</TableHead>
            <TableHead className="w-12">
              <span className="sr-only">Actions</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {connections.map((c) => (
            <ConnectionRow key={c.id} connection={c} rights={rights} showOwner={showOwner} />
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

type Open = "test" | "secret" | "delete" | null;

function ConnectionRow({
  connection: c,
  rights,
  showOwner,
}: {
  connection: Connection;
  rights: ConnectionRights;
  showOwner: boolean;
}) {
  const { connections } = useLive();
  const [open, setOpen] = useState<Open>(null);
  const connect = useStartOAuth();
  const manage = rights.manage(c);
  const remove = rights.remove(c);

  return (
    <TableRow>
      <TableCell className="max-w-0 min-w-44 sm:max-w-none">
        <div className="truncate font-mono text-sm font-medium">{c.ref}</div>
        <div className="truncate text-xs text-muted-foreground">{authSummary(c)}</div>
      </TableCell>
      {showOwner ? (
        <TableCell>
          <div className="text-sm">{c.ownerName || "Former member"}</div>
          {c.ownerEmail ? <div className="text-xs text-muted-foreground">{c.ownerEmail}</div> : null}
        </TableCell>
      ) : null}
      <TableCell className="max-w-64 truncate font-mono text-xs text-muted-foreground" title={c.baseUrl}>
        {c.baseUrl}
      </TableCell>
      <TableCell>
        <ConnectionStatusBadge status={c.status} title={c.lastError || undefined} />
        {c.status === "error" && c.lastError ? (
          <div className="mt-1 max-w-64 text-xs text-muted-foreground">{c.lastError}</div>
        ) : null}
      </TableCell>
      <TableCell className="text-muted-foreground">{c.lastUsedAt ? relativeTime(c.lastUsedAt) : "Never"}</TableCell>
      <TableCell className="text-right">
        {manage && c.kind === "oauth2" && c.status !== "ready" ? (
          <Button size="sm" className="mr-1" disabled={connect.isPending} onClick={() => connect.mutate(c.id)}>
            Connect
          </Button>
        ) : null}
        {manage || remove ? (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${c.ref}`}>
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {manage ? (
                <DropdownMenuItem disabled={c.status === "pending"} onSelect={() => setOpen("test")}>
                  Test connection
                </DropdownMenuItem>
              ) : null}
              {manage && c.kind === "oauth2" && c.status === "ready" ? (
                <DropdownMenuItem onSelect={() => connect.mutate(c.id)}>Reconnect</DropdownMenuItem>
              ) : null}
              {manage && (c.kind === "secret" || c.kind === "composio") ? (
                <DropdownMenuItem onSelect={() => setOpen("secret")}>Replace secret</DropdownMenuItem>
              ) : null}
              {remove ? (
                <>
                  {manage ? <DropdownMenuSeparator /> : null}
                  <DropdownMenuItem variant="destructive" onSelect={() => setOpen("delete")}>
                    Delete
                  </DropdownMenuItem>
                </>
              ) : null}
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null}
        {manage ? (
          <>
            <TestConnectionDialog
              connection={c}
              open={open === "test"}
              onOpenChange={(o) => setOpen(o ? "test" : null)}
            />
            {c.kind === "secret" || c.kind === "composio" ? (
              <ReplaceSecretDialog
                connection={c}
                open={open === "secret"}
                onOpenChange={(o) => setOpen(o ? "secret" : null)}
              />
            ) : null}
          </>
        ) : null}
        <AlertDialog open={open === "delete"} onOpenChange={(o) => setOpen(o ? "delete" : null)}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Delete {c.ref}?</AlertDialogTitle>
              <AlertDialogDescription>
                Apps whose hoard.json uses it fail their connector calls with connection_missing until it is recreated.
                The stored credential is erased.
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancel</AlertDialogCancel>
              <AlertDialogAction
                onClick={() => toastOnFailure(connections.delete(c.id), "Could not delete the connection.")}
              >
                Delete connection
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </TableCell>
    </TableRow>
  );
}
