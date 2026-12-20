import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { hoard, principalChanged } from "@/lib/hoard";
import { humanError } from "@/lib/human-error";
import { slugFromName, slugProblem } from "@/lib/sdk";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

export const Route = createFileRoute("/app/orgs/new")({
  component: NewOrg,
});

function NewOrg() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [customSlug, setCustomSlug] = useState<string | null>(null);
  const slug = customSlug ?? slugFromName(name);
  const problem = slug ? slugProblem(slug) : null;

  const create = useMutation({
    mutationFn: () => hoard.orgs.create({ name, slug }),
    onSuccess: async () => {
      await principalChanged(queryClient);
      await navigate({ to: "/app" });
    },
  });

  return (
    <div className="mx-auto w-full max-w-lg">
      <Card>
        <CardHeader>
          <CardTitle>Create an organization</CardTitle>
          <CardDescription>Organizations own files and API keys. Invite your team after creating it.</CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="grid gap-5"
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate();
            }}
          >
            {create.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(create.error)}</AlertDescription>
              </Alert>
            ) : null}
            <div className="grid gap-2">
              <Label htmlFor="org-name">Name</Label>
              <Input id="org-name" required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="org-slug">Slug</Label>
              <Input
                id="org-slug"
                required
                value={slug}
                aria-invalid={problem ? true : undefined}
                onChange={(e) => setCustomSlug(e.target.value.toLowerCase())}
              />
              {problem ? (
                <p role="alert" className="text-xs text-destructive">
                  {problem}
                </p>
              ) : (
                <p className="text-xs text-muted-foreground">
                  Unique identifier for your organization. Can't be changed later.
                </p>
              )}
            </div>
            <Button type="submit" disabled={create.isPending || !name || Boolean(problem)}>
              {create.isPending ? "Creating…" : "Create organization"}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
