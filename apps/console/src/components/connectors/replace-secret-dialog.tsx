import type { Connection } from "@hoard/sdk";
import { Alert, AlertDescription } from "@hoard/ui/components/ui/alert";
import { Button } from "@hoard/ui/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@hoard/ui/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";

import { hoard } from "@/lib/hoard";
import { useLive } from "@/lib/live";

/** Rotate a secret connection's credential; the status resets to ready. */
export function ReplaceSecretDialog({
  connection,
  open,
  onOpenChange,
}: {
  connection: Connection;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { connections } = useLive();
  const [secret, setSecret] = useState("");
  const save = useMutation({
    mutationFn: async () => {
      const res = await hoard.connectors.updateConnection(connection.id, { secret });
      await connections.utils.awaitTxId(res.txid);
    },
    onSuccess: () => {
      change(false);
      toast.success(`Replaced the secret of ${connection.ref}.`);
    },
  });

  function change(next: boolean) {
    onOpenChange(next);
    if (!next) {
      setSecret("");
      save.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Replace secret of {connection.ref}</DialogTitle>
          <DialogDescription>Apps using it switch to the new value on their next call.</DialogDescription>
        </DialogHeader>
        <form
          id="replace-secret"
          onSubmit={(e) => {
            e.preventDefault();
            if (secret) save.mutate();
          }}
        >
          <FieldGroup>
            {save.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(save.error)}</AlertDescription>
              </Alert>
            ) : null}
            <Field>
              <FieldLabel htmlFor="replace-secret-value">New secret</FieldLabel>
              <Input
                id="replace-secret-value"
                type="password"
                autoComplete="off"
                required
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
              />
              <FieldDescription>Stored encrypted. Hoard never shows it again.</FieldDescription>
            </Field>
          </FieldGroup>
        </form>
        <DialogFooter>
          <Button type="submit" form="replace-secret" disabled={save.isPending || !secret}>
            {save.isPending ? "Saving…" : "Replace secret"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
