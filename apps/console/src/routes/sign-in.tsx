import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { humanError } from "@/lib/human-error";
import { safeReturnPath } from "@/lib/return-path";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { AuthShell } from "@/components/auth-shell";
import { hoard, principalChanged } from "@/lib/hoard";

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
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  const signIn = useMutation({
    mutationFn: () => hoard.auth.signIn({ email, password }),
    onSuccess: async () => {
      await principalChanged(queryClient);
      await navigate({ href: safeReturnPath(redirect, "/app") });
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
          </Field>
          <Button type="submit" disabled={signIn.isPending}>
            {signIn.isPending ? "Signing in…" : "Sign in"}
          </Button>
        </FieldGroup>
      </form>
    </AuthShell>
  );
}
