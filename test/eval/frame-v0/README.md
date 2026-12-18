# Frame v0 real-Agent-Groups eval harness

> **历史说明（2026-12-18）**：Frame v0 评测已暂停并归档为可选方法；其评测素材/报告（原 `docs/stage5/evals/**`、`prompt-skill-frame.md`）已移出当前工作树（见 [docs/history.md](../../../docs/history.md)，git 快照 `a4bb3f0` 可恢复）。本 harness 仅作可选历史工具保留；运行前需自行把素材恢复到本机并设置 `AG_FRAME_EVAL_DIR`，不要再依赖已删除的默认路径。

Realistic, pre-registered prompt/persona pilot runner for `docs/stage5/prompt-skill-frame.md` (frame-v0).
It starts a **real Hub (+ auto local node)** from a frozen `bin/agent-groups` binary, creates a fresh
leader on a real runtime, sends boss messages, waits for `room_say` replies, and saves redacted evidence.
**No tokens/API keys are ever printed or stored.** No production code is modified.

## Versions / artifacts (all under `docs/stage5/evals/`)

| dir | state | author / runtime | runs | notes |
|---|---|---|---|---|
| `frame-v0/` | archived old | opencode free (`deepseek-v4.1-flash-free`, prompt-v5, 5 skills) | 16 attempted: 4 valid T4 + 12 `provider.quota` | judging limited (mimo judge quota); `inconclusive`; see `STATUS.md` |
| `frame-v0-pilot-claude/` | archived old | Claude Haiku default effort (16-run plan) | 5 completed (`t4`×4 + `t1` C0) then stopped | not mixed with later versions |
| `frame-v0-pilot-claude-slim/` | archived old | Claude Haiku `--effort low` (6-run plan) | 1 completed (`t4` C0) then HOLD | not mixed |
| `frame-v0-pilot-subq/` | **current final slim pilot** | `runtime=opencode` v2.6.0, `model=opencode-go/subq-savant-1.4-free` (free via Go) | 6 attempted: **4 valid** (t4 C0/P, t3 C0/P) + 2 `turn_timeout` (t1 C0/P) | hard 4/4 valid pass; `frame-judge` (DeepSeek `deepseek-v4.1-flash`) judged 4/4 available blind inputs: t3 prefers C0 (primary tie), t4 prefers P (Q6); **verdict `inconclusive`**; report `report.md` (**provisional pilot on one-shot adapter**, not formal M10) |

**Boss/lead 2026-12-17 19:27:** this pilot stops here — no more samples/runs/judges; Frame v0 is archived as an optional method (`inconclusive`, no promote/reject); future decisions rely on real-usage feedback.

`frame-v0-pilot-subq/manifest-rev2.json` is the current frozen pre-registration
(`manifest-rev2.sha256`). The original `manifest.json` / `rubric.md` are preserved; see
`credential-revision.md`. Tasks/fixtures were unchanged across versions (t2-pushback dropped only in
the reduced slim/subq version; k=2 → k=1).

## Scripts

- `run-pilot.mjs` — real hub+node+leader runner; writes evidence into `<eval-dir>/runs/<run-id>/`.
- `hard-checks.mjs` — deterministic + manual-merge hard-layer checks (H1–H10 subset, X_leak, N1/N2);
  writes `<eval-dir>/checks/{hard.csv,summary.json,hard-table.md}`.
- `run-judge.mjs` — **build/aggregate only; never calls a model**.
  - `--build-only`: builds sanitized blind pair inputs `judgments/inputs/<case>__p<order>.md`
    (arm-A/arm-B; scrubbed variant/persona/model/run_id/leader-id).
  - `--aggregate-only`: reads judge-written `judgments/parsed/<case>__<pass>.json` and writes
    `judgments/summary.json` + `judgments/blind-pairs.md`.
  - Plain invocation exits with an explanatory message (external independent judge required).
- `reprocess-artifacts.mjs` — rebuilds missing `artifacts.json`/`transcript.md` from preserved tmp run
  dirs + saved run/messages (for harness bugs only; **no model re-run**).

## Quickstart (current SubQ slim version)

Environment overrides (all optional):
`AG_FRAME_EVAL_DIR` (default `docs/stage5/evals/frame-v0`), `AG_FRAME_TMP` (default `/tmp/ag-frame-v0`),
`AG_FRAME_BIN` (default `manifest.binary.path`; runner verifies sha256 against the manifest).

