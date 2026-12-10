# B7 真机验证记录（2026-12-10）

- 环境：macOS arm64；`bin/agent-groups`（commit c68ef0d 前后）；真实 hub（非 fake runtime，`AG_E2E_FAKE_RUNTIME=1` 仅用于 docker 工具调用 leader）；临时数据目录；`AG_FAKE_DOCKER` 未设置（真实 docker）
- 真实 runtime 版本：claude 2.1.333、codex-cli 0.134.0、dsh 0.2.2-rc.5；pi 未安装、无 provider key（外部阻塞）
- 方法：每个 runtime 创建 leader → start → 等 idle → boss 发一条「请只回复 PONG」→ 轮询房间回复 120s

## 结果总览

| 项 | 结果 | 说明 |
|---|---|---|
| Claude 真机回合 | ❌ 失败 | 回合结束但无房间回复；adapter 日志显示 `permission_denied` 拒绝 `mcp__platform__room_say`（未执行工具） |
| Codex 真机回合 | ⚠️ 未通过（行为待确认） | turn.end 正常（40s/15s），但 toolCalls=[]、无 outbound；模型只输出 assistant text（D2 §8.1 场景），需确认是模型行为还是 MCP 工具不可见 |
| DSH 真机回合 | ❌ 阻塞 | plugin 投递成功、turn 结束 0–1s 无工具调用；per-agent profile `cordis.patch.yml` 无 model/provider（leader 创建时 model/provider 为空），无 provider key 环境；无法确认 Host 模型路径 |
| Pi | ⛔ 外部阻塞 | 本机无 `pi` CLI、无 provider key 环境 |
| Docker 镜像构建 | ❌ 失败 | `docker build` exit 1；`image_build` 的 context/dockerfile 未按项目 workspace 绝对路径解析（在 hub 进程 cwd=repo 根执行），日志只有 `status=failed` 无构建输出 |
| Docker mount/clone | ⏸ 未执行 | 依赖镜像构建先修复 |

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

## 修复项（待办）

1. **Claude**（runtime-layer）：配置 MCP 时需把平台工具加入 `--allowedTools`（`mcp__platform__<tool>`，可通过 MCP `tools/list` 动态获取）；当前只在无 MCP 的 hermetic 模式设置 allowedTools。
2. **Codex**（验证）：用显式指令「请调用 room_say 工具发送 PONG，不要只输出文本」重跑，并用 MCP 日志确认 tools/list 是否被 codex 加载；若仍 text-only，记录为模型行为并纳入 D2 §8.1 风险验证结论。
3. **DSH**（产品/配置缺口）：leader 未指定 model/provider 时 per-agent profile 无模型；需定义「runtime 默认模型」来源（如全局配置 `[runtime]` 或创建时必填 + 明确报错），并记录 provider key 依赖；本机无 key 无法真机验证。
4. **Docker**（hub-backend）：`image_build` 的 context/dockerfile 解析为项目 workspace 绝对路径；构建失败时把 docker 输出写入 `logs/images/<id>.log`（可诊断）。
5. Pi：外部阻塞（安装 + 凭据），需 boss 提供环境或批准例外。

## 附：验证命令

```bash
make build
./bin/agent-groups hub --data-dir /tmp/ag-real-smoke --port 46060   # AG_E2E_FAKE_RUNTIME=1 仅 docker 部分
# 每个 runtime：POST /api/v1/agents {name,runtime} → /start → 轮询 /agents/{id} → 发消息 → 轮询房间消息
```
