# acceptance-card fixture

Showcase data for PR #56 (req_20261221T064840_36e445f8): a leader (`Smart Peter`)
with a project, a requirement and one pending acceptance card, plus a short
leader-room conversation.

Showcase steps:
1. Open `/acceptances` and approve the pending card (`msg_...` from the seed).
2. Open Smart Peter's leader room; a Boss-authored `验收通过` decision card
   appears in the conversation stream.

- `data.tar.gz` - snapshot of a throwaway Hub data directory.
- `token` - pinned boss token (`agb_preview_acceptance-card`).

Regenerate with `deploy/preview/make-fixture.sh acceptance-card`.
The seed script is `deploy/preview/seed/acceptance-card.mjs`.
