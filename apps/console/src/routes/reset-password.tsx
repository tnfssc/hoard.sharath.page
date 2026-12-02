import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { AuthShell } from "@/components/auth-shell";
import { hoard } from "@/lib/hoard";

export const Route = createFileRoute("/reset-password")({
  component: ResetPassword,
});

/** The token rides in the fragment, which browsers never send to the server. */
function tokenFromHash(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}

function ResetPassword() {
  const navigate = useNavigate();
  // Read once, then drop it from the address bar. Keep the router's history state.
  const [token] = useState(() => {
    const t = tokenFromHash(window.location.hash);
    if (t) window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
    return t;
  });
  const [password, setPassword] = useState("");

  const reset = useMutation({
    mutationFn: () => hoard.auth.resetPassword({ token, password }),
    // Signing in again is deliberate: a reset does not sign the browser in.
    onSuccess: () => navigate({ to: "/sign-in", search: { reset: true } }),
  });

  if (!token) {
    return (
      <AuthShell title="Reset link incomplete">
        <p className="text-sm text-muted-foreground">
          Open the full link from your email. If it still doesn't work, ask for a new one.
        </p>
        <p className="mt-4 text-sm">
          <Link to="/forgot-password" className="font-medium text-foreground underline-offset-4 hover:underline">
            Request a new reset link
          </Link>
        </p>
      </AuthShell>
    );
  }

  return (
    <AuthShell
      title="Choose a new password"
      description="Your other sessions will be signed out."
      footer={
        <Link to="/sign-in" className="font-medium text-foreground underline-offset-4 hover:underline">
          Back to sign in
        </Link>
      }
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          reset.mutate();
        }}
      >
        <FieldGroup>
          {reset.isError ? (
            <Alert variant="destructive">
              <AlertDescription>{humanError(reset.error)}</AlertDescription>
            </Alert>
          ) : null}
          <Field>
            <FieldLabel htmlFor="password">New password</FieldLabel>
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
          <Button type="submit" disabled={reset.isPending}>
            {reset.isPending ? "Saving…" : "Set new password"}
          </Button>
        </FieldGroup>
      </form>
    </AuthShell>
  );
}
