import type { Connection, ConnectionTestResult } from "@hoard/sdk";
import { Alert, AlertDescription, AlertTitle } from "@hoard/ui/components/ui/alert";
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@hoard/ui/components/ui/select";
import { humanError } from "@hoard/ui/lib/human-error";
import { useMutation } from "@tanstack/react-query";
import { CircleAlert, CircleCheck } from "lucide-react";
import { useState } from "react";

import { hoard } from "@/lib/hoard";

type Method = "GET" | "HEAD" | "POST";

/**
 * One real call through the connection (credential attached, base URL
 * pinned). The server reports the upstream status and timing, never the body.
 */
export function TestConnectionDialog({
  connection,
  open,
  onOpenChange,
}: {
  connection: Connection;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [method, setMethod] = useState<Method>("GET");
  // Composio answers 404 at its API root; this needs a valid project key.
  const [path, setPath] = useState(connection.kind === "composio" ? "/auth_configs?limit=1" : "/");
  const test = useMutation({
    mutationFn: () => hoard.connectors.test(connection.id, { method, path: path.trim() || "/" }),
  });

  function change(next: boolean) {
    onOpenChange(next);
    if (!next) test.reset();
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Test {connection.ref}</DialogTitle>
          <DialogDescription>
            Sends one request to <span className="font-mono break-all">{connection.baseUrl}</span> with the stored
            credential. You see the status, not the response.
          </DialogDescription>
        </DialogHeader>
        <form
          id="test-connection"
          onSubmit={(e) => {
            e.preventDefault();
            test.mutate();
          }}
        >
          <FieldGroup>
            <div className="grid grid-cols-[7rem_1fr] gap-3">
              <Field>
                <FieldLabel htmlFor="test-method">Method</FieldLabel>
                <Select value={method} onValueChange={(v) => setMethod(v as Method)}>
                  <SelectTrigger id="test-method" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="GET">GET</SelectItem>
                    <SelectItem value="HEAD">HEAD</SelectItem>
                    <SelectItem value="POST">POST</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel htmlFor="test-path">Path</FieldLabel>
                <Input
                  id="test-path"
                  value={path}
                  spellCheck={false}
                  className="font-mono"
                  onChange={(e) => setPath(e.target.value)}
                />
              </Field>
            </div>
            <FieldDescription>
              Relative to the base URL. Pick an endpoint that only reads, like /user or /me.
            </FieldDescription>
            {test.isError ? (
              <Alert variant="destructive">
                <AlertDescription>{humanError(test.error)}</AlertDescription>
              </Alert>
            ) : test.data ? (
              <TestResult result={test.data} />
            ) : null}
          </FieldGroup>
        </form>
        <DialogFooter>
          <Button type="submit" form="test-connection" disabled={test.isPending}>
            {test.isPending ? "Testing…" : test.data ? "Test again" : "Send test request"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function TestResult({ result }: { result: ConnectionTestResult }) {
  const took = `${result.durationMs} ms`;
  if (result.error) {
    return (
      <Alert variant="destructive" aria-live="polite">
        <CircleAlert />
        <AlertTitle>Failed: {result.error.code}</AlertTitle>
        <AlertDescription>
          {result.error.message} ({took})
        </AlertDescription>
      </Alert>
    );
  }
  return (
    <Alert variant={result.ok ? "default" : "destructive"} aria-live="polite">
      {result.ok ? <CircleCheck /> : <CircleAlert />}
      <AlertTitle>
        {result.ok ? "Reached the API" : "The API refused"}: HTTP {result.status}
      </AlertTitle>
      <AlertDescription>
        {result.ok
          ? `The credential was accepted in ${took}.`
          : `Answered in ${took}. A 401 or 403 usually means the secret or scopes are wrong; a 404 may just mean the path doesn't exist.`}
      </AlertDescription>
    </Alert>
  );
}
