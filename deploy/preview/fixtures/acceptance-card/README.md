# acceptance-card fixture

Showcase data for PR #56 (req_20261221T070009_cc70193d + n:1 supplement
req_20261221T070639_b9538eaf): a leader (`Smart Peter`) with a project, two
requirements and one pending acceptance card (linked to both) posted directly
in its leader-room conversation.

Showcase steps:
1. Open Smart Peter's leader room; the pending acceptance card is already in
   the conversation stream.
2. Click approve or reject on the card (optionally with a note / reject
   reason); the same card updates to approved + Boss note or rejected + reject
   reason.
3. `/acceptances` lists the same pending item as the inbox and links back to
   the conversation.

- `data.tar.gz` - snapshot of a throwaway Hub data directory.
- `token` - pinned boss token (`agb_preview_acceptance-card`).

Regenerate with `deploy/preview/make-fixture.sh acceptance-card`.
The seed script is `deploy/preview/seed/acceptance-card.mjs`.
