---
name: decision-console-ia
description: Agent decision 2026-12-02 — console navigation and page conventions: sidebar groups, where Account and Usage live, org-rooted breadcrumbs, tab titles from PageHeader, Section blocks, empty-state pattern.
---

# Console information architecture

**Status:** agent decision 2026-12-02, built. **Code:** `apps/console/src/components/{app-sidebar,app-header,
page-header,section,docs-link}.tsx`.

- **Sidebar:** Build (Overview, Apps) · Organization (Connectors, Members, API keys, Settings) · Platform
  (Admin panel, platform admins only). Org-scoped things sit under the org; the org switcher heads the sidebar.
- **Account** (user-scoped: my connections, signed-in apps) lives in the user menu at the sidebar foot, next to
  sign out, not in the org groups. My connections are per org, so the page names the active org.
- **Usage** stays on Overview (meters + org charts); each app page has its own charts. No separate page.
- **Breadcrumbs** start at the org name ("Acme / Apps / todo"); the overview alone reads "Overview".
- **Tab titles:** `PageHeader` sets `document.title` to "<title> · Hoard", so every page gets one by using it.
- **Blocks:** `Section` (h2 + one line + actions) for page sections; cards for forms. Empty states use stock
  `Empty` with an icon, a title and one sentence saying what to do; create buttons stay in the section header
  so dialogs don't unmount when the list fills. Load errors read "<Thing> could not be loaded. Refresh to retry."
- **Docs links** (`DocsLink`) open `docs/*.md` on GitHub `develop`, like `SKILL_URL`.
