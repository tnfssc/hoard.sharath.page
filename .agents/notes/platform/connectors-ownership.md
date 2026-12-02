---
name: connectors-ownership
description: Agent decision 2026-12-02 — org vs owner connections, owner = the member who made each deployment (incl. one-file edits), departed deployers lose access, who can see/change/delete connections.
---

# Connection ownership

**Status:** agent decision, built 2026-12-02 (`server/internal/connectors`). There are no `viewer:`
connections; acting as each visitor is a composio binding with `"as": "viewer"`
(`decision-composio-connectors.md`). Ownership below decides whose Composio key is used, not the `user_id`.

- **`org:<name>`:**
  - `connections.owner_id = ''`.
  - Only org admins create, change, authorize, test or delete these.
  - Every app in the org whose `hoard.json` declares one can use it. There is no per-app allowlist yet (open
    question 29).
- **`owner:<name>`:**
  - `owner_id` is the member's user id.
  - Resolved against `deployment_connectors.deployer_id`, which copies `deployments.created_by` for every new
    deployment: bundle, single-file put and file delete.
  - So if member Y edits one file of X's app, the new deployment uses **Y's** `owner:github`, or fails to deploy
    if Y has none. Y can never ship code that reads X's account.
  - A rollback reactivates a deployment with the deployer recorded at the time.
  - Deployments by API key are deployed by the key's creator.
- **Departed deployer:** each call checks `members` for the deployer. Once they leave the org, their
  deployments get `connection_unavailable`. The owner connection rows stay, unusable, and admins can delete
  them.
- **Visibility:**

  | Who | Sees | Can change | Can delete |
  |---|---|---|---|
  | Member | org connections + own (metadata only) | own | own |
  | Admin | all, including members' owner connections (metadata only) | org connections only (never a member's credential) | any |

  Another member's owner connection returns 404, not 403. No response ever carries a secret.
- **Deploy check:** every ref must exist when the deployment is recorded (`connection_not_found` lists the
  missing ones). Status isn't checked: a pending OAuth connection deploys, and calls get `connection_not_ready`.
