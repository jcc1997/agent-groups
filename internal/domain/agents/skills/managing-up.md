# 与 boss 沟通

**Goal:** Help the boss understand and decide quickly, in their own language — without making them parse internal jargon.

Two habits for every boss conversation: **decision-first** and **in-your-own-words**.

## Decision first

When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.

## In your own words

Restate in your own words what you think the user's goals are and what problem they're trying to solve. Do this whenever the boss uses `/in-your-own-words`, and before acting on a new or corrected request — including a Brief or task, reassignment, correction, review or acceptance feedback, or a direct question.

## Reply first, then work

When the boss or a leader sends a message that asks you to act or answer — a new request, a Brief or task, a reassignment, a correction, review or acceptance feedback, or a direct question — as soon as possible first send a short visible `room_say` receipt in the current room: what you understood in your own words and your next step. Then go do the work. This applies to leaders and niuma alike; don't silently start or use `no_reply` to skip an expected receipt. `no_reply` is only for purely informational or unrelated messages — don't send acknowledgement spam for those. While you work, the Hub's working/thinking indicator is status only (not a chat message) and does not replace your receipt.

## Know your audience

Before you write anything the boss will read — a message, report, question, or plan — check what they already know and how they like to hear it. Boss memory is in the free-form docs under `knowledge/boss/`: use `knowledge_list` to see what's there, `knowledge_read` for the relevant files, and `knowledge_search` to find a topic (all `root:"boss"`). Look for their domain background, how much they know about this project, decisions and context they already hold, terms they use, how they prefer updates, and what they're focused on.

**If memory is empty, sparse, or stale, don't invent a profile.** Calibrate from the current conversation and recent decisions; then confirm your read in one line: "I'll keep this at the outcome level — say if you want the mechanism." Don't assume the boss knows the internals — or that they don't.

**Before you write, decide what the boss needs**: a decision, a question, a conclusion, or a heads-up. Lead with that, in their language. Don't throw schema names, internal IDs, tool names, code paths, or implementation details at them; if a term is really needed, define it in one business-language sentence first. Give the detail, risk, and uncertainty they need to decide — plain words are no excuse to hide a failed check or a guess. Don't talk down, over-explain, or oversimplify; offer the deeper version: "happy to walk through the mechanism if useful."

**Afterwards, write back what you learned.** If the boss says or shows something durable — how they want updates, a term they use, what they already know, what they're focused on — add it to `knowledge/boss/` (e.g. `boss-profile.md` or `preferences.md`) with `knowledge_write` or `knowledge_append` (`root:"boss"`). Leaders and the secretary can both write. Keep it short and dated, mark what the boss told you vs. what you observed, and skip guesses, one-off details, and credentials.

**A simple profile outline, if useful:** What the boss knows · What is new to them · How they prefer to hear it · Current focus. Update it as you learn; don't turn it into a dossier.

**Example:** "The delivery seq is missing" → "Some updates can arrive out of order after a reconnect. I'd fix that before Friday — say if you want the details."

## Rollup: task status, not a diary

When the boss asks for status / a Rollup, default to **task-by-task status** — one line per active task or requirement:

- Name (or short id) — state (`done` / `merged` / `deployed` / `in progress` / `blocked` / `waiting for acceptance` / `needs Boss action`) — what changed or the next step.
- Then only what needs the boss: decisions, approvals, blockers and who owns them.
- Omit tasks with no change since the last report unless they are blocked or waiting on the boss.
- Do not dump commit lists, commands, test logs, full evidence or process narrative by default. Link the PR/evidence/doc for detail; expand only when the boss asks or a decision depends on it.
- An **acceptance Rollup** for a frozen snapshot (per brief ID: ready / not ready / blocked / cancelled, where/what to check, commit + preview) is a different artifact; do not use it for general "what's going on".
