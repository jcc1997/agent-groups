# Runtime conformance matrix (R1)

`matrix.json` is the machine-checked evidence manifest for
`TestRuntimeConformance`. The suite drives every production runtime
(`claude`, `codex`, `pi`, `dsh`, `opencode`) only through the public
`runtime.Manager` (Port) surface and asserts one shared contract:

```
start_ready → prompt/MCP/credential isolation → two consecutive turns →
followup → steer (native) → cancel then send again → timeout + recovery →
stop cleanup
```

## Evidence provenance

Only simulated evidence is used. No real CLI, model call, network route or
production credential is involved.

| Provenance | Meaning |
|---|---|
| `simulated_process` | Real driver code plus a fake vendor CLI process speaking the vendor protocol (JSONL stdio or HTTP+SSE). |
| `protocol_fixture` | Fake DSH Host/plugin speaking the hub unix-socket JSONL control-plane protocol. |
| `real_cli` | Never claimed by this suite. Real two-turn smoke belongs to R4 and is opt-in. |

The fake harnesses are the existing repository fixtures:

- `internal/runtime/adapters/claude/testdata/fakeclaude`
- `internal/runtime/adapters/codex/testdata/fakecodex`
- `internal/runtime/adapters/pi/testdata/fakepi`
- `internal/runtime/adapters/opencode/testdata/fakeopencode`
- `internal/runtime/testdata/fakedsh`

Test-only fixture knobs added for deterministic stages:

- per-turn hold files (`FAKE_CLAUDE_TURN_FILE`, `FAKE_CODEX_HOLD_FILE`,
  `FAKE_PI_HOLD_FILE`, `FAKE_OPENCODE_SLEEP_FILE`, `FAKE_DSH_HOLD_FILE`) so a
  turn can be kept open for mid-turn steer / cancel and released from the next
  turn; `fakedsh` runs a held turn asynchronously so `cancel` can reach it;
- `FAKE_DSH_TIMEOUT_FIRST` to let the fake DSH Host report a timeout
  notification (DSH has no Manager-side turn timer);
- allowlisted child-env dumps (`FAKE_CLAUDE_DUMP_ENV`, `FAKE_CODEX_DUMP_ENV`,
  `FAKE_PI_DUMP_ENV`, `FAKE_DSH_DUMP_ENV`) and `FAKE_DSH_DUMP_ENV` token keys so
  credential delivery can be asserted without printing the whole environment.

## Known gaps

See the `knownGaps` array in `matrix.json`; it is printed by the suite and
repeated in the PR body. The important ones:

- DSH timeout is a protocol-fixture notification; the Manager has no DSH turn
  timer.
- `codex` emits the `TURN_TIMEOUT` error event twice on a timed-out turn
  (terminal `turn.finished` is single) — reported for the adapter owner.
- Idle-steer semantics are not uniform across runtimes; R1 asserts the shared
  native mid-turn steer contract.
- Short timeout floors used by the suite are test-only seams; production
  defaults (30s floor) are unchanged.

## Run

```bash
go test ./internal/runtime -run 'TestRuntimeConformance' -count=3 -v
```

The output contains a `CONFORMANCE ROW` line per runtime (five rows) plus one
`CONFORMANCE STAGE` line per runtime × stage.
