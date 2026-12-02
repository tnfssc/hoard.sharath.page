import { slugFromName, slugProblem } from "@hoard/sdk";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { appHost } from "@/lib/apps";
import { configQuery, hoard, principalChanged } from "@/lib/hoard";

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
  const config = useQuery(configQuery);
  const host = appHost(config.data?.appUrlTemplate ?? "", "<app>", slug || "<slug>");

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
          <CardDescription>
            Organizations own apps, files and API keys. Invite your team after creating it.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate();
            }}
          >
            <FieldGroup>
              {create.isError ? (
                <Alert variant="destructive">
                  <AlertDescription>{humanError(create.error)}</AlertDescription>
                </Alert>
              ) : null}
              <Field>
                <FieldLabel htmlFor="org-name">Name</FieldLabel>
                <Input id="org-name" required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
              </Field>
              <Field data-invalid={problem ? true : undefined}>
                <FieldLabel htmlFor="org-slug">Slug</FieldLabel>
                <Input
                  id="org-slug"
                  required
                  value={slug}
                  aria-invalid={problem ? true : undefined}
                  onChange={(e) => setCustomSlug(e.target.value.toLowerCase())}
                />
                {problem ? (
                  <FieldError>{problem}</FieldError>
                ) : (
                  <FieldDescription>
                    {host ? (
                      <>
                        Your apps will be served at <span className="font-mono break-all text-foreground">{host}</span>
                        .{" "}
                      </>
                    ) : (
                      "Used in your apps' hostnames. "
                    )}
                    Can't be changed later.
                  </FieldDescription>
                )}
              </Field>
              <Button type="submit" disabled={create.isPending || !name || Boolean(problem)}>
                {create.isPending ? "Creating…" : "Create organization"}
              </Button>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
