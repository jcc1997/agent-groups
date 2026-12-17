# OpenCode 常驻接入脚本（M10 真实 smoke + spike 探针；不参与构建）

**M10 已落地**：`internal/runtime/adapters/opencode` 现在是 per-agent 常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1` 的 v2 HTTP+SSE driver；`opencode run` one-shot 路径已删除（`serve --stdio` / `run` 对比见 `docs/stage5/opencode-persistent-spike.md`，该文档可能已随 M11 迁移/清理；标准见 `docs/runtime-integration-standard.md`）。

| 文件 | 作用 | 模型调用 |
|---|---|---|
| `real_smoke.mjs` | **M10 真实 Agent Groups 2-turn smoke**：hub + 自动 local node + 真 opencode；验证单常驻进程/同 session、`platform_room_say`/`whoami` MCP 调用、instructions marker、stop→start 同 session、turn 延迟、argv 无 `--auto`、stop 后无残留/无孤儿、无 `opencode run` 进程 | 2 个短 turn |
| `real-smoke-evidence.json` | 2026-12-17 PASS 证据快照（原始 root `/tmp/ag-opencode-persistent-final/run-MXRI1E2Z`） | - |
| `two_turn_probe.py` | 协议层探针：直接起隔离的 `serve --stdio --port 0`，经 v2 HTTP API + SSE 跑 2 个短 turn（同进程/同 session、instructions marker、流式事件、usage、stdin 关闭自退） | 2 个极短 turn |
| `acp_handshake.py` | `opencode acp` 的 stdio JSON-RPC `initialize` 握手与能力打印 | 0 |

## M10 真实 smoke 复跑

```bash
# 1) 构建二进制（Web 资产未变时可跳过 make build 的 pnpm 部分）
go build -ldflags "-X main.version=0.1.0-dev" -o bin/agent-groups ./cmd/agent-groups

# 2) 把 opencode.db 中 active opencode-go 凭据经 env 注入（不落盘、不打印）
export OPENCODE_API_KEY="$(python3 - <<'EOF'
import sqlite3, json, os, urllib.parse
p=os.path.expanduser('~/.local/share/opencode/opencode.db')
con=sqlite3.connect('file:'+urllib.parse.quote(p)+'?mode=ro', uri=True, timeout=3)
row=con.execute("select value from credential where integration_id='opencode-go' and active=1 order by time_updated desc limit 1").fetchone()
print(json.loads(row[0])['key'] if row else '')
EOF
)"

# 3) 跑 smoke（输出根目录 /tmp/ag-opencode-persistent-final/run-*；证据 evidence.json）
node test/spike/opencode-persistent/real_smoke.mjs
```

2026-12-17 实测（opencode v2.6.0，模型 `opencode-go/subq-savant-1.4-free`）：turn1 `whoami`+`room_say` 均 ok、回复含 agentId / 系统提示口令 / 标记；turn2 回忆 turn1 标记并再次 `room_say`；stop→start 同 session `ses_d7c27cd40ffe5u13F0qdWGsfBw`；单次运行内始终 1 个 `serve --stdio --port 0 --hostname 127.0.0.1` 进程、stop 后无残留、重启后新进程恢复同 session；无 `opencode run` 进程；argv 无 `--auto`；config 0600、无 token 字面量。证据摘要见 `real-smoke-evidence.json`。

## 协议层探针

```bash
python3 test/spike/opencode-persistent/two_turn_probe.py   # 需 opencode-go 凭据（读 opencode.db / auth.json，仅 env 注入）
python3 test/spike/opencode-persistent/acp_handshake.py    # 无需凭据、无模型调用
```

默认 scratch 目录 `/tmp/ag-opencode-persistent-spike`；`SPIKE_MODEL` / `SPIKE_BASE` 可覆盖。凭据绝不打印、不写文件；server 由 stdin 关闭退出，脚本会清理子进程组。
