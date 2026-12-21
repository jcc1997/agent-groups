# acceptance-card fixture

Showcase data for the updatable acceptance card (PR #56,
req_20261221T070009_cc70193d + n:1 supplement req_20261221T070639_b9538eaf):
a leader (`Smart Peter`) with a project, two requirements and one acceptance
card (linked to both) in its leader-room conversation.

The card starts **rejected**: the Boss already asked for another round, so the
card carries the reject reason and both requirements are back to open.

Showcase steps:
1. Open Smart Peter's leader room: the card shows `已打回` with the Boss reason.
2. Re-submit the same requirement set as the leader (the UI has no leader
   resubmit button; use the MCP call below with the pinned leader token). The
   **same** card goes back to pending with round+1, the new
   summary/howVerified/evidence, and no stale reject note. The previous reject
   stays in the acceptance audit trail.
3. Approve or reject that same card in the UI: it resolves in place again.
4. `/acceptances` shows the item as rejected before step 2 and submitted after.

## Reproducing the leader resubmission

`token` is the Boss token and `leader-token` is Smart Peter's pinned token:

```sh
BASE=https://43-153-79-19.sslip.io:9000   # this preview's URL
FIX=deploy/preview/fixtures/acceptance-card
BOSS_TOKEN=$(cat "$FIX/token")
LEADER_TOKEN=$(cat "$FIX/leader-token")
```

Find the rejected showcase card and its requirement ids (Boss API):

```sh
curl -s -H "Authorization: Bearer $BOSS_TOKEN" \
  "$BASE/api/v1/acceptances?status=rejected" | jq .
# acceptances[0].id              -> card / acceptance id
# acceptances[0].requirementIds  -> the two requirement ids to resubmit
```

Re-submit that exact set as the leader (MCP). Because the leader, room and
requirement set all match, this updates the rejected card instead of creating a
new one:

```sh
curl -s "$BASE/mcp" \
  -H "Authorization: Bearer $LEADER_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"acceptance_submit","arguments":{"requirementIds":["<req-1>","<req-2>"],"summary":"第二轮：补多需求关联测试与回归范围","howVerified":"go test ./... && make check","evidence":["cmd:go test ./...","cmd:make check"],"branch":"feat/acceptance-conversation-flow"}}}'
```

Replace `<req-1>/<req-2>` with the ids from the previous step, in the same
order. The card in Smart Peter's room returns to pending (round 2) and
`/acceptances` shows it submitted again.

- `data.tar.gz` - snapshot of a throwaway Hub data directory.
- `token` - pinned Boss token (`agb_preview_acceptance-card`).
- `leader-token` - pinned leader token (`agl_preview_acceptance-card`).

Regenerate with `deploy/preview/make-fixture.sh acceptance-card`.
The seed script is `deploy/preview/seed/acceptance-card.mjs`.
