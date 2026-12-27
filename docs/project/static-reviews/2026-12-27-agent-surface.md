# Agent 用户静态 review 记录 — 2026-12-27

从 T3 真实试跑的问题（Agent 不知道请求/裁决卡片的 wire 形状，只会发纯文字 Final Rollup）向外扩散，对「Agent 能读到的全部内容」做一次静态 review。按「Agent 也是平台用户」共识，结论分两层：

- **Hub 产品层**：所有用户的 Agent 都会遇到的平台问题（提示词、内置 skill、MCP 工具说明/schema、错误与通知文案、runtime adapter 工具暴露、权限校验）。
- **AG 项目自身层**：只有 Agent Groups 这个项目的开发方式会遇到的问题（Playbook、`.agents/skills`、试跑 harness/infra、项目文档）。

## 范围与方法

- 读 Agent 能读到的内容：`internal/domain/agents/prompts/*.md`、内置 9 个 skill、`prompt_layers.go` 的 HardRules/prompt 组装、delivery envelope（`internal/domain/delivery`）、MCP 工具名/描述/JSON schema（`internal/app/*.go` 的 `registerTool`，共 63 个工具）、工具错误与通知 hint、角色权限校验、`internal/hub/mcp.go` 的 tools/list、四个 runtime adapter 的工具暴露方式。
- 对照实现：逐项核对提示词/skill 中的工具名是否注册、工具描述是否与 handler 行为和权限一致、错误/hint 是否指向真实可用的工具。
- 另按 AG 项目自身视角检查 `.agents/skills/feature-acceptance`、`docs/project/playbook.md`、`docs/project/agent-as-user.md`、试跑 harness。

## Hub 产品层结论

