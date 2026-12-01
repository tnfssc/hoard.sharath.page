import type { AccessPolicy, AppRow } from "@hoard/sdk";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Field, FieldDescription, FieldError, FieldLabel } from "@hoard/ui/components/ui/field";
import { Label } from "@hoard/ui/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@hoard/ui/components/ui/radio-group";
import { Switch } from "@hoard/ui/components/ui/switch";
import { Textarea } from "@hoard/ui/components/ui/textarea";
import { useState } from "react";

import { allowlistProblem, parseAllowlist } from "@/lib/apps";
import { toastOnFailure, useLive } from "@/lib/live";

const MODES: { mode: AccessPolicy["mode"]; title: string; help: string }[] = [
  { mode: "public", title: "Public", help: "Anyone with the link. No sign-in." },
  { mode: "org", title: "Org members", help: "Members of this organization, after signing in." },
  { mode: "allowlist", title: "Allowlist", help: "Listed emails and @domains, after signing in." },
];

function same(a: AccessPolicy, b: AccessPolicy): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * Org admins edit who can open the app; the access gateway enforces it on
 * the visitor's next request. Saving is optimistic: the app row shows the new
 * policy now and reverts (with a toast) if the server refuses it. Remounted
 * (via key) when the stored policy changes, so another admin's edit shows.
 */
export function AccessPolicyCard({ app, canEdit }: { app: AppRow; canEdit: boolean }) {
  const { apps } = useLive();
  const stored = app.accessPolicy;
  const [mode, setMode] = useState<AccessPolicy["mode"]>(stored.mode);
  const [emailsText, setEmailsText] = useState(stored.mode === "allowlist" ? (stored.emails ?? []).join("\n") : "");
  const [orgMembers, setOrgMembers] = useState(stored.mode === "allowlist" && !!stored.orgMembers);
  const [touched, setTouched] = useState(false);

  const emails = parseAllowlist(emailsText);
  const problem =
    mode !== "allowlist"
      ? null
      : (allowlistProblem(emails) ??
        (emails.length === 0 && !orgMembers ? "Add at least one email or @domain, or allow org members." : null));
  const next: AccessPolicy =
    mode === "allowlist"
      ? { mode, ...(emails.length ? { emails } : {}), ...(orgMembers ? { orgMembers } : {}) }
      : { mode };
  const dirty = !same(next, stored);

  function save() {
    setTouched(true);
    if (problem || !dirty) return;
    toastOnFailure(
      apps.update(app.id, (d) => {
        d.accessPolicy = next;
      }),
      "Could not save the access policy.",
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Access</CardTitle>
        <CardDescription>
          {canEdit ? "Who can open this app." : "Who can open this app. Only org admins can change it."}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <RadioGroup
          value={mode}
          onValueChange={(v) => setMode(v as AccessPolicy["mode"])}
          disabled={!canEdit}
          aria-label="Access mode"
        >
          {MODES.map((m) => (
            <div key={m.mode} className="flex items-start gap-3">
              <RadioGroupItem value={m.mode} id={`access-${m.mode}`} className="mt-0.5" />
              <Label htmlFor={`access-${m.mode}`} className="flex flex-col items-start gap-0.5 font-normal">
                <span className="font-medium">{m.title}</span>
                <span className="text-xs text-muted-foreground">{m.help}</span>
              </Label>
            </div>
          ))}
        </RadioGroup>
        {mode === "allowlist" ? (
          <div className="space-y-4 border-l pl-4">
            <Field data-invalid={touched && !!problem}>
              <FieldLabel htmlFor="access-emails">Emails and @domains</FieldLabel>
              <Textarea
                id="access-emails"
                value={emailsText}
                disabled={!canEdit}
                rows={4}
                spellCheck={false}
                placeholder={"ana@example.com\n@partner.io"}
                aria-invalid={touched && !!problem}
                onChange={(e) => setEmailsText(e.target.value)}
                onBlur={() => setTouched(true)}
              />
              {touched && problem ? (
                <FieldError>{problem}</FieldError>
              ) : (
                <FieldDescription>
                  One per line or comma-separated. <code>@example.com</code> admits everyone at that domain (not its
                  subdomains).
                </FieldDescription>
              )}
            </Field>
            <div className="flex items-center gap-3">
              <Switch
                id="access-org-members"
                checked={orgMembers}
                disabled={!canEdit}
                onCheckedChange={setOrgMembers}
              />
              <Label htmlFor="access-org-members" className="font-normal">
                Also let org members in
              </Label>
            </div>
          </div>
        ) : null}
      </CardContent>
      {canEdit ? (
        <CardFooter className="justify-end gap-2">
          <Button variant="ghost" size="sm" disabled={!dirty} onClick={() => resetTo(stored)}>
            Reset
          </Button>
          <Button size="sm" disabled={!dirty} onClick={save}>
            Save access
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );

  function resetTo(p: AccessPolicy) {
    setMode(p.mode);
    setEmailsText(p.mode === "allowlist" ? (p.emails ?? []).join("\n") : "");
    setOrgMembers(p.mode === "allowlist" && !!p.orgMembers);
    setTouched(false);
  }
}
