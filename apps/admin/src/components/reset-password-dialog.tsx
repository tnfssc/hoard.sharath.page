import type { AdminUser } from "@hoard/sdk";
import { CopyButton } from "@hoard/ui/components/copy-button";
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
import { Input } from "@hoard/ui/components/ui/input";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { hoard } from "@/lib/hoard";

export function ResetPasswordDialog({
  user,
  open,
  onOpenChange,
}: {
  user: AdminUser;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [url, setUrl] = useState<string | null>(null);
  const issue = useMutation({
    mutationFn: () => hoard.admin.issuePasswordReset(user.id),
    onSuccess: (res) => setUrl(res.url),
  });

  function close(next: boolean) {
    onOpenChange(next);
    if (!next) {
      setUrl(null);
      issue.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Reset password for {user.name}</DialogTitle>
          <DialogDescription>
            {url
              ? "Share this link with the user. It works once, expires in 30 minutes, and is shown only now."
              : "Create a single-use reset link to hand over. Their other sessions end when they reset."}
          </DialogDescription>
        </DialogHeader>
        {issue.isError ? (
          <Alert variant="destructive">
            <AlertDescription>{humanError(issue.error)}</AlertDescription>
          </Alert>
        ) : null}
        {url ? (
          <div className="flex items-center gap-2">
            <Input readOnly value={url} aria-label="Reset link" onFocus={(e) => e.currentTarget.select()} />
            <CopyButton text={url} />
          </div>
        ) : null}
        <DialogFooter>
          {url ? (
            <Button onClick={() => close(false)}>Done</Button>
          ) : (
            <Button disabled={issue.isPending} onClick={() => issue.mutate()}>
              {issue.isPending ? "Creating…" : "Create reset link"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
