# Hoard agent notes

Committed agent memory: product direction, decisions, research, findings and gotchas, organized by feature.
Agents are the main writers and readers; humans read it too, so keep it navigable.

Code wins. When a note and the code disagree, fix the note in the same change.

## How to read

1. This file, to find the feature folder.
2. `platform/brief.md` (what the user asked for) and `platform/decision-go-core-dogfood-panels.md` (the shape).
3. Every note in the folder of the feature you are about to touch. Filenames and `description` frontmatter tell
   you what each holds.
4. `platform/open-questions.md` before making a call the user might already have an opinion on.

## Map

| Folder                 | Holds                                                                                   |
| ---------------------- | --------------------------------------------------------------------------------------- |
| [platform/](platform/) | Brief, cross-cutting decisions, foundation (auth, orgs, quotas, DB, panels), research, open questions |
| [apps/](apps/)         | Tenant apps: bundles, functions, KV. Mostly from the Go prototype (`legacy/go`)          |

Add a folder per new feature area (e.g. `domains/`, `sync/`, `connectors/`, `access/`) when work starts there.

## How to write

**One fact per file.** A note answers one question: a decision, a finding, a gotcha, a research result. Path:
`.agents/notes/<feature>/<slug>.md`, starting from [\_template.md](_template.md):

```md
---
name: <slug>
description: <one line: what this note settles, specific enough to decide whether to open it>
---
```

| You did / learned                         | Write                                                                              |
| ----------------------------------------- | ---------------------------------------------------------------------------------- |
| User made a decision                      | New note: who decided, when (absolute date), what, why. Never rewrite it; supersede |
| You decided something while working alone | New note marked "agent decision", plus a numbered entry in `platform/open-questions.md` with the default taken |
| Research                                  | `research-<topic>.md` with sources and verification date; mark proposals as such   |
| Hard-won lesson / gotcha                  | Note in the owning feature folder                                                   |
| Changed behavior a note describes         | Update that note in the same change                                                 |

Style: terse, exact technical terms, tables and bullets over prose, no emojis. Dates absolute (`2026-12-02`).
Every claim about current behavior is checked against code. No secrets, tokens or personal data.

Not notes: PR reviews (leave as PR comments), incidents, one-off chores.
