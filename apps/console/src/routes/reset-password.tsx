import { AuthShell } from "@/components/auth-shell";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { hoard } from "@/lib/hoard";
import { humanError } from "@/lib/human-error";
import { useMutation } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

export const Route = createFileRoute("/reset-password")({
  component: ResetPassword,
});

function tokenFromHash(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}

function ResetPassword() {
  const navigate = useNavigate();
  const [token] = useState(() => {
    const t = tokenFromHash(window.location.hash);
    if (t) window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
    return t;
  });
  const [password, setPassword] = useState("");

  const reset = useMutation({
    mutationFn: () => hoard.auth.resetPassword({ token, password }),
    onSuccess: () => navigate({ to: "/sign-in", search: { reset: true } }),
  });

  if (!token) {
    return (
      <AuthShell title="Reset link incomplete">
        <p className="text-sm text-muted-foreground">
          Open the full reset link from your admin. If it expired, ask them to issue a new one.
        </p>
        <p className="mt-4 text-sm">
          <Link to="/sign-in" className="font-medium text-foreground underline-offset-4 hover:underline">
            Back to sign in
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
        className="grid gap-5"
        onSubmit={(e) => {
          e.preventDefault();
          reset.mutate();
        }}
      >
        {reset.isError ? (
          <Alert variant="destructive">
            <AlertDescription>{humanError(reset.error)}</AlertDescription>
          </Alert>
        ) : null}
        <div className="grid gap-2">
          <Label htmlFor="password">New password</Label>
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
        <Button type="submit" disabled={reset.isPending}>
          {reset.isPending ? "Saving…" : "Set new password"}
        </Button>
      </form>
    </AuthShell>
  );
}
