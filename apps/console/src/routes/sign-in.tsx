import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { AuthShell } from "@/components/auth-shell";
import { configQuery, hoard, principalChanged } from "@/lib/hoard";
import { postAuthTarget } from "@/lib/navigation";

export const Route = createFileRoute("/sign-in")({
  validateSearch: (search: Record<string, unknown>): { redirect?: string; reset?: boolean } => {
    const out: { redirect?: string; reset?: boolean } = {};
    if (typeof search.redirect === "string") out.redirect = search.redirect;
    if (search.reset === true || search.reset === "true") out.reset = true;
    return out;
  },
  component: SignIn,
});

function SignIn() {
  const { redirect, reset } = Route.useSearch();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const config = useQuery(configQuery);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  const signIn = useMutation({
    mutationFn: () => hoard.auth.signIn({ email, password }),
    onSuccess: async () => {
      await principalChanged(queryClient);
      const target = postAuthTarget(redirect);
      if (target.external) window.location.assign(target.href);
      else await navigate({ href: target.href });
    },
  });

  return (
    <AuthShell
      title="Sign in"
      description="Welcome back to Hoard."
      footer={
        <>
          No account?{" "}
          <Link
            to="/sign-up"
            search={{ redirect }}
            className="font-medium text-foreground underline-offset-4 hover:underline"
          >
            Create one
          </Link>
        </>
      }
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          signIn.mutate();
        }}
      >
        <FieldGroup>
          {reset ? (
            <Alert>
              <AlertDescription>Password updated. Sign in with your new password.</AlertDescription>
            </Alert>
          ) : null}
          {signIn.isError ? (
            <Alert variant="destructive">
              <AlertDescription>{humanError(signIn.error)}</AlertDescription>
            </Alert>
          ) : null}
          <Field>
            <FieldLabel htmlFor="email">Email</FieldLabel>
            <Input
              id="email"
              type="email"
              autoComplete="email"
              required
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="password">Password</FieldLabel>
            <Input
              id="password"
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            {config.data?.mailEnabled ? (
              <Link
                to="/forgot-password"
                search={{ redirect }}
                className="justify-self-end text-sm text-muted-foreground underline-offset-4 hover:underline"
              >
                Forgot password?
              </Link>
            ) : null}
          </Field>
          <Button type="submit" disabled={signIn.isPending}>
            {signIn.isPending ? "Signing in…" : "Sign in"}
          </Button>
        </FieldGroup>
      </form>
    </AuthShell>
  );
}