| # | 级别 | 发现（Agent 看到 vs 实际） | 位置 | 处理 |
|---|---|---|---|---|
| H-1 | 高 | Claude adapter 的 `fetchPlatformToolNames` 用 `os.Getenv` 读 agent token，但 hub 内 driver 的 token 在 `cfg.Env`，实际永远拿不到 → 退回 `fallbackPlatformTools`（仅 17 项且含已删除的 `memory_capture`），Claude Agent 调 `issue_update`/`task_assign`/`knowledge_read` 等会被权限拒绝 | `internal/runtime/adapters/claude/claude.go:416-429, 389-396` | 修：`fix/claude-tool-allowlist` |
| H-2 | 高 | `room_say.mentions` 描述说「仅 boss/cos 的 mention 生效，用于强制召回 Leader」；实际 Leader 在团队房主对话用 `mentions` 选择接收的 Niuma（空=全体 Niuma），文本「@名字」不参与路由；`lead-niuma` skill 只说「@ 那位 Niuma」 | `internal/app/tools.go:61`、`internal/app/office_routing.go:124-131`、`skill/lead-niuma.md` | 修：`fix/agent-guidance-review` |
| H-3 | 中 | `talk-to-leaders` 把 `interrupt` 写成工具（用 \`interrupt\`），实际是 `room_say` 的顶层 boolean 参数 | `internal/domain/agents/skills/talk-to-leaders.md:12,17` | 修 |
| H-4 | 中 | `kickoff-project` 第 6 步落地工具清单漏 `agent_start`；Leader 创建后是 `created` 状态，不 start 不会运行 | `kickoff-project.md:10`、`agent_create` 描述 | 修 |
| H-5 | 中 | `delivery.failed` 通知 hint 让 Agent 用 `agent_retry`（不存在该工具/路由） | `internal/app/delivery_visibility.go:89` | 修：改指 `agent_start`/`delivery_requeue`/Boss 页面 |
| H-6 | 中 | 模型不可用错误通知 hint 让 Agent 用 `switch_model`（不存在）；实际 CoS 用 `agent_update` + `agent_start` | `internal/app/agent_error_events.go:184` | 修 |
| H-7 | 中 | `lead-niuma` 派 task 没写 `task_create`/`ownerAgentId`/`task_assign`，`do-task` 读 Brief 没写 `task_read`/`playbook_read`；Niuma 也没有「列出我的任务」的工具，taskId 只能靠 Leader 在消息里给 | `lead-niuma.md`、`do-task.md`、`tools_work.go` | skill 写明 task_create/owner/taskId；「my tasks」工具记为后续 |
| H-8 | 中 | `task_assign`（CoS 跳过检查）与 `task_update` 允许把任务 owner 设为可运行的 Leader/CoS，与描述「必须是 niuma」不符 | `internal/app/task_tools.go:699-716, 478-493` | 修：非自己且非 Niuma 拒绝 |
| H-9 | 中 | `task_create` 把角色不是 Niuma 的目标当「not runnable」，报 `X is idle` 并 hint「start/wake the agent first」；找不到目标也 hint start/wake | `internal/app/task_tools.go:216-217`、`task_truth.go:350-372` | 修：区分角色不符/找不到/状态不可运行 |
| H-10 | 中 | `worker_list` 描述漏「leader 专用」与 `status` 参数；`agent_create`/`worker_spawn` schema 漏 handler 已支持的字段 | `internal/app/team.go:28`、`agent_tools_m7.go:53` | 修 |
| H-11 | 中 | `knowledge_*` 描述缺 root/角色限制（boss root Niuma 不可读；agent root 本人可写，boss/project root 仅 Leader/CoS 可写）；`kb_*` 与 `knowledge_*` root=project 是同一项目知识库但互不指引 | `internal/app/knowledge_docs.go:27-70`、`knowledge_tools.go:63-96` | 修：描述补全并互相指引 |
| H-12 | 中 | `room_say` 描述未写各 kind 的角色限制（`notice` 仅 Leader 在 Leader 房；`handback` 仅 Niuma；`final_rollup`/`proposal` 仅 Leader；`decision` 由接收方/Boss）；`room_read` 把 site 房间写成「当前直聊房间」 | `internal/app/tools.go:46,54`、`internal/domain/rooms/rooms.go:103-113,199-205` | 修 |
| H-13 | 中 | `NOT_CAUGHT_UP` hint 让任意 Agent「用 room_enter 切换 site」，但 Niuma 调 `room_enter` 必被拒 | `internal/app/room_say_gate.go:256`、`room_enter.go:53-54` | 修：去掉该建议 |
| H-14 | 低 | `skill_update.slug` 描述说「仅能改自己创建的技能」，实现允许 Leader 改任何 Leader 创建的技能、CoS 改除 platform 外任何技能 | `internal/app/skills.go:59,86-97` | 修描述 |
| H-15 | 低 | `issues.go` 状态错误 hint 提「submit acceptance / Final Rollup」，没有 acceptance 工具；应指向 `room_say` final_rollup 请求卡 + decision | `internal/app/issues.go:131-132,143-144` | 修 |
| H-16 | 低 | `kb_index` 未限制角色（Niuma 也能重建索引），与写工具角色约定不一致 | `internal/app/knowledge_tools.go:368` | 修：Leader/CoS |
| H-17 | 低 | `board_edit` 只返回 `{projectId,path,changed}` 不返回 `href`，而 skill 说 URL 用工具返回的（只有 `board_read` 返回 Href） | `internal/app/board_tools.go:59-64` | 记录，后续 |
| H-18 | 已修 | 被打断/出错的回合在模型切换、restart 后不会自动续跑（T3 尝试 1），Agent 停在 idle/error，需要新消息 | T3 记录；`internal/app/delivery*`、runtime error 恢复路径 | 已解决：设计改为管理链负责 runtime 恢复，不再自动重放；Task 1 `feat/manager-continue` 合并 `42e41348`，Task 2 指引/通知 `fix/manager-guidance`；见下文「H-18 结果」 |
| H-19 | 待修 | Token 用量没有进入 Hub：OpenCode adapter 发出 usage / turn.end `usage`，但 `runtime.Event`/nodewire/Hub 没带、没有查询入口；试跑只能读每 agent 的 OpenCode DB | `internal/runtime/port.go:90`、`internal/app/turns.go`、`metrics.go` | 后续 issue：token 用量观测（只看 token，不算钱） |
| H-20 | 待修 | 请求/裁决卡片仍是自由 JSON parts（`content` 松散数组），无 schema oneOf 约束，只能靠提示词/skill/描述纠正 | `internal/app/tools.go:54`、`internal/domain/shared/types.go` | 后续 issue |
| H-21 | 待评估 | 无真实浏览器验收能力，Niuma 只能静态审阅 + HTTP 实测 | T3 两次项目的 Handback | 后续 Proposal |
| H-22 | 观察 | 所有角色 tools/list 看到全部 63 个工具（含仅 CoS 的管理工具），角色限制靠描述与调用时报错 | `internal/app/tools.go:106-122` | 本轮在 common.md 增加工具一览；按角色过滤 tools/list 记为后续 |
| H-23 | 观察 | OpenCode 侧 MCP 工具名带 `platform_` 前缀（如 `platform_task_read`），提示词/skill 用裸名；permission 规则已覆盖前缀，T3 未造成调用失败 | `internal/runtime/adapters/opencode/opencode.go`、T3 消息 | 不改 |

## AG 项目自身层结论

| # | 级别 | 发现 | 位置 | 处理 |
|---|---|---|---|---|
| A-1 | 中 | 验收 skill 写「拒绝须在同批消息带文字理由」，与平台校验（同一条消息，`ValidateDecisionContent` 只检查该消息文本）不一致 | `.agents/skills/feature-acceptance/SKILL.md:22` | 修：改「同一条消息」 |
| A-2 | 已修 | 验收 submit 参考文档仍是旧嵌套 `{type:"request",request:{...}}` 形状 | `.agents/skills/feature-acceptance/references/submit.md` | 已在 `77af3fb1` 修为平铺，本次复核通过 |
| A-3 | 中 | 试跑/验收文档仍把「成本（多少钱）」当指标；Boss 口径：**只看 token 消耗，不管多少钱** | `docs/project/trials/2026-12-27-t3.md`、`docs/project/playbook.md:77,88`、`agent-as-user.md` | 修：统一 token-only 口径 |
| A-4 | 中 | agent-as-user 共识没有写「静态 review 怎么做、两层归档」，本次没留记录入口 | `docs/project/agent-as-user.md`、`docs/README.md` | 修：补流程与记录索引 |
| A-5 | 中 | 试跑 harness 只在 `/tmp/ag-trials/`（硬编码本机路径、无归档约定），failover 脚本曾发裸 model 名、缺凭据需 resumable 手动修；T3 证据只靠临时目录保留 | `/tmp/ag-trials/t3.mjs`、`trial_lib.mjs`、`docs/project/trials/` | 记为后续 infra 项：harness 收进仓库、路径参数化 |
| A-6 | 低 | AG Playbook 没写「静态 review 结果按 Hub 产品 / AG 项目两层归档，先判断改哪边」；本次已在 agent-as-user 写明 | `docs/project/playbook.md`、`docs/project/agent-as-user.md` | 修（docs） |
| A-7 | 流程 | `fix/agent-guidance`（`77af3fb1`）合并后只跑 `make check`，完整 `make verify` 仍是 `398222d2` 基线 | `docs/engineering/ci.md` | 发布候选/整体验收前重跑 |

## 本轮修复分支

- Hub 产品层：`fix/agent-guidance-review`（H-2~H-16 的提示词/skill/描述/提示/校验 + 测试）、`fix/claude-tool-allowlist`（H-1）。
- AG 项目自身层：本次文档提交（A-1~A-4、A-6）。
- 后续 issue（同一份共识，不绕过）：H-20 卡片 schema 约束、H-21 浏览器验收、A-5 harness 归档、H-22 按角色过滤工具；H-18 已由 `feat/manager-continue` + `fix/manager-guidance` 解决（见下文）。

## 相关

- 共识与流程：[agent-as-user.md](../agent-as-user.md)
- 试跑记录：[2026-12-27-t3.md](../trials/2026-12-27-t3.md)

## 本轮修复结果（2026-12-27）

- **Hub 产品层 H-1**：`fix/claude-tool-allowlist`（`c062c1cc`，合并 `4f683232`）——token 先读 `cfg.Env` 再退 `os.Getenv`（含 `AG_AGENT_TOKEN` 兜底），fallback 补全到当前 63 个工具（去掉 `memory_capture`），加 `TestFallbackPlatformToolsMatchesRegistry` 防漂移；独立 reviewer 确认无阻塞问题。`make check` 通过。
- **Hub 产品层 H-2~H-16**：`fix/agent-guidance-review`（`f76e7e5c` + review 跟进 `b6d8112a`，合并 `c0114f32`）——提示词/内置 skill 修正与「工具一览」、`mentions`/`interrupt`/`task_create`/`task_read`/`agent_start`/`board_*` 等，工具描述与 schema 对齐（role 限制、`kb_*`/`knowledge_*` 互指、`worker_list`、`skill_update.slug`），task owner 角色校验（`task_assign`/`task_update` 拒绝非 Niuma 且非自己；`task_create` 角色错误明确；不发 `task.assign.rejected` 审计），`kb_index` 限制 Leader/CoS，死工具 hint（`agent_retry`/`switch_model`）与非法的 `room_enter` 建议移除；同步更新 `docs/architecture.md`、`docs/collaboration.md`。独立 reviewer 意见已处理：`customSkills` schema 撤回（legacy 不生效）、`common.md` 工具一览权限补全、team-facing hint 只提 CoS、文档权限描述同步。`make check` 通过。
- **AG 项目自身层 A-1~A-4、A-6**：本次文档提交修正 `feature-acceptance/SKILL.md`（同一条消息）、`docs/project/agent-as-user.md`（token-only 口径 + 静态 review 两层流程）、`docs/project/playbook.md`（只记 token 消耗与耗时）、`docs/README.md`、`docs/project/trials/2026-12-27-t3.md`（去掉金额表述）；`docs/architecture.md`/`docs/collaboration.md` 同步（拒绝理由同一条消息、task owner 角色、`kb_index` 权限）。
- **Hub 产品层 H-19（token 用量观测，只看 token）**：`feat/token-usage`（`86e7f684` + review 修复 `b9d3f6ba`，合并 `4e1295ba`）——OpenCode adapter 从 `session.usage.updated` 的 session 累计值计算每回合 token 增量（跨 adapter 重启用持久化基线 `usage.json` 防重复计数；回退/取消屏障处理；取负保护）；`runtime.Event`/nodewire/hub 透传 additive `usage`；回合 end 记录写 `usage`；SQLite 新表 `agent_token_usage` 按 agent 累计（重启保留）；新 MCP 工具 `token_usage`（CoS 可查全部/任意，Leader 查自己/自己 Niuma，Niuma 只查自己）；只统计 input/output/reasoning/cacheRead/cacheWrite，不统计金额。reviewer 发现并修复了 session 恢复时重复计数问题。`make check` 通过（首跑 app 包 `TestT3bNotifiedSeqAntiLoop` 偶发失败，单跑与整轮重跑均通过）。
- **Hub 产品层 H-18（manager runtime controls + 指引/通知适配）**：
  - 设计（Boss 确认）：管理链负责 runtime 恢复——Niuma 归 Leader、Leader 归 CoS；runtime 只重试瞬时错误；管理者动作显式、可审计；恢复后不自动重放旧消息，用显式 `continue` 发送新的继续提示。
  - Task 1：`feat/manager-continue`（合并 `42e41348`）——Leader 新增 `worker_start`/`worker_restart`/`worker_continue`/`worker_reset_session`/`worker_archive`（严格只能操作自己名下 Niuma），`worker_config` 支持 `provider`；CoS 新增 `agent_restart`/`agent_continue`/`agent_reset_session`（不能操作 cos，对 Niuma 仅全局兜底）；`worker_list`/`agent_get` 带 `lastError*`；continue 语义、并发与审计见 `docs/architecture.md` 与 `docs/collaboration.md`。
  - Task 2：`fix/manager-guidance`——`agent.error` hint 按收件人和目标角色区分并保留 per-notice payload（收件人集合/去重不变）：Niuma→Leader 用 `worker_list` 看 `lastError`、`worker_config` 修 model/runtime/provider（`model_unavailable` 先 `node_list`）后 `worker_continue`/`worker_restart`，换节点/权限/凭据找 CoS；Niuma→CoS 说明已通知其 Leader 处理、仅在 Leader 需要换节点/权限/凭据或无法处理时协助（`agent_*` 兜底，并让 Leader 用 `worker_continue`）；Leader→CoS 用 `agent_get`/`agent_update`/`agent_continue`/`agent_restart`（`model_unavailable` 先 `node_list`）。`delivery.failed` hint 改为接收方管理者恢复/唤醒（Leader 对 Niuma 用 `worker_start`/`worker_continue`，CoS 对 Leader 用 `agent_start`/`agent_continue`）、操作者界面启动后重发或 CoS `delivery_requeue`；平台不自动重启/改派/重放。`NOT_CAUGHT_UP` hint 改为找各自管理者 restart/continue。`common.md`/`leader.md`/`cos.md` 与 `lead-niuma`/`talk-to-leaders` 补管理链职责、新工具与处理流程；测试覆盖三种角色 hint 的关键词/禁用词/权限、工具一览与 72 工具注册表一致、提示词/skill 预算与无 Boss 泄漏。`go test ./internal/app ./internal/domain/agents ./internal/hub -count=1` 通过。
- **仍待跟进（不绕过，按顺序排）**：
  1. H-20 卡片 schema 约束、H-21 浏览器验收、H-22 工具按角色过滤、H-17 `board_edit` 返回 `href`、H-7「我的任务」工具、H-24（pre-existing）Leader 用 `task_create`/`task_update` 指派的 Niuma 未限制必须属于自己、A-5 trial harness 收进仓库。
  - H-18 已移入上方修复结果；合并后对 PRD-03 / AG-07 等全局 review 后续项的复核见 [2026-12-27-global-review.md](2026-12-27-global-review.md)（本次不改该基线报告，也不把其中的新发现算作 H-18 修复）。
