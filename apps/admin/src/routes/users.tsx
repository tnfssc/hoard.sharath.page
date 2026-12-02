import type { AdminUser } from "@hoard/sdk";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Button } from "@hoard/ui/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { relativeTime } from "@hoard/ui/lib/format";
import { useLiveQuery } from "@tanstack/react-db";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { MoreHorizontal } from "lucide-react";
import { useState } from "react";

import { ResetPasswordDialog } from "@/components/reset-password-dialog";
import { meQuery } from "@/lib/hoard";
import { toastOnFailure, useLive } from "@/lib/live";

export const Route = createFileRoute("/users")({
  component: Users,
});

function Users() {
  const { users: collection } = useLive();
  // Live: sign-ups, joins and other admins' bans show without a reload.
  const users = useLiveQuery((q) => q.from({ u: collection }).orderBy(({ u }) => u.createdAt, "asc"));
  const me = useQuery(meQuery);

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Users</h1>
        <p className="text-sm text-muted-foreground">
          Ban accounts or grant platform admin. Banning signs the user out everywhere.
        </p>
      </div>
      {users.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Users could not be loaded. Refresh to retry.</p>
      ) : !users.isReady ? (
        <Skeleton className="h-64 w-full" />
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>User</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="text-right">Orgs</TableHead>
                <TableHead>Joined</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {users.data.map((u) => (
                <UserRow key={u.id} user={u} isSelf={u.id === me.data?.user?.id} />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

function UserRow({ user, isSelf }: { user: AdminUser; isSelf: boolean }) {
  const { users } = useLive();
  // Optimistic: the badge flips now, rolls back if the server refuses.
  const update = (fn: (draft: AdminUser) => void) => toastOnFailure(users.update(user.id, fn));
  const banned = user.bannedAt !== null;
  const [resetOpen, setResetOpen] = useState(false);

  return (
    <TableRow>
      <TableCell>
        <div className="font-medium">
          {user.name} {isSelf ? <span className="text-muted-foreground">(you)</span> : null}
        </div>
        <div className="text-xs text-muted-foreground">{user.email}</div>
      </TableCell>
      <TableCell className="space-x-1">
        {user.platformAdmin ? <Badge>{user.adminViaEnv ? "admin (env)" : "admin"}</Badge> : null}
        {banned ? <Badge variant="destructive">banned</Badge> : null}
        {!user.platformAdmin && !banned ? <Badge variant="secondary">active</Badge> : null}
      </TableCell>
      <TableCell className="text-right tabular-nums">{user.orgs}</TableCell>
      <TableCell className="text-muted-foreground">{relativeTime(user.createdAt)}</TableCell>
      <TableCell>
        {isSelf ? null : (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${user.name}`}>
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                disabled={user.adminViaEnv}
                onSelect={() =>
                  update((d) => {
                    d.platformAdmin = !user.platformAdmin;
                  })
                }
              >
                {user.platformAdmin ? "Remove platform admin" : "Make platform admin"}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem disabled={banned} onSelect={() => setResetOpen(true)}>
                Reset password…
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant={banned ? "default" : "destructive"}
                onSelect={() =>
                  update((d) => {
                    d.bannedAt = banned ? null : Date.now();
                  })
                }
              >
                {banned ? "Unban" : "Ban"}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        {isSelf ? null : <ResetPasswordDialog user={user} open={resetOpen} onOpenChange={setResetOpen} />}
      </TableCell>
    </TableRow>
  );
}
