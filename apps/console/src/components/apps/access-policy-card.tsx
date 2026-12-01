import type { AppRow } from "@hoard/sdk";

import { AccessPolicyEditor } from "@/components/access-policy-editor";
import { toastOnFailure, useLive } from "@/lib/live";

/**
 * Org admins edit who can open the app; the access gateway enforces it on
 * the visitor's next request. Saving is optimistic: the app row shows the new
 * policy now and reverts (with a toast) if the server refuses it. Remounted
 * (via key) when the stored policy changes, so another admin's edit shows.
 */
export function AccessPolicyCard({ app, canEdit }: { app: AppRow; canEdit: boolean }) {
  const { apps } = useLive();
  return (
    <AccessPolicyEditor
      stored={app.accessPolicy}
      canEdit={canEdit}
      title="Access"
      description="Who can open this app."
      readOnlyNote="Only org admins can change it."
      saveLabel="Save access"
      onSave={(next) =>
        toastOnFailure(
          apps.update(app.id, (d) => {
            d.accessPolicy = next;
          }),
          "Could not save the access policy.",
        )
      }
    />
  );
}
