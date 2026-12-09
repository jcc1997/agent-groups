# DSH adapter（S2 spike）

> 2026-12-07 变更：`approval` 已移出 adapter 契约（统一由平台 approval MCP server 提供）；本文 capability 中旧的 approval 字段作废，以 `CONTRACT.md` / `ADR-0002` 为准。


- 实现：`docs/stage2/spike/s2/adapters/dsh/`（Go，stdlib）
- 驱动方式：**`dsh headless --json` 每次 send 拉起一个真实 DSH 回合**（隔离 `DSH_HOME` + profile patch）
- 模型：`opencode-go / deepseek-v4.1-flash`（最便宜可用；官方 deepseek key 余额为 0，不可用）
- 能力声明：`followup:true, steer:false, resume:true, cancel:true, approval:false`

## 做了什么

1. 每次启动：`<agentCwd>/dsh-home` 初始化 `headless` profile（`dsh plugin --profile headless list`，幂等）；
2. 生成 `model-patch.yml`，把 `opencode-go` provider（`apiKeyEnv: OPENCODE_GO_API_KEY`）与默认模型写进去；
3. 收到 `send`：spawn `dsh headless --patch <patch> --json [--session-id <id>] <text>`，解析 NDJSON：
   - `session` → 记录 sessionId（下次 send 用 `--session-id` 续会话）；
   - `status.turn_start/turn_end` → `turn.start` / `turn.end`；
   - `text` / `final.text` → `text` 事件。
4. 收到 `stop` / SIGTERM：kill 当前 dsh 子进程，退出 0。

## 坑（已验证）

1. **`--patch` 必须在 `--json` 之前**：`dsh headless --patch <file> --json ...`；放到 `--json` 之后会被 forward 给 headless app，报 `unknown option '--patch'`。
2. `--patch` 不是全局 launcher 参数（`dsh --patch ... headless` 会报 `--profile <name> is required`）。
3. 隔离 `DSH_HOME` 需要先初始化 profile，否则 headless 没有 profile；初始化命令幂等。
4. 官方 DeepSeek key 余额为 0；必须用 `OPENCODE_GO_API_KEY`（opencode-go 网关）。
5. headless 每次 send 一个进程，冷启动约 2–5s；resume 用 `--session-id`。

## 验证证据

```bash
# 单 adapter 冒烟（fake hub）
node tools/adapter-smoke.mjs --adapter adapters/dsh/adapter --runtime dsh \
  --model deepseek-v4.1-flash --provider opencode-go
# => ok:true, sawPong:true, elapsed 5817ms

# hub + adapter（真实 HTTP）
# create agent ready 0.5s；send 后 turn.end + texts ["PONG","PONG"] => PASS
```

## 限制 / 未验证

- steer：headless 路径不支持中途插入；DSH steer 需要 Host-only 插件（MVP 已验证），S3 接插件路径后再打开 `steer`。
- approval：headless 未接审批桥接窗口。
- 真实长会话恢复（多次 resume）未压测。
