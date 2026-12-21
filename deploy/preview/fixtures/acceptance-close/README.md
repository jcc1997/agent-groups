# acceptance-close fixture

Showcase data for closing an acceptance (撤回 = 关闭, Boss 2026-12-21): a leader
(`Smart Peter`) with a project, two requirements and two acceptance cards in its
leader-room conversation.

- **Closed card**: `acceptance_withdraw` was already called. The card shows
  `已关闭` (internal status `withdrawn`), its requirement is back to `open` and
  the item is gone from `/acceptances`.
- **Pending card**: linked to a second requirement and still `submitted`, left
  for the live close + reopen demo.

Showcase steps:
1. Open Smart Peter's leader room: the first card shows `已关闭`, the second is
   pending (`等待你验收`).
2. Close the pending card as the leader (the UI has no leader close button; use
   the MCP call below with the pinned leader token). The **same** card turns
   `已关闭`, its requirement returns to `open`, and `/acceptances` drops the
   todo.
3. Submit the same requirement set again (`acceptance_submit`): a **new** card
   appears in the room (new message/acceptance id, `round+1`) while the closed
   card stays closed - the closed card is never reused.

## Reproducing steps 2 and 3

`token` is the Boss token and `leader-token` is Smart Peter's pinned token:

```sh
BASE=https://43-153-79-19.sslip.io:9000   # this preview's URL
FIX=deploy/preview/fixtures/acceptance-close
BOSS_TOKEN=$(cat "$FIX/token")
LEADER_TOKEN=$(cat "$FIX/leader-token")
```

Find the pending card and its requirement id (Boss API):

```sh
curl -s -H "Authorization: Bearer $BOSS_TOKEN" \
  "$BASE/api/v1/acceptances?status=submitted" | jq .
# acceptances[0].id              -> card / acceptance id
# acceptances[0].requirementIds  -> the requirement id to resubmit
```

Close it (step 2; this is `acceptance_withdraw` - the card flips to `已关闭`):

```sh
curl -s "$BASE/mcp" \
  -H "Authorization: Bearer $LEADER_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"acceptance_withdraw","arguments":{"acceptanceId":"<card-id>"}}}'
```

Re-submit the same requirement set (step 3; a new card, not the closed one):

```sh
curl -s "$BASE/mcp" \
  -H "Authorization: Bearer $LEADER_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"acceptance_submit","arguments":{"requirementIds":["<req-id>"],"summary":"关闭后重开：第二轮验收","howVerified":"go test ./...","evidence":["cmd:go test ./..."],"branch":"feat/acceptance-close"}}}'
```

The response's `acceptanceId`/`messageId` differ from the closed card and
`round` is one higher. `/acceptances` lists the new card as submitted again.

- `data.tar.gz` - snapshot of a throwaway Hub data directory.
- `token` - pinned Boss token (`agb_preview_acceptance-close`).
- `leader-token` - pinned leader token (`agl_preview_acceptance-close`).

Regenerate with `deploy/preview/make-fixture.sh acceptance-close`.
The seed script is `deploy/preview/seed/acceptance-close.mjs`.
