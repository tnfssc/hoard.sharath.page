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
import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";

import { configQuery, hoard } from "@/lib/hoard";

type Issued = { emailed: boolean; url?: string };

/**
 * Issues a password reset for one user. With SMTP the admin can email the
 * link; without it (or on request) the link is shown once to hand over.
 */
export function ResetPasswordDialog({
  user,
  open,
  onOpenChange,
}: {
  user: AdminUser;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const config = useQuery(configQuery);
  const mailEnabled = config.data?.mailEnabled === true;
  const [issued, setIssued] = useState<Issued | null>(null);

  const issue = useMutation({
    mutationFn: (deliver: "email" | "link") => hoard.admin.issuePasswordReset(user.id, deliver),
    onSuccess: (res) => setIssued({ emailed: res.emailed, url: res.url }),
  });

  function close(next: boolean) {
    onOpenChange(next);
    if (!next) {
      setIssued(null);
      issue.reset();
    }
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Reset password for {user.name}</DialogTitle>
          <DialogDescription>
            {issued?.emailed
              ? `Emailed to ${user.email}. The link works once and expires in 30 minutes.`
              : issued
                ? "Share this link with the user. It works once, expires in 30 minutes, and is shown only now."
                : mailEnabled
                  ? "Email a reset link to the user, or create a link to hand over yourself. Either way, their other sessions end when they reset."
                  : "Email is not set up on this server. Create a link and hand it over; it works once and expires in 30 minutes."}
          </DialogDescription>
        </DialogHeader>
        {issue.isError ? (
          <Alert variant="destructive">
            <AlertDescription>{humanError(issue.error)}</AlertDescription>
          </Alert>
        ) : null}
        {issued?.url ? (
          <div className="flex items-center gap-2">
            <Input readOnly value={issued.url} aria-label="Reset link" onFocus={(e) => e.currentTarget.select()} />
            <CopyButton text={issued.url} />
          </div>
        ) : null}
        <DialogFooter>
          {issued ? (
            <Button onClick={() => close(false)}>Done</Button>
          ) : mailEnabled ? (
            <>
              <Button variant="outline" disabled={issue.isPending} onClick={() => issue.mutate("link")}>
                Create link instead
              </Button>
              <Button disabled={issue.isPending} onClick={() => issue.mutate("email")}>
                {issue.isPending ? "Sending…" : "Email reset link"}
              </Button>
            </>
          ) : (
            <Button disabled={issue.isPending} onClick={() => issue.mutate("link")}>
              {issue.isPending ? "Creating…" : "Create reset link"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
