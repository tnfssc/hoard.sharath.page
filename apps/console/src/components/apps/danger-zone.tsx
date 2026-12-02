import type { AppRow } from "@hoard/sdk";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@hoard/ui/components/ui/alert-dialog";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Field, FieldLabel } from "@hoard/ui/components/ui/field";
import { Input } from "@hoard/ui/components/ui/input";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { toastOnFailure, useLive } from "@/lib/live";

/**
 * Deleting needs org admin (the server enforces it too). Optimistic: the app
 * leaves every list now; if the server refuses, it comes back with a toast.
 */
export function DangerZone({ app }: { app: AppRow }) {
  const { apps } = useLive();
  const navigate = useNavigate();
  const [confirm, setConfirm] = useState("");

  function remove() {
    toastOnFailure(apps.delete(app.id), "Could not delete the app.");
    void navigate({ to: "/app/apps" });
  }

  return (
    <Card className="border-destructive/40">
      <CardHeader>
        <CardTitle>Danger zone</CardTitle>
        <CardDescription>
          Deleting removes every deployment, the app's KV data and its hostname. The label becomes free for another app
          in this organization.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <AlertDialog onOpenChange={(open) => !open && setConfirm("")}>
          <AlertDialogTrigger asChild>
            <Button variant="destructive">Delete app</Button>
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Delete {app.name || app.label}?</AlertDialogTitle>
              <AlertDialogDescription>This can't be undone. Type the label to confirm.</AlertDialogDescription>
            </AlertDialogHeader>
            <Field>
              <FieldLabel htmlFor="confirm-label" className="font-mono">
                {app.label}
              </FieldLabel>
              <Input
                id="confirm-label"
                value={confirm}
                autoComplete="off"
                spellCheck={false}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </Field>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancel</AlertDialogCancel>
              <AlertDialogAction disabled={confirm.trim() !== app.label} onClick={remove} variant="destructive">
                Delete app
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </CardContent>
    </Card>
  );
}
