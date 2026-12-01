import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Field, FieldDescription, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { Skeleton } from "@hoard/ui/components/ui/skeleton";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";
import { toast } from "sonner";

import { AccessPolicyEditor } from "@/components/access-policy-editor";
import { PageHeader } from "@/components/page-header";
import { hoard, orgPolicyQuery } from "@/lib/hoard";
import { useActiveMembership, useLive } from "@/lib/live";

export const Route = createFileRoute("/app/settings")({
  component: Settings,
});

function Settings() {
  const org = useActiveMembership();
  const isAdmin = org?.role === "admin";
  return (
    <>
      <PageHeader
        title="Settings"
        description={
          isAdmin ? "Organization-wide settings." : "Organization-wide settings. Only org admins change them."
        }
      />
      <div className="grid items-start gap-6 lg:grid-cols-2">
        {org ? (
          <OrgName key={org.name} name={org.name} slug={org.slug} canEdit={isAdmin} />
        ) : (
          <Skeleton className="h-48" />
        )}
        <DefaultAccess canEdit={isAdmin} />
      </div>
    </>
  );
}

function OrgName({ name: stored, slug, canEdit }: { name: string; slug: string; canEdit: boolean }) {
  const [name, setName] = useState(stored);
  const { myOrgs } = useLive();
  const queryClient = useQueryClient();
  const rename = useMutation({
    mutationFn: async () => {
      const res = await hoard.org.rename(name.trim());
      await myOrgs.utils.awaitTxId(res.txid);
    },
    onSuccess: () => {
      toast.success("Organization renamed.");
      void queryClient.invalidateQueries({ queryKey: ["me"] });
    },
  });
  const dirty = name.trim() !== stored && name.trim() !== "";

  return (
    <Card>
      <CardHeader>
        <CardTitle>Organization</CardTitle>
        <CardDescription>The name members see in the console.</CardDescription>
      </CardHeader>
      <CardContent>
        <form
          id="org-name"
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (dirty) rename.mutate();
          }}
        >
          {rename.isError ? (
            <Alert variant="destructive">
              <AlertDescription>{humanError(rename.error)}</AlertDescription>
            </Alert>
          ) : null}
          <Field>
            <FieldLabel htmlFor="org-name-input">Name</FieldLabel>
            <Input
              id="org-name-input"
              value={name}
              maxLength={100}
              disabled={!canEdit}
              onChange={(e) => setName(e.target.value)}
            />
            <FieldDescription>
              Slug <code>{slug}</code> (fixed).
            </FieldDescription>
          </Field>
        </form>
      </CardContent>
      {canEdit ? (
        <CardFooter className="justify-end">
          <Button size="sm" type="submit" form="org-name" disabled={!dirty || rename.isPending}>
            {rename.isPending ? "Saving…" : "Save name"}
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );
}

function DefaultAccess({ canEdit }: { canEdit: boolean }) {
  const policy = useQuery(orgPolicyQuery);
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: hoard.access.setOrgPolicy,
    onSuccess: (res) => {
      queryClient.setQueryData(orgPolicyQuery.queryKey, { accessPolicy: res.accessPolicy });
      toast.success("Default access saved. New apps start with it.");
    },
    onError: (err) => toast.error(humanError(err, "Could not save the default access policy.")),
  });

  if (policy.isError) {
    return (
      <p className="text-sm text-muted-foreground">The default access policy could not be loaded. Refresh to retry.</p>
    );
  }
  if (!policy.data) return <Skeleton className="h-72" aria-label="Loading default access" />;
  return (
    <AccessPolicyEditor
      key={JSON.stringify(policy.data.accessPolicy)}
      stored={policy.data.accessPolicy}
      canEdit={canEdit}
      title="Default access for new apps"
      description="New apps start with this policy. Existing apps keep theirs."
      readOnlyNote="Only org admins can change it."
      saveLabel="Save default"
      pending={save.isPending}
      onSave={(next) => save.mutate(next)}
    />
  );
}
