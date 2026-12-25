---
name: feature-acceptance
description: Use when the lead turns boss UI/feature feedback into subagent work, waits for worker reports, and reports back for acceptance.
---

# Feature Acceptance

Use two lightweight artifacts: a standalone **brief** for one worker, and one boss-facing **rollup** for boss acceptance. No stage workflow, separate `subagent-lead` / `boss-accepts-ui` skills, pstack 24-principle list, model routing, or PR stack.

## One loop

**Boss feedback → brief (worker) → worker result → rollup (boss) → boss accepts or rejects.**

- **Accepted** closes the ID and removes it from later rollups. **Rejected** becomes a new brief under the same ID, with the prior brief/result and a concrete current-vs-expected. A new issue gets a new ID — never reuse an old ID for different work.
- The **accept owner** is explicit in every brief and rollup. UI/feature acceptance defaults to **Boss**; change it only when Boss names another owner. The lead never self-accepts and does not add design review or a verifier to second-guess visual acceptance. Mechanical checks (build, route reachable, console errors, etc.) are reported as facts, not as visual sign-off.
- **One writer per file at a time.** Name the exact files and sole writer in Write scope; sequence or split overlapping scopes before dispatch.
- **Freeze the reviewed snapshot.** Pending same-screen feedback does not get silently swapped into the version under review; it gets a new ID, or becomes the next attempt of a rejected ID.
- **Dispatch, then wait; don't poll.** After handing off a brief, end the turn and wait for the worker to report. A worker's `send_message` or completion wakes the lead and starts the next turn; it needs no checking in between. Do not poll files, task boards, processes, or `wait_agent` just to watch progress. Look or wait only when an expected worker is silent or blocking the next step, or when the user asks.

## Brief

Read [references/brief.md](references/brief.md) before composing a brief. Send the worker a self-contained handoff that works without chat history. Fill every field: **Goal** (observable outcome), **Now**, **Write scope**, **Not** (anti-misread), **Read/Skills**, **Accept**, **Verify**, and **Report shape**. On rework, include the prior brief/result and concrete current-vs-expected.

A worker replies with only **DONE / ISSUES / BLOCKED**, plus files, observed evidence, and gaps. The worker must actively send that report before finishing — a silent finish is not a report. Never self-accept or claim PASS; only the named accept owner accepts.

## Rollup

Before submitting to Boss, meet the bar in [references/submit.md](references/submit.md). Read [references/rollup.md](references/rollup.md) before composing the rollup. Start with the frozen **commit + preview**. **Every brief ID in scope appears exactly once in a rollup** — as **ready-for-acceptance**, **not ready**, **blocked**, or **cancelled**. Accepted IDs are closed and omitted. No silent gaps: include every ID even when its state is poor. **No evidence = not ready** (stale evidence is no evidence).

For each ID give **where to look**, **what to see**, and **status**. Keep it boss-facing: no raw logs or dumps. The rollup only puts ready IDs in front of the accept owner for a decision; it never marks them accepted.

Statuses: **ready-for-acceptance** = worker DONE, required evidence present for this commit, mechanical checks pass, preview reachable; **not ready** = in progress, open issues, missing/stale evidence, failing check, or no preview; **blocked** = needs a decision, access, or dependency outside the worker's control (say what/who); **cancelled** = dropped, duplicate, or superseded (say why).

## Status rollup (default for "what's going on / progress")

This is not the acceptance table above. Use it when the Boss asks for status/current situation, not when handing over a frozen snapshot for accept/reject:

- One line per active task/requirement: **name (or short id) — state — what changed / next step**. States: done / merged / deployed / in progress / blocked / waiting-for-acceptance / needs Boss action.
- Then only blockers and what the Boss must decide or do, with owner.
- Omit tasks unchanged since the last report unless blocked or waiting on the Boss.
- No process diary, raw commands/logs, commit/SHA dumps, full evidence or test inventories by default; link the PR/evidence/doc and expand only if the Boss asks or a decision needs it.
- One rollup per task/scope, not a re-narration of what was done. Keep it short enough to scan in one pass.
