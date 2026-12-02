import type { Invitation, Member, Role } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Badge } from "@hoard/ui/components/ui/badge";
import { Button } from "@hoard/ui/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@hoard/ui/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@hoard/ui/components/ui/dropdown-menu";
import { Field, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@hoard/ui/components/ui/table";
import { relativeTime } from "@hoard/ui/lib/format";
import { humanError } from "@hoard/ui/lib/human-error";
import { useLiveQuery } from "@tanstack/react-db";
import { useMutation, useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { MoreHorizontal, UserPlus } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { PageHeader } from "@/components/page-header";
import { configQuery, hoard, meQuery } from "@/lib/hoard";
import { toastOnFailure, useActiveMembership, useLive } from "@/lib/live";

export const Route = createFileRoute("/app/members")({
  component: Members,
});

function Members() {
  const me = useQuery(meQuery);
  const isAdmin = useActiveMembership()?.role === "admin";
  const { members: collection } = useLive();
  const members = useLiveQuery((q) => q.from({ m: collection }).orderBy(({ m }) => m.createdAt, "asc"));

  return (
    <>
      <PageHeader
        title="Members"
        description="People in this organization. Admins manage members, invitations and settings."
        actions={isAdmin ? <InviteDialog /> : null}
      />
      {members.isLoadingError ? (
        <p className="text-sm text-muted-foreground">Members could not be loaded. Refresh to retry.</p>
      ) : !members.isReady ? (
        <Skeleton className="h-48 w-full" />
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>Joined</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {members.data.map((m) => (
                <MemberRow key={m.id} member={m} isAdmin={isAdmin} isSelf={m.userId === me.data?.user?.id} />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {isAdmin ? <PendingInvitations /> : null}
    </>
  );
}

function MemberRow({ member, isAdmin, isSelf }: { member: Member; isAdmin: boolean; isSelf: boolean }) {
  const { members } = useLive();
  // Role changes and removing others are optimistic: the row changes now and
  // rolls back if the server refuses (e.g. demoting the last admin).
  const setRole = (role: Role) =>
    toastOnFailure(
      members.update(member.id, (d) => {
        d.role = role;
      }),
    );
  const remove = () => toastOnFailure(members.delete(member.id));
  // Leaving ends this principal's access to the org, so there is no row to
  // confirm on the feed: leave, then reload into whatever org remains.
  const leave = useMutation({
    mutationFn: () => hoard.org.removeMember(member.userId),
    onSuccess: () => window.location.assign("/app"),
    onError: (err) => toast.error(humanError(err)),
  });
  const busy = leave.isPending;

  return (
    <TableRow>
      <TableCell>
        <div className="font-medium">
          {member.name} {isSelf ? <span className="text-muted-foreground">(you)</span> : null}
        </div>
        <div className="text-xs text-muted-foreground">{member.email}</div>
      </TableCell>
      <TableCell>
        <Badge variant={member.role === "admin" ? "default" : "secondary"}>{member.role}</Badge>
      </TableCell>
      <TableCell className="text-muted-foreground">{relativeTime(member.createdAt)}</TableCell>
      <TableCell>
        {isAdmin || isSelf ? (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon-sm" disabled={busy} aria-label={`Actions for ${member.name}`}>
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {isAdmin ? (
                <DropdownMenuItem onSelect={() => setRole(member.role === "admin" ? "member" : "admin")}>
                  {member.role === "admin" ? "Make member" : "Make admin"}
                </DropdownMenuItem>
              ) : null}
              {isAdmin ? <DropdownMenuSeparator /> : null}
              <DropdownMenuItem variant="destructive" onSelect={() => (isSelf ? leave.mutate() : remove())}>
                {isSelf ? "Leave organization" : "Remove from organization"}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null}
      </TableCell>
    </TableRow>
  );
}

function InviteDialog() {
  const [open, setOpen] = useState(false);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<Role>("member");
  const [created, setCreated] = useState<Invitation | null>(null);

  const config = useQuery(configQuery);
  const [emailed, setEmailed] = useState(false);

  const invite = useMutation({
    // Not optimistic: the link and its id come from the server. The pending
    // list picks the row up from the live feed.
    mutationFn: () => hoard.org.invite({ email, role }),
    onSuccess: (res) => {
      setCreated(res.invitation);
      setEmailed(res.emailed);
    },
  });

  function reset(next: boolean) {
    setOpen(next);
    if (!next) {
      setEmail("");
      setRole("member");
      setCreated(null);
      setEmailed(false);
      invite.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={reset}>
      <DialogTrigger asChild>
        <Button>
          <UserPlus />
          Invite member
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{created ? "Share this invite link" : "Invite a member"}</DialogTitle>
          <DialogDescription>
            {created
              ? emailed
                ? `We emailed this link to ${created.email}. You can also share it directly. It works once and expires in 7 days.`
                : `Send this link to ${created.email}. It works once and expires in 7 days.`
              : config.data?.mailEnabled
                ? "We'll email the invite and give you a link to share too."
                : "Hoard doesn't send email. You'll get a link to share."}
          </DialogDescription>
        </DialogHeader>
        {created ? (
          <div className="flex items-center gap-2">
            <Input readOnly value={created.url} aria-label="Invite link" onFocus={(e) => e.currentTarget.select()} />
            <CopyButton text={created.url} />
          </div>
        ) : (
          <form
            id="invite-form"
            onSubmit={(e) => {
              e.preventDefault();
              invite.mutate();
            }}
          >
            <FieldGroup>
              {invite.isError ? (
                <Alert variant="destructive">
                  <AlertDescription>{humanError(invite.error)}</AlertDescription>
                </Alert>
              ) : null}
              <Field>
                <FieldLabel htmlFor="invite-email">Email</FieldLabel>
                <Input
                  id="invite-email"
                  type="email"
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="invite-role">Role</FieldLabel>
                <Select value={role} onValueChange={(v) => setRole(v as Role)}>
                  <SelectTrigger id="invite-role" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="member">Member</SelectItem>
                    <SelectItem value="admin">Admin</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
            </FieldGroup>
          </form>
        )}
        <DialogFooter>
          {created ? (
            <Button onClick={() => reset(false)}>Done</Button>
          ) : (
            <Button type="submit" form="invite-form" disabled={invite.isPending}>
              {invite.isPending ? "Creating link…" : "Create invite link"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Live: an invitation leaves this list the moment the invitee accepts it in
 * their own browser, or another admin revokes it.
 */
function PendingInvitations() {
  const { invitations } = useLive();
  const pending = useLiveQuery((q) => q.from({ i: invitations }).orderBy(({ i }) => i.createdAt, "desc"));
  // Expiry involves no write, so the feed can't announce it; hide what had
  // expired when the page opened (invitations last 7 days).
  const [openedAt] = useState(() => Date.now());
  const list = (pending.data ?? []).filter((i) => i.expiresAt > openedAt);
  if (!pending.isReady || list.length === 0) return null;

  return (
    <section className="space-y-3" aria-labelledby="pending-invites">
      <h2 id="pending-invites" className="text-lg font-semibold tracking-tight">
        Pending invitations
      </h2>
      <div className="rounded-lg border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Email</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>Expires</TableHead>
              <TableHead className="text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.map((inv) => (
              <TableRow key={inv.id}>
                <TableCell className="font-medium">{inv.email}</TableCell>
                <TableCell>
                  <Badge variant="outline">{inv.role}</Badge>
                </TableCell>
                <TableCell className="text-muted-foreground">{relativeTime(inv.expiresAt)}</TableCell>
                <TableCell className="space-x-2 text-right">
                  <CopyButton text={inv.url} label="Copy link" />
                  <Button variant="ghost" size="sm" onClick={() => toastOnFailure(invitations.delete(inv.id))}>
                    Revoke
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </section>
  );
}
