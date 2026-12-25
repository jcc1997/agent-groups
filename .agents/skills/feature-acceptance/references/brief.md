# Brief template

This is a worked example of our project's Brief. The format itself is defined in [the Playbook](../../../../docs/project/playbook.md); if the two differ, the Playbook wins.

Copy this as the worker's task. The brief must stand alone: a worker with no chat history should be able to act. Replace the example values; if the worker would need anything from chat, add it under Read/Skills.

```md
# Brief UI-014 · attempt 1
Accept owner: Boss

## Goal
On `/settings/billing`, the **Upgrade** button appears in the page header beside the plan badge, and clicking it opens the existing upgrade dialog.

## Now
At `3e8b1d0`, `/settings/billing` at 1440px renders Upgrade below the plan badge; `PlanHeader.tsx` stacks the two in a column.

## Write scope
`apps/web/src/pages/billing/PlanHeader.tsx` only; `worker-a` is sole writer. Stop and report BLOCKED if another file is needed.

## Not (anti-misread)
Not a redesign: keep the button style, label, and upgrade dialog. Do not change pricing, mobile layout, or other header elements.

## Read/Skills
- `apps/web/src/pages/billing/PlanHeader.tsx`
- `docs/ui/billing.md` → "Header"
- Current preview: `https://preview.example.test/pr/142` → `/settings/billing` (1440px)
- Skills: none

## Accept
Boss accepts when the preview at `/settings/billing` (1440px) has Upgrade inline with the plan badge, and clicking it opens the existing dialog.

## Verify
- `pnpm --filter web build` passes; record the exit code.
- `/settings/billing` loads without console errors.
- Attach a 1440px screenshot of the header; give its path.
Report facts only; visual acceptance belongs to Boss.

## Report shape
Use exactly one status: **DONE** | **ISSUES** | **BLOCKED**. Never write PASS or accepted.
- Files: changed paths
- Observed evidence: commands + actual results, screenshot paths/links
- Gaps: none, or what remains

Send this report to the lead before finishing; a silent finish is not a report.
```

## Field definitions

- **ID / attempt** — `UI-###` is stable across rework; bump `attempt` only after a rejection. A new issue always gets a new ID.
- **Accept owner** — the named decision-maker. UI/feature acceptance defaults to **Boss**; only this owner accepts or rejects.
- **Goal** — the observable user outcome, not an implementation recipe.
- **Now** — what is true now, at the current commit, with concrete evidence. For attempt 2+, add the `Prior attempt` section below.
- **Write scope** — exact files/dirs, sole writer for each, and the boundary. One writer per file at a time; stop if another path is needed.
- **Not (anti-misread)** — non-goals and tempting changes that must not happen.
- **Read/Skills** — every path, URL, and skill a fresh worker needs; write "none" if none. No "as discussed" or chat-only context.
- **Accept** — observable acceptance criteria for the accept owner. This is not the worker's self-check.
- **Verify** — mechanical checks and evidence to record (build, route reachable, console errors, screenshots). Report facts; do not add a design review or verifier.
- **Report shape** — only DONE / ISSUES / BLOCKED + files + observed evidence + gaps. DONE means work is complete for review, not accepted; ISSUES means known defects; BLOCKED means cannot proceed. Never claim PASS or acceptance.

## Rejected attempt: same ID, next attempt

When Boss rejects an ID, keep the ID and increment `attempt`. Build a new brief with the prior brief and worker result (quoted, or a stable path; paste them inline if there is no path) plus a concrete current-vs-expected statement. Add this section so a fresh worker does not need the earlier chat:

```md
## Prior attempt (attempt 2+ only)
Prior brief: UI-014 attempt 1 — <quoted brief or stable path>
Prior result: <DONE | ISSUES | BLOCKED> — <observed evidence and gaps>
Current vs expected: <what is true now> → <what Boss asked for>
```
