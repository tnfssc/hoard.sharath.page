import { AuthShell } from "@/components/auth-shell";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { configQuery, hoard, principalChanged } from "@/lib/hoard";
import { humanError } from "@/lib/human-error";
import { safeReturnPath } from "@/lib/return-path";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

type Search = { redirect?: string; invitation?: string; email?: string };

export const Route = createFileRoute("/sign-up")({
  validateSearch: (search: Record<string, unknown>): Search => {
    const out: Search = {};
    for (const key of ["redirect", "invitation", "email"] as const) {
      const v = search[key];
      if (typeof v === "string") out[key] = v;
    }
    return out;
  },
  component: SignUp,
});

function SignUp() {
  const search = Route.useSearch();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const config = useQuery(configQuery);
  const [name, setName] = useState("");
  const [email, setEmail] = useState(search.email ?? "");
  const [password, setPassword] = useState("");

  const signUp = useMutation({
    mutationFn: () => hoard.auth.signUp({ name, email, password, invitationId: search.invitation }),
    onSuccess: async (me) => {
      await principalChanged(queryClient);
      await navigate({ href: safeReturnPath(search.invitation && me.activeOrg ? "/app" : search.redirect, "/app") });
    },
  });

  const bootstrap = config.data?.needsBootstrap === true;
  const inviteOnly = config.data?.signupMode === "invite" && !bootstrap && !search.invitation;

  return (
    <AuthShell
      title={bootstrap ? "Set up Hoard" : "Create your account"}
      description={
        bootstrap
          ? "This is a fresh install. The first account becomes the platform admin."
          : "Upload and share files and media with your team."
      }
      footer={
        <>
          Already have an account?{" "}
          <Link
            to="/sign-in"
            search={{ redirect: search.redirect }}
            className="font-medium text-foreground underline-offset-4 hover:underline"
          >
            Sign in
          </Link>
        </>
      }
    >
      {inviteOnly ? (
        <Alert>
          <AlertDescription>
            Sign-up on this server is by invitation only. Ask an organization admin for an invite link.
          </AlertDescription>
        </Alert>
      ) : (
        <form
          className="grid gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            signUp.mutate();
          }}
        >
          {signUp.isError ? (
            <Alert variant="destructive">
              <AlertDescription>{humanError(signUp.error)}</AlertDescription>
            </Alert>
          ) : null}
          <div className="grid gap-2">
            <Label htmlFor="name">Name</Label>
            <Input
              id="name"
              autoComplete="name"
              required
              maxLength={100}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="email">Email</Label>
            <Input
              id="email"
              type="email"
              autoComplete="email"
              required
              readOnly={Boolean(search.invitation && search.email)}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="password">Password</Label>
            <Input
              id="password"
              type="password"
              autoComplete="new-password"
              required
              minLength={8}
              maxLength={256}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            <p className="text-xs text-muted-foreground">At least 8 characters.</p>
          </div>
          <Button type="submit" disabled={signUp.isPending}>
            {signUp.isPending ? "Creating account…" : "Create account"}
          </Button>
        </form>
      )}
    </AuthShell>
  );
}
