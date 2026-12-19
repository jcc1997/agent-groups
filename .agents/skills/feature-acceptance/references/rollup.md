# Rollup template

> Two rollups: for general **status** ("现在啥情况" / progress), use a **task-by-task status rollup** — one line per active task/requirement: `name — state — change/next`, then blockers + what Boss must decide/do; omit unchanged tasks; links only, no process/evidence dump. The acceptance table below is **only** for handing a frozen snapshot (commit + preview) to the accept owner for accept/reject.

Copy this as the boss-facing acceptance message for one round. One rollup = one frozen snapshot + every non-accepted brief ID in scope. Keep it short and scannable; replace the example values.

```md
# Acceptance rollup — R-07: Billing header
Accept owner: Boss
Commit: 4f2a9c1
Preview: https://preview.example.test/pr/142

| ID | Status | Where to look | What to see |
| --- | --- | --- | --- |
| UI-014 | ready-for-acceptance | `/settings/billing` → page header at 1440px | Upgrade is inline right of the plan badge; clicking opens the existing dialog. Evidence: `artifacts/ui-014.png`. |
| UI-015 | not ready | `/settings/billing` → empty state | Expected "Add a card" CTA; no observed evidence on `4f2a9c1` (worker reported DONE). |
| UI-016 | blocked | `/settings/billing` → tax panel | Waiting on final tax copy from Boss; tax label not verified. |
| UI-017 | cancelled | `/settings/billing` → plan cards | Duplicate of UI-014; closed without review. |
```

## Field definitions

- **Accept owner** — the decision-maker for ready IDs. UI/feature acceptance defaults to **Boss**. If an ID has another owner, name it beside that ID.
- **Commit** — the exact reviewed commit SHA, frozen at send time. Do not swap in pending same-screen changes while Boss is reviewing; they become a new ID (or the next attempt after a rejection). **Preview** — a reachable URL built from that commit. Commit and preview must match. If no ID is ready, write `Commit: n/a` and `Preview: n/a`, and never ask Boss to inspect a non-ready ID.
- **ID** — one brief ID per row, exactly once. Keep the same ID across rework; a new issue gets a new ID. Accepted IDs close and are left out of later rollups.
- **Status** — exactly one of:
  - `ready-for-acceptance` — worker reported DONE, required evidence is present for this commit, mechanical checks pass, preview is reachable. This is a candidate for Boss's accept/reject decision, not an accepted result.
  - `not ready` — in progress, open issues, missing or stale evidence, a failing mechanical check, or no preview. **No evidence = not ready.**
  - `blocked` — needs a decision, access, or dependency outside the worker's control; say what or who is blocking it.
  - `cancelled` — dropped, duplicate, or superseded; say why.
- **Where to look** — the route, screen, and area in the preview for this ID (not internal file paths).
- **What to see** — the observable outcome Boss should check, with a short evidence path or link where useful. For not-ready or blocked IDs, state what is missing or why it cannot be inspected yet. Keep it boss-facing: no raw logs or dumps.
- **Coverage** — every non-accepted brief ID in scope appears exactly once in the table; no silent gaps. Accepted is not a rollup status: Boss's acceptance closes an ID and later rollups omit it. Never omit an unready, blocked, or cancelled ID; if none are ready, say so plainly.