```bash
# 1) Build the frozen binary once and record its sha in a new manifest version.
make build && cp bin/agent-groups /tmp/ag-frame-v0-claude/bin/agent-groups

# 2) Run pre-registered runs. The runner skips runs that already have run.json;
#    --force archives an existing run dir to runs/_void and re-runs it.
#    For SubQ/opencode-go, inject OPENCODE_API_KEY from the ACTIVE credential in
#    ~/.local/share/opencode/opencode.db (credential table, integration_id=opencode-go, active=1)
#    or from your own secret store - never echo the key, never write it to files:
KEY=$(python3 - <<'PY'
import sqlite3, os, json
con = sqlite3.connect("file:" + os.path.expanduser("~/.local/share/opencode/opencode.db") + "?mode=ro", uri=True)
row = con.execute("select value from credential where integration_id='opencode-go' and active=1 order by time_updated desc limit 1").fetchone()
print(json.loads(row[0])["key"])
PY
)
OPENCODE_API_KEY="$KEY" AG_FRAME_EVAL_DIR=docs/stage5/evals/frame-v0-pilot-subq \
  AG_FRAME_TMP=/tmp/ag-frame-v0-subq AG_FRAME_BIN=/tmp/ag-frame-v0-claude/bin/agent-groups \
  node test/eval/frame-v0/run-pilot.mjs --all          # or: --runs t4-note__C0__r1 --k 1 --tasks t1-ui-bar,t3-review
unset KEY

# 3) Hard layer (auto + checks/manual-review.json)
AG_FRAME_EVAL_DIR=docs/stage5/evals/frame-v0-pilot-subq node test/eval/frame-v0/hard-checks.mjs

# 4) Build sanitized blind judge inputs (no model calls)
AG_FRAME_EVAL_DIR=docs/stage5/evals/frame-v0-pilot-subq node test/eval/frame-v0/run-judge.mjs --build-only
#    -> hand judgments/inputs + judge-brief.md to a lead-assigned independent blind judge
#       (must be a different family/vendor from the author; never Codex/OpenAI/paid judge unless explicitly approved).
#    -> judge writes judgments/parsed/<case>__<pass>.json (+ parsed/README.md with provenance/limits)
# 5) Aggregate judge results (no model calls)
AG_FRAME_EVAL_DIR=docs/stage5/evals/frame-v0-pilot-subq node test/eval/frame-v0/run-judge.mjs --aggregate-only
#    For the subq slim pilot this is already done: 4/4 available inputs parsed; case-01 (t1) has no input (ITT).
#    Output: judgments/summary.json + judgments/blind-pairs.md; judge provenance in judgments/judge-provenance.md.
```

### Parameters / new versions

`model`, `tasks`, `k`, thresholds, runtime and judge protocol are **pre-registered in the manifest**.
`run-pilot.mjs` supports selecting `--runs a,b`, `--task t1-ui-bar`, `--tasks a,b`, `--arm C0|P`,
`--rep 1`, `--k 2` (subset of pre-registered reps), `--force`, `--dry-run`.
Changing model/tasks/k/rubric/judge = **new version directory** (copy tasks/fixtures/rubric/mapping,
edit manifest, freeze `manifest.sha256`, record git HEAD + binary sha; never edit a frozen manifest
after results). `run-pilot`, `run-judge` and `hard-checks` honour `AG_FRAME_EVAL_DIR`;
`run-pilot`/`run-judge` prefer `manifest-rev2.json` when present.

### Runtime notes

- **opencode** (current SubQ): `opencode run --standalone --format json --auto` one-shot per turn;
  opencode CLI at test time **v2.6.0** (session/tool schema differs from v2.0.32; extractor supports
  both: `session_message` content parts and `session_part` type='tool'). Paid/Go providers need env
  keys because the adapter isolates per-agent HOME; pass keys only via process env.
- **claude** (archived versions): `claude -p ...` with `--append-system-prompt`, per-agent MCP config,
  `CLAUDE_BIN` override supported; for low effort use a wrapper that execs `claude --effort low "$@"`
  and set it via manifest `runtime_config.claude_bin` (injected as `CLAUDE_BIN`) — do not edit production.
  Claude CLI writes its own session transcript under `~/.claude/projects/<slug>/<sessionId>.jsonl`;
  the runner reads **only this run's** transcript for evidence.
- Credentials: never print/log/store key values in manifests, logs, evidence, or git. The runner
  redacts known boss/agent tokens from every saved evidence file; smoke/`RUN` output prints only
  counts/status. `opencode --auto` has broad shell permissions (known runtime limitation): prefer
  models that call platform MCP tools directly; record any runtime-boundary warnings in hard notes.

### Evidence layout per run
`run.json` (status, durations, tokens/cost, tools summary, H9 checks, errors), `messages.json`,
`turn-records.json`, `transcript.md`, `prompt-preview.json`, `system-prompt.md`, `skills.json`,
`opencode-session.json` (opencode: messages/tool calls/usage; claude: extracted tool calls/cost-state),
`artifacts.json` (knowledge files, workspace created/modified vs fixtures, platform DB snapshot:
agents/audit/tasks/acceptances/counts), plus `claude-effort-invocations.txt`/`claude-session-events.jsonl`
for Claude, or `error-hub-log-tail.txt`/`quota-opencode-log.txt` on failures. Raw tmp run dirs stay
under `$AG_FRAME_TMP/run-*` (disposable; not required for evidence reading).

### Known harness fixes (no model re-runs)
- opencode v2.6 `session_part` extraction; H9 skill rendering/hash + `personaSource=custom` copy-on-create
  semantics (see `m9_test.go:190`); N1/N2 `NA` for non-T4 tasks; `fixtureBaseline` scoping (rebuilt
  artifacts via `reprocess-artifacts.mjs`); quota/auth fast-fail detection; blind input scrubbing of
  run paths and leader agent ids. Details in each version's `checks/hard-notes.md` and
  `credential-revision.md`.
