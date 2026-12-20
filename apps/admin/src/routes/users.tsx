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
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { ResetPasswordDialog } from "@/components/reset-password-dialog";
import { adminUsersQuery, hoard, meQuery } from "@/lib/hoard";

export const Route = createFileRoute("/users")({
  component: Users,
});

function Users() {
  const users = useQuery(adminUsersQuery);
  const me = useQuery(meQuery);

  return (
    <>
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Users</h1>
        <p className="text-sm text-muted-foreground">
          Ban accounts or grant platform admin. Banning signs the user out everywhere.
        </p>
      </div>
      {users.isError ? (
        <p className="text-sm text-muted-foreground">Users could not be loaded. Refresh to retry.</p>
      ) : users.isPending ? (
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
              {users.data.users.map((u) => (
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
  const queryClient = useQueryClient();
  const update = useMutation({
    mutationFn: (body: { banned?: boolean; platformAdmin?: boolean }) => hoard.admin.updateUser(user.id, body),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["admin", "users"] }),
    onError: (err) => toast.error(humanError(err)),
  });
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
          <>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  disabled={update.isPending}
                  aria-label={`Actions for ${user.name}`}
                >
                  <MoreHorizontal />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem
                  disabled={user.adminViaEnv}
                  onSelect={() => update.mutate({ platformAdmin: !user.platformAdmin })}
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
                  onSelect={() => update.mutate({ banned: !banned })}
                >
                  {banned ? "Unban" : "Ban"}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <ResetPasswordDialog user={user} open={resetOpen} onOpenChange={setResetOpen} />
          </>
        )}
      </TableCell>
    </TableRow>
  );
}
