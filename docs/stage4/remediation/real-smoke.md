# B7 真机验证记录（2026-12-10）

- 环境：macOS arm64；`bin/agent-groups`（commit c68ef0d 前后）；真实 hub（非 fake runtime，`AG_E2E_FAKE_RUNTIME=1` 仅用于 docker 工具调用 leader）；临时数据目录；`AG_FAKE_DOCKER` 未设置（真实 docker）
- 真实 runtime 版本：claude 2.1.333、codex-cli 0.134.0、dsh 0.2.2-rc.5；pi 未安装、无 provider key（外部阻塞）
- 方法：每个 runtime 创建 leader → start → 等 idle → boss 发一条「请只回复 PONG」→ 轮询房间回复 120s

## 结果总览（修复后复测，2026-12-10 20:12）

| 项 | 结果 | 说明 |
|---|---|---|
| Claude 真机回合 | ✅ PASS | 补 `--allowedTools mcp__platform__<tool>`（tools/list 动态获取）后：boss 发消息 → 模型调用 `room_say` → 房间收到 `PONG`（约 6s） |
| Codex 真机回合 | ✅ PASS | 设置 `[mcp_servers.platform] default_tools_approval_mode = "approve"` 后：先 tools/list，模型调用 `room_say` → `PONG`（约 12s）；此前默认未批准策略导致 `user rejected MCP tool call` |
| DSH 真机回合 | ⛔ 外部阻塞（产品校验已生效） | `start` 现在 fail-fast 返回 `RUNTIME_CONFIG_REQUIRED`（dsh 必须有 model+provider）。本机无 provider key 环境，无法跑真实模型回合；需 boss 提供凭据或批准例外 |
| Pi | ⛔ 外部阻塞 | 本机无 `pi` CLI、无 provider key 环境 |
| Docker 镜像构建 | ✅ PASS | 修复 context/dockerfile 解析为项目 repo 绝对路径；镜像 `ready`，失败日志包含 docker 输出（修复前只 `exit status 1`） |
| Docker mount/clone | ✅ PASS | 数据目录在 `$HOME`（Docker Desktop 共享路径）：mount 容器 `/workspace` 可见 repo 文件（Dockerfile/README/hello.txt）；clone 容器复制成功并 `cat hello.txt` → `hello-from-repo`；两者 exec 均 succeeded |
| 备注 | ⚠️ | 数据目录放在 `/tmp` 时 Docker Desktop 不共享该路径，bind mount 会得到空目录——正式使用默认 `~/.agent-groups` 不受影响；容器工具文档应说明数据目录需在 Docker 共享路径下 |

## 证据

### Claude（agent `ag_...5990775c`）

`logs/adapter-<agent>.log`：

```
[claude-adapter] start claude-adapter model=haiku session=... cwd=/tmp/ag-real-smoke/agents/.../work
[claude-adapter] spawned claude pid=... resume=false
[claude-adapter] ignoring non-JSON claude output: {"type":"system","subtype":"permission_denied","tool_name":"mcp__platform__room_say",...}
[claude-adapter] ignoring non-JSON claude output: {"type":"system","subtype":"permission_denied","tool_name":"mcp__platform__room_say",...}
```

turn 记录：`outcome=no_reply`、`toolCalls:[]`、`deliveredNoReply:true`（一次提醒后仍无 outbound）。

### Codex（agent `ag_...f39f3e49`）

turn 记录：`outcome=no_reply`、`toolCalls:[]`、duration 40s / 15s（提醒回合）；无 adapter 错误日志；`codex-home/config.toml` 已包含 `[mcp_servers.platform] url=... bearer_token_env_var=AG_AGENT_TOKEN`。

### DSH（agent `ag_...146bc35d`）

- `logs/dsh-<agent>.log` 空；plugin.log 显示 `delivered followup messageId=...` 两次（提醒）；
- turn 记录：`outcome=no_reply`、`toolCalls:[]`、duration 0–1s；
- `dsh-home/profiles/ag/cordis.patch.yml` 只有 `mcp-platform` 段，无 `agent-default-model` / `llm-pi-ai`（因为 `AgentSpec.Model/Provider` 为空，manager 不写模型 patch）；`env` 无 `*_API_KEY`。

### Docker 镜像

`image_build` 返回 `{imageId,status:building}`；`image_list` 最终 `status=failed`；`logs/images/<id>.log`：

```
status=failed
tag=smoke:mount
error=exit status 1
```

代码证据：`internal/infra/docker/docker.go:Build` 直接用 `req.ContextPath`（默认 `"."`）执行 `docker build -f Dockerfile .`，进程 cwd 为 hub 启动目录（repo 根），而 Dockerfile 位于 `<data>/workspaces/<projectId>/repo/`；`app/containers.go:toolImageBuild` 未解析为绝对路径，且失败日志未记录 docker stdout/stderr。

## 修复项（已修复/状态）

1. **Claude**（已修复）：MCP 模式下动态获取 tools/list 并写入 `--allowedTools mcp__platform__<tool>`（`internal/runtime/adapters/claude/claude.go`，含回归测试 `TestClaudeAllowlistsPlatformMCPTools`）。
2. **Codex**（已修复）：managed `[mcp_servers.platform]` 增加 `default_tools_approval_mode = "approve"`（平台工具是 agent 唯一出口，沙箱/审批仍约束 shell/文件动作），并通过 `-c sandbox_workspace_write.network_access=true` 允许 loopback MCP；真机复测 PONG。
3. **DSH**（产品校验已落地，真机待凭据）：`StartAgent` 对 dsh 缺 model/provider 返回 `RUNTIME_CONFIG_REQUIRED`（不再静默启动）；真实模型回合需 provider key 环境（`*_API_KEY`）——本机无凭据，外部阻塞。
4. **Docker**（已修复）：`image_build` context/dockerfile 解析为 `<data>/workspaces/<projectId>/repo` 绝对路径；构建失败把 docker 输出写 `logs/images/<id>.log`；mount/clone 真机验证 PASS（数据目录需在 Docker 共享路径下）。
5. Pi：外部阻塞（安装 + 凭据），需 boss 提供环境或批准例外。

## 附：验证命令

```bash
make build
./bin/agent-groups hub --data-dir /tmp/ag-real-smoke --port 46060   # AG_E2E_FAKE_RUNTIME=1 仅 docker 部分
# 每个 runtime：POST /api/v1/agents {name,runtime} → /start → 轮询 /agents/{id} → 发消息 → 轮询房间消息
```
