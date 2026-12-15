# S5 spike：agent 进程休眠与 runtime session resume

- 状态：**通过（2026-12-15，Claude + Codex 实测；Pi 会话持久化；DSH 控制面）**
- 目标：证明 runtime 自己持久化 chat session，进程退出后可用同一 session id resume；确定 idle 休眠边界
- 关联：[ADR-0011](../decisions/ADR-0011-hub-node-execution.md)、[D8](../../stage3/D8-hub-node-execution.md)
- 代码：`internal/runtime/adapters/{claude,codex,pi}`、`internal/runtime/supervisor.go`
- 测试：`internal/runtime/adapters/...`、`internal/runtime/dsh_integration_test.go`

## 假设

1. runtime 自己持久化 session，session id 在进程退出后保持有效；
2. 用同一 session id 重启 CLI 可继续原对话；
3. 不同 runtime 的 session 目录/清理策略不同；
4. session 丢失可明确检测，不自动伪造上下文。

## 实验与证据

### Claude Code（真实模型）

环境：`claude 2.1.333`，本机登录态。

第一轮（新进程）：

```bash
SID=$(uuidgen | tr 'A-Z' 'a-z')
claude -p "记住一个数字：37。只回复 OK。" \
  --session-id "$SID" --output-format json
```

结果：`result: "OK"`；`session_id: 2e0c893a-9819-4c32-bf67-bfb57346591f`；进程退出。

第二轮（**新进程，无原进程**）：

```bash
claude -p "刚才让你记住的数字是多少？只回复数字。" \
  --resume 2e0c893a-9819-4c32-bf67-bfb57346591f --output-format json
```

结果：`result: "37"`；`session_id` 保持不变。

丢失 session：

```bash
claude -p "hi" --resume 00000000-0000-4000-8000-000000000000
```

结果：`No conversation found with session ID: ...`，失败可明确检测。

结论：Claude chat session 跨进程持久，session id 可 resume；session 丢失报错可识别。

### Codex CLI（真实模型）

环境：`codex-cli 0.134.0`，本机 ChatGPT 登录态。

第一轮（新进程）：

```bash
codex exec --json --skip-git-repo-check -s read-only "记住一个数字：37。只回复 OK。"
```

结果：`thread.started` `thread_id=01a27793-5829-7e11-aec1-19a366465d22`；`agent_message: "OK"`；进程退出。

第二轮（**新进程，无原进程**）：

```bash
codex exec resume 01a27793-5829-7e11-aec1-19a366465d22 --json --skip-git-repo-check \
  "刚才让你记住的数字是多少？只回复数字。"
```

结果：`thread.started` 仍为同一 thread；`agent_message: "37"`；上下文跨进程恢复。

丢失 session：

```bash
codex exec resume 00000000-0000-4000-8000-000000000000 --json --skip-git-repo-check "hi"
```

结果：退出码 1，`thread/resume failed: no rollout found for thread id ...`。

### DSH（真实 Host，控制面）

命令：

```bash
AG_RUN_DSH_INTEGRATION=1 go test ./internal/runtime/ -run TestRealDSHControlPlaneAndMCP -v
```

结果：`real dsh ready session=ag-ag-real1-mxo3cad6-26f0de`；DSH Host/插件/MCP 发现通过。

限制：该测试不使用模型凭据，未执行真实模型回合；DSH 模型回合 resume 仍需 provider 凭据后补。

### Pi CLI（已安装，会话持久化；模型被余额阻塞）

安装（2026-12-15）：

```bash
npm install -g @earendil-works/pi-coding-agent@1.6.0
ln -s .../bin/pi ~/.local/bin/pi
pi --version  # 1.6.0
```

本机 `pi auth check --provider deepseek` 返回 `ready`，但真实模型调用返回
`402 Insufficient Balance`；`opencode-go` 等 provider 未登录。因此无法完成真实模型回答。

仍验证了 Pi 自身的 session 持久化：

- `pi --session-id <uuid> --session-dir ... --print` 创建
  `sessions/<timestamp>_<uuid>.jsonl`；
- session 文件包含该轮 user/assistant 消息；
- 进程退出后用同一 `--session-id` 重跑，识别到已有 session，不创建新 session；
- 模型调用仍因 402 失败，不影响 session 文件/恢复机制。

真实 Pi 模型上下文回答待余额/可用 provider 后补。

### Codex / Pi adapter 契约（fake）

```bash
go test ./internal/runtime/adapters/... -count=1
```

结果：全部 PASS。fake CLI 覆盖：
- `ready.sessionId`；
- 断线后 `--resume` / `thread/resume` / `--session`；
- resume 失败返回 `RESUME_FAILED`；
- 新 session fallback。

## 结论

1. **连续性来自 runtime 原生 session**：进程可以关闭，session 数据和 id 留在 Node 本地；
2. idle 休眠策略可行：关闭进程，消息到达用同一 session id resume；
3. Claude、Codex 真实跨进程 resume 已通过；
4. Pi 已安装且 session 文件跨进程持久，真实模型回答被 provider 余额阻塞；
5. DSH 拿到真实 Host session id，模型回合待凭据；
6. session 丢失明确报错，不自动从 Hub transcript 重建；
7. Node 需要保存 session id 与 session 清理/版本策略；Hub 只保存投影，不作为上下文来源。

## 风险

- runtime 升级可能使 session 不兼容；
- runtime 可能自动清理旧 session；
- 需要 Node 配置 session 保留策略与 `sessionState=missing` 降级。
