import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { AuthShell } from "@/components/auth-shell";
import { configQuery, hoard, principalChanged } from "@/lib/hoard";
import { postAuthTarget } from "@/lib/navigation";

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
      // Joined an org through the invite: go straight in.
      const target = postAuthTarget(search.invitation && me.activeOrg ? "/app" : search.redirect);
      if (target.external) window.location.assign(target.href);
      else await navigate({ href: target.href });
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
          : "Deploy sites, apps and files with your team."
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
          onSubmit={(e) => {
            e.preventDefault();
            signUp.mutate();
          }}
        >
          <FieldGroup>
            {signUp.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(signUp.error)}</AlertDescription>
              </Alert>
            ) : null}
            <Field>
              <FieldLabel htmlFor="name">Name</FieldLabel>
              <Input
                id="name"
                autoComplete="name"
                required
                maxLength={100}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="email">Email</FieldLabel>
              <Input
                id="email"
                type="email"
                autoComplete="email"
                required
                readOnly={Boolean(search.invitation && search.email)}
                value={email}
                onChange={(e) => setEmail(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="password">Password</FieldLabel>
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
              <FieldDescription>At least 8 characters.</FieldDescription>
            </Field>
            <Button type="submit" disabled={signUp.isPending}>
              {signUp.isPending ? "Creating account…" : "Create account"}
            </Button>
          </FieldGroup>
        </form>
      )}
    </AuthShell>
  );
}
