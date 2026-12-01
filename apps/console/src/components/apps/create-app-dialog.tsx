import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@hoard/ui/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";

import { labelProblem } from "@/lib/apps";
import { configQuery, hoard } from "@/lib/hoard";
import { useLive } from "@/lib/live";

/**
 * Not optimistic: an empty label means the server picks a random one, and
 * labels are unique across the whole instance. Once the feed has the new row
 * the detail page opens with it.
 */
export function CreateAppDialog({ trigger }: { trigger?: React.ReactNode }) {
  const [open, setOpen] = useState(false);
  const [label, setLabel] = useState("");
  const [name, setName] = useState("");
  const [touched, setTouched] = useState(false);
  const config = useQuery(configQuery);
  const { apps } = useLive();
  const navigate = useNavigate();

  const clean = label.trim().toLowerCase();
  const problem = labelProblem(clean);
  const template = config.data?.appUrlTemplate ?? "";
  // "{label}.hoard.localhost:3000" from "http://{label}.hoard.localhost:3000/".
  const hostPattern = template.replace(/^[a-z]+:\/\//, "").replace(/\/$/, "");

  const create = useMutation({
    mutationFn: async () => {
      const res = await hoard.apps.create({ label: clean || undefined, name: name.trim() || undefined });
      await apps.utils.awaitTxId(res.txid);
      return res;
    },
    onSuccess: (res) => {
      reset(false);
      void navigate({ to: "/app/apps/$appId", params: { appId: res.app.id } });
    },
  });

  function reset(next: boolean) {
    setOpen(next);
    if (!next) {
      setLabel("");
      setName("");
      setTouched(false);
      create.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={reset}>
      <DialogTrigger asChild>
        {trigger ?? (
          <Button>
            <Plus />
            New app
          </Button>
        )}
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New app</DialogTitle>
          <DialogDescription>
            The label is the app's hostname. Leave it empty for a random one. Deploy files once it exists.
          </DialogDescription>
        </DialogHeader>
        <form
          id="create-app-form"
          onSubmit={(e) => {
            e.preventDefault();
            setTouched(true);
            if (!problem) create.mutate();
          }}
        >
          <FieldGroup>
            {create.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(create.error)}</AlertDescription>
              </Alert>
            ) : null}
            <Field data-invalid={touched && !!problem}>
              <FieldLabel htmlFor="app-label">Label</FieldLabel>
              <Input
                id="app-label"
                value={label}
                placeholder="random"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={touched && !!problem}
                aria-describedby="app-label-help"
                onChange={(e) => setLabel(e.target.value)}
                onBlur={() => setTouched(true)}
              />
              {touched && problem ? (
                <FieldError>{problem}</FieldError>
              ) : (
                <FieldDescription id="app-label-help">
                  {hostPattern ? (
                    <>
                      Served at{" "}
                      <span className="font-mono break-all text-foreground">
                        {hostPattern.replace("{label}", clean || "<random>")}
                      </span>
                    </>
                  ) : (
                    "App hosting is off on this server (APPS_DOMAIN is unset)."
                  )}
                </FieldDescription>
              )}
            </Field>
            <Field>
              <FieldLabel htmlFor="app-name">Display name (optional)</FieldLabel>
              <Input id="app-name" value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />
            </Field>
          </FieldGroup>
        </form>
        <DialogFooter>
          <Button type="submit" form="create-app-form" disabled={create.isPending}>
            {create.isPending ? "Creating…" : "Create app"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
