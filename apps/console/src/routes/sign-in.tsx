import { AuthShell } from "@/components/auth-shell";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { hoard, principalChanged } from "@/lib/hoard";
import { humanError } from "@/lib/human-error";
import { safeReturnPath } from "@/lib/return-path";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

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
        className="grid gap-5"
        onSubmit={(e) => {
          e.preventDefault();
          signIn.mutate();
        }}
      >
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
        <div className="grid gap-2">
          <Label htmlFor="email">Email</Label>
          <Input
            id="email"
            type="email"
            autoComplete="email"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="password">Password</Label>
          <Input
            id="password"
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>
        <Button type="submit" disabled={signIn.isPending}>
          {signIn.isPending ? "Signing in…" : "Sign in"}
        </Button>
      </form>
    </AuthShell>
  );
}
