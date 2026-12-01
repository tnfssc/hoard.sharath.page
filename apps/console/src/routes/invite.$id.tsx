import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";

import { AuthShell } from "@/components/auth-shell";
import { hoard, invitationQuery, meQuery, principalChanged } from "@/lib/hoard";

export const Route = createFileRoute("/invite/$id")({
  component: AcceptInvitation,
});

function AcceptInvitation() {
  const { id } = Route.useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const invitation = useQuery(invitationQuery(id));
  const me = useQuery(meQuery);

  const accept = useMutation({
    mutationFn: () => hoard.invitations.accept(id),
    onSuccess: async () => {
      await principalChanged(queryClient);
      await navigate({ to: "/app" });
    },
  });

  if (invitation.isPending || me.isPending) {
    return (
      <AuthShell title="Invitation">
        <div className="space-y-3" aria-busy="true">
          <Skeleton className="h-4 w-3/4" />
          <Skeleton className="h-9 w-full" />
        </div>
      </AuthShell>
    );
  }
  if (invitation.isError) {
    return (
      <AuthShell title="Invitation not found">
        <p className="text-sm text-muted-foreground">
          {humanError(invitation.error, "This invite link is invalid. Ask for a new one.")}
        </p>
      </AuthShell>
    );
  }

  const inv = invitation.data;
  const user = me.data?.user ?? null;
  const unusable = inv.status !== "pending" || inv.expired;
  const self = `/invite/${id}`;

  return (
    <AuthShell
      title={`Join ${inv.org.name}`}
      description={
        <>
          You were invited as <strong>{inv.role}</strong> for <strong>{inv.email}</strong>.
        </>
      }
    >
      {unusable ? (
        <Alert>
          <AlertDescription>
            {inv.expired
              ? "This invitation has expired. Ask for a new one."
              : "This invitation was already used or revoked."}
          </AlertDescription>
        </Alert>
      ) : !user ? (
        <div className="grid gap-2">
          <Button asChild>
            <Link to="/sign-up" search={{ invitation: id, email: inv.email, redirect: self }}>
              Create account and join
            </Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/sign-in" search={{ redirect: self }}>
              I already have an account
            </Link>
          </Button>
        </div>
      ) : user.email !== inv.email ? (
        <Alert>
          <AlertDescription>
            You're signed in as {user.email}. Sign in as {inv.email} to accept this invitation.
          </AlertDescription>
        </Alert>
      ) : (
        <div className="grid gap-3">
          {accept.isError ? (
            <Alert variant="destructive">
              <AlertDescription>{humanError(accept.error)}</AlertDescription>
            </Alert>
          ) : null}
          <Button onClick={() => accept.mutate()} disabled={accept.isPending}>
            {accept.isPending ? "Joining…" : `Join ${inv.org.name}`}
          </Button>
        </div>
      )}
    </AuthShell>
  );
}
