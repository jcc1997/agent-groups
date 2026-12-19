# demo fixture

Mock workspace used by acceptance previews: a secretary (`Mira`), a leader
(`Smart Peter`) with a project, a requirement, two tasks and a short
boss-facing conversation, plus a niuma (`Fast Diana`) with a leader↔niuma work
room.

- `data.tar.gz` - snapshot of a throwaway Hub data directory.
- `token` - boss token pinned inside the snapshot (`agb_preview_demo`).

Regenerate with `deploy/preview/make-fixture.sh demo` (from the repo root).
The seed script is `deploy/preview/seed/demo.mjs`.
