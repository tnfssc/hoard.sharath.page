import type { AccessPolicy } from "@hoard/sdk";
import { Button } from "@hoard/ui/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@hoard/ui/components/ui/card";
import { Field, FieldDescription, FieldError, FieldLabel } from "@hoard/ui/components/ui/field";
import { Label } from "@hoard/ui/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@hoard/ui/components/ui/radio-group";
import { Switch } from "@hoard/ui/components/ui/switch";
import { Textarea } from "@hoard/ui/components/ui/textarea";
import { useId, useState, type ReactNode } from "react";

import { DocsLink } from "@/components/docs-link";
import { ACCESS_DOCS_URL, allowlistProblem, parseAllowlist } from "@/lib/apps";

const MODES: { mode: AccessPolicy["mode"]; title: string; help: string }[] = [
  { mode: "public", title: "Public", help: "Anyone with the link. No sign-in." },
  { mode: "org", title: "Org members", help: "Members of this organization, after signing in to hoard." },
  { mode: "allowlist", title: "Allowlist", help: "Listed emails and @domains, after signing in to hoard." },
];

function same(a: AccessPolicy, b: AccessPolicy): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * Picks an access policy: public, org members or an allowlist. The caller
 * decides what saving means (an app's policy, the org default) and remounts
 * the editor (via key) when the stored policy changes elsewhere.
 */
export function AccessPolicyEditor({
  stored,
  canEdit,
  title,
  description,
  readOnlyNote,
  saveLabel,
  pending,
  onSave,
}: {
  stored: AccessPolicy;
  canEdit: boolean;
  title: string;
  description: ReactNode;
  /** Shown instead of the save buttons when the caller can't edit. */
  readOnlyNote: string;
  saveLabel: string;
  pending?: boolean;
  onSave: (next: AccessPolicy) => void;
}) {
  const id = useId();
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
    onSave(next);
  }

  function resetTo(p: AccessPolicy) {
    setMode(p.mode);
    setEmailsText(p.mode === "allowlist" ? (p.emails ?? []).join("\n") : "");
    setOrgMembers(p.mode === "allowlist" && !!p.orgMembers);
    setTouched(false);
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>
          {description} <DocsLink href={ACCESS_DOCS_URL}>How Access works</DocsLink>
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
              <RadioGroupItem value={m.mode} id={`${id}-${m.mode}`} className="mt-0.5" />
              <Label htmlFor={`${id}-${m.mode}`} className="flex flex-col items-start gap-0.5 font-normal">
                <span className="font-medium">{m.title}</span>
                <span className="text-xs text-muted-foreground">{m.help}</span>
              </Label>
            </div>
          ))}
        </RadioGroup>
        {mode === "allowlist" ? (
          <div className="space-y-4 border-l pl-4">
            <Field data-invalid={touched && !!problem}>
              <FieldLabel htmlFor={`${id}-emails`}>Emails and @domains</FieldLabel>
              <Textarea
                id={`${id}-emails`}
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
                id={`${id}-org-members`}
                checked={orgMembers}
                disabled={!canEdit}
                onCheckedChange={setOrgMembers}
              />
              <Label htmlFor={`${id}-org-members`} className="font-normal">
                Also let org members in
              </Label>
            </div>
          </div>
        ) : null}
      </CardContent>
      <CardFooter className="justify-end gap-2">
        {canEdit ? (
          <>
            <Button variant="ghost" size="sm" disabled={!dirty || pending} onClick={() => resetTo(stored)}>
              Reset
            </Button>
            <Button size="sm" disabled={!dirty || pending} onClick={save}>
              {pending ? "Saving…" : saveLabel}
            </Button>
          </>
        ) : (
          <p className="mr-auto text-xs text-muted-foreground">{readOnlyNote}</p>
        )}
      </CardFooter>
    </Card>
  );
}
