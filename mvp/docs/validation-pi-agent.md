# 验证：pi agent 能否作为第三类运行时（task-27）

- 状态：生效 · 2026-11-24
- 依据：task-27；六条硬指标（外部可驱动、常驻、原生 steer、可恢复、按 agent 注入配置/工具、审批可截获）；DSH/Codex 的同类结论见 `docs/validation-agent-process.md`、`docs/validation-codex-runtime.md`、`docs/validation-recovery.md`
- 范围：只回答「pi agent 能不能接、怎么接」；不写平台代码、不改 pi 源码。实测脚本在 `spike/pi-agent/`，证据在 `spike/pi-agent/results/` 与 `spike/pi-agent/run/current/`
- 非目标：TUI 体验、并发压测、多机部署、pi 的 Radius/share 云功能
- 环境：macOS（darwin 25.2.0）arm64；Node v24.14.0（fnm）；`@earendil-works/pi-coding-agent 1.6.0`（本地 npm 安装，未用全局/管理员）；T1–T5 用本地 OpenAI-compatible mock provider（不联网、不花模型钱），T6 用真实 OpenRouter `deepseek/deepseek-v4.1-flash` 冒烟

> **一句话结论：能。** pi 自带 `--mode rpc` 的 JSONL 外部驱动协议，六条硬指标全部实测通过（**79/79 checks**，`node spike/pi-agent/scripts/run-all.mjs` 退出码 0，15.3s）。接入成本 ≈ 一个 adapter + 一个约 13 行的 permission-gate extension + 每 agent 一个 agent 目录，**不需要改 pi 源码**。
> 两处必须先认的风险：① pi **原生没有权限系统、没有沙箱**（和 DSH 同类的「没有审批来源」空洞，必须外部补闸门 + 环境边界）；② 恢复时 **pi 没有会话所有权锁**（两个进程能同时写同一 session 文件，平台必须保证旧进程已死再 resume）。

---

## 0. 结论三栏

### 0.1 六指标矩阵（先看这张）

| # | 硬指标 | 结论 | 关键证据（一句话） | 测试 |
|---|---|---|---|---|
| 1 | 外部可驱动 | **能** | `pi --mode rpc` 子进程跑 JSONL：外部 `prompt`/`get_state`/`get_entries`/`get_session_stats` 全部有响应；另有 print/json 模式与 TS SDK 两条路 | T1（18/18） |
| 2 | 常驻 | **能** | 同一进程 4 轮往返、空闲 3s 后仍在、`agent_settled`×4、PID 不变、无回合结束即退出 | T1 |
| 3 | 原生 steer | **能** | bash 工具执行中 `steer` → `disposition:"queued"`，同一 run（`agent_start=1`）下一步模型请求第 5 条消息就是 steer，工具结果保留，模型改口；空闲 steer 排队后随下一 prompt 生效；`abort` 3ms 打断工具且进程可继续 | T2（15/15） |
| 4 | 可恢复 | **能** | SIGKILL 后同一 agent 目录 + `--session <file>` 或平台自定 `--session-id <id>` 接回：sessionId 不变、上下文暗号在、身份三层在、bash+MCP 工具在；工具执行到一半被打断也能恢复 | T3（13/13） |
| 5 | 按 agent 注入 | **能** | 一 agent 一进程 + 一 `PI_CODING_AGENT_DIR` + 一 cwd：A 只看到 `mcp__demo_a__whoami_a`，B 只看到 `agent_b_tool`，C 被 `--tools read` 裁到只剩 `read`；身份（APPEND_SYSTEM/agent AGENTS.md/cwd AGENTS.md）互不串 | T4（13/13） |
| 6 | 审批可截获 | **能，但要自带闸门** | extension 的 `tool_call` 钩子 + `ctx.ui.confirm` 在 RPC 模式变成 `extension_ui_request`/`extension_ui_response`：deny 真拦（副作用文件未生成、模型收到可理解原因）、allow 真执行、MCP 工具同样过闸；**没有闸门时 pi 什么也不问直接执行**（原生空洞） | T5（13/13） |
| 附 | 真实模型 / 中文 / 成本 | **能** | 真实 provider（OpenRouter）中文回合 + bash 工具：2.35s 完成、工具输出 `真实模型-你好`、provider 回报成本 $0.000141、会话落盘 | T6（7/7） |

**判断**：pi 可以作为**第三类运行时（leader 或 niuma）**接入；它是三个候选里「外部驱动接缝最完整」的一个（协议内置、无需像 DSH 那样写 Host 插件或像 Codex 那样接 app-server）。真正的接入工作不在驱动，而在**安全姿态**（审批闸门 + 环境边界）和**恢复所有权**（平台侧锁）。

### 0.2 能（实测通过）

| # | 结论 | 关键证据 |
|---|---|---|
| A1 | **外部驱动接缝是现成的**：`pi --mode rpc` 用 strict JSONL（stdin 命令 / stdout 响应+事件），有 `prompt`/`steer`/`follow_up`/`abort`/`get_state`/`get_entries`/`switch_session`/`get_session_stats` 等命令；命令带 `id` 可关联，事件流含 `agent_start/turn_start/message_update/tool_execution_*/agent_end/agent_settled` | T1；原始行见 `run/current/t1-resident/resident/events.jsonl`；协议文档 [rpc.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/rpc.md)、[rpc-commands.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/rpc-commands.md) |
| A2 | **常驻成立**：一个 RPC 进程连续 4 轮（每轮 `agent_start`=1、`agent_settled`=1）、期间空闲 3s 不退出、sessionId 全程不变、messageCount 9；进程在回合结束后不会自行退出，只有 stdin EOF/SIGTERM 才走有序关闭 | T1 检查 1.1–2.7 |
| A3 | **steer 语义与 DSH/Codex 等价**：在 `tool_execution_start` 后发 `steer`，回执 `{"disposition":"queued"}`，`queue_update` 事件可观测；steer 作为用户消息排在工具结果之后、下一次 LLM 调用之前；整段只有 1 次 `agent_start`（没有重启），turn 内出现第 2 次 `turn_start` 属正常（=同一 run 的下一步）；最终回复 `STEER_SEEN_7788` | T2 检查 3.1–3.10；`run/current/t2-steer/steer/events.jsonl` |
| A4 | **steer 不丢已工作**：模型第二次请求里 `tool result` 仍在（`toolIdx=3`），steer 消息在 `steerIdx=4`，`toolKept=true` | T2 检查 3.6–3.7 |
| A5 | **空闲时 steer 也不会丢**：`agent_settled` 之后发 `steer` 仍返回 `queued`，下一次 `prompt` 的模型请求里能看到这句话（真实发送时机 = 下一轮，不是被吞） | T2 检查 3.11–3.12；`results/edges.json.idleSteer` |
| A6 | **打断（abort）可用且原子**：bash `sleep 20` 执行中 `abort` 3ms 返回；`agent_settled.aborted=true`；工具结果 `isError:true, "Command aborted"`；随后同一进程还能开始新回合（`POST_ABORT_5`） | T2 检查 3.13–3.15；`results/report.json` T2.evidence.abort |
| A7 | **恢复成立（按 session 文件 / 按平台 id 两条路）**：SIGKILL 后新进程 `--session <file>` 接回，sessionId 相同、messageCount 不清零；模型请求里暗号/身份/工具全在；`--session-id platform-agent-4411` 可由平台指定 session id，重启后按 id 接回 | T3 检查 4.1–4.13；`run/current/t3-recovery/` |
| A8 | **恢复后工具不丢**：重启后的模型请求 tool 列表仍为 `read,bash,edit,write,mcp__demo_r__whoami_r`（5 个），MCP 工具也在 | T3 检查 4.9 |
| A9 | **每 agent 注入成立**：3 个独立 pi 进程，A 的 tool 列表 `read,bash,edit,write,mcp__demo_a__whoami_a`，B 的 `…,agent_b_tool`，C 只有 `read`；A/B/C 的 sessionId 与 PID 互不相同；身份三层标记各自命中、互不串 | T4；`results/report.json` T4.evidence |
| A10 | **MCP 是每 agent 的、且真能调用**：agent 级 `<PI_CODING_AGENT_DIR>/mcp.json` 里挂 stdio MCP（exposure=`direct`），A 的模型请求看到 `mcp__demo_a__whoami_a` 且调用返回 `MCP_ANSWER_AGENT_A` | T4 检查 5.3/5.6；`scripts/mock-mcp-server.mjs` |
| A11 | **审批可截获且双向回执真实生效**：扩展 `tool_call` 钩子 `await ctx.ui.confirm(...)` → stdout `extension_ui_request{method:"confirm",title,message}`，外部回 `extension_ui_response{confirmed:false}` → 工具 `isError:true`、副作用文件未生成、模型收到「未获平台批准」并可继续；回 `confirmed:true` → 副作用文件真落盘 | T5 检查 5.1–5.8；`run/current/t5-approval/{deny,allow}/events.jsonl` |
| A12 | **MCP 工具调用走同一条审批闸门**：模型调用 `mcp__demo_g__whoami_g` 前也收到 `extension_ui_request`，deny 后工具被拦、模型收到原因 | T5 检查 5.12–5.13（`run/current/t5-approval/mcp-gate/`） |
| A13 | **交付语义接缝齐**：`get_entries` 返回 append-only 会话条目（带稳定 `id`/`leafId`），`get_entries{since:leafId}` 返回空 → 条目 id 可作 hub 的**持久水位**；`get_session_stats` 返回 token/cost/contextUsage 可接计量 | T1 检查 1.11–1.13 |
| A14 | **成本/用量可观测**：真实模型那轮 provider 回报 input 64 / output 11 / cacheRead 7296 / cost $0.000141（`totalFromProvider:true`），pi 把它归到 assistant 消息 usage 并可经 `get_session_stats` 汇总 | T6 evidence.usage |
| A15 | **不绑厂商云**：pi 本体 MIT、本地进程；T1–T5 全部在 `--offline`+`PI_OFFLINE=1` 下用本地 `127.0.0.1` mock 端点跑通（模型侧不碰外网），说明接**本地 OpenAI-compatible 端点**（vLLM/Ollama/LM Studio 一类）的线路可行；pi.dev 只在自动更新模型目录/版本检查/共享会话时涉及，可关 | T1–T5 全跑；[environment-variables.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/environment-variables.md)、[sessions.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/sessions.md) |

### 0.3 不能 / 边界（实测过，确实不行或被设计排除）

| # | 结论 | 卡在哪 / 证据 |
|---|---|---|
| 1 | **pi 原生没有权限系统，不会「默认问」**：不挂闸门时 bash 直接执行，客户端收不到任何审批请求 | T5 `noGate`：`uiRequests=0`，`isError=false`，副作用文件已生成。官方明说「Pi does not include a built-in permission system…by default runs with the permissions of the user」（[README](https://github.com/earendil-works/pi#permissions--containerization)、[security.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/security.md)） |
| 2 | **pi 没有内置沙箱**：工作目录只影响资源发现，不限制命令访问其它路径 | 同上 security.md；要边界只能容器/VM/独立 OS 用户（官方给了 Gondolin micro-VM / Docker / OpenShell 三种，[containerization.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/containerization.md)，本次未实测） |
| 3 | **审批闸门只是策略接缝，不是安全边界**：一旦允许 bash，闸门规则可被 shell 整体绕过（`bash cat`/`sed`/重定向）。与 `docs/validation-tool-gate.md` 对 DSH 的结论同构；解法同样是「不给万能执行器 + 环境隔离」，不是靠 extension | 设计结论（pi 官方文档同口径），本次未重复实测绕过演示 |
| 4 | **没有会话所有权锁**：两个 pi 进程可以同时打开同一 session 文件、都存活、都往同一文件追加（我们构造了 `--session <file>` 双开），pi 不报 `SessionAlreadyOwned` 一类错误 | `results/edges.json.ownership`、`results/ownership.json`：p1/p2 均 alive、同一文件行数增长；源码 `session-manager.ts` 无锁逻辑（只读源码确认）。**平台恢复必须先确认旧进程死亡** |
| 5 | **恢复不是「重连」，是「重启 + 接回」**：RPC 客户端进程死掉后 pi 进程也跟着死；平台必须自己记 agent 目录与 session id 并重启 | T3 手法即如此；`pi` 也提供 `switch_session`/`new_session`/`fork`/`clone`，但不在进程存活期间跨进程共享会话 |
| 6 | **审批不答就一直挂**：`extension_ui_request` 是阻塞式对话框，客户端不回就永远挂在工具调用上；只能靠 extension 的 `ui.confirm(..., {timeout})` 或平台超时后主动 `abort`（pi 文档给了 timeout/AbortSignal，见 [extensions.md 对话框](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/extensions.md)） | 文档确认 + 我们的客户端所有请求都显式应答；「不答」未实测，按设计必须平台兜底 |
| 7 | **中文只到内容层**：模型输出/中文提示/中文 APPEND_SYSTEM 都正常（T4/T6），但 CLI/TUI/文档**没有中文界面**（`pi --help`、docs 均英文，未见 i18n 配置） | T4/T6 + `spawnSync(pi,--help)` 输出 |
| 8 | **不是 DSH 式「同进程插件」接缝**：pi 的扩展是跑在 pi 进程内的 TS（jiti 加载），跨进程只能走 RPC/SDK；平台工具建议统一做成 MCP（我们已验） | T4/T5；[extensions.md](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/extensions.md) |

### 0.4 未验证（没跑或环境不允许，不当作结论）

| # | 项 | 原因 / 下一步 |
|---|---|---|
| 1 | 真实工具调用回合里的 steer（T2 用确定性 mock 控制时序） | mock 证明协议语义；真实模型下 steer 与工具完成的竞态窗口（DSH 文档里的高风险点）建议在接入 adapter 时用真实模型补一轮 |
| 2 | 审批 timeout 路径、客户端不回执时的表现 | 只读了文档（`ui.confirm` 支持 `timeout`/`signal`），未跑；平台必须自己兜底 |
| 3 | pi 原生 `abort` 撞上「回合结算」的竞态（steer 类似） | 只验了「工具执行中 abort」；边界毫秒窗口未压 |
| 4 | 容器化/沙箱三种方案（Gondolin/Docker/OpenShell） | 未实测；安全边界最终要落在这层 |
| 5 | 本地真模型（llama.cpp/Ollama/vLLM） | 只验了本地 OpenAI-compatible mock 端点；真本地模型未拉 |
| 6 | Windows / Linux | 本机 macOS arm64；pi 支持三平台，平台侧未验 |
| 7 | 多 agent 并发压测（10+ 进程、内存/启动开销） | 只验 3 进程并行隔离；每 agent 一个 pi 进程，估算见 §4.3 |
| 8 | 上游未发布能力：仓库分支里有 `approvals` / `better-approvals`（2026-11-24 观察，1.6.0 文档无此能力） | 仅观察，不作为结论；锁版本升级时复核是否原生支持审批 |
| 9 | `pi` 的 Radius/share/bug 上传等云功能 | 未启用；平台应禁用（会话内容外发风险） |
| 10 | RPC 协议跨版本兼容性 | 只测 1.6.0；升级前要跑同一套 79 checks 做契约回归 |

---

## 1. 它到底是什么（先说清楚，再谈能不能接）

### 1.1 结论

**「pi agent」= Earendil Inc. 的开源 agent harness `Pi`**（命令行叫 `pi`，npm 包 `@earendil-works/pi-coding-agent`）：

- **厂商/作者**：Earendil Inc.（[earendil.com](https://earendil.com)，官网自称 "Earendil crafts tools to harness AI with Pi and Lefos"）；pi.dev 页脚写 Earendil Inc.。LICENSE 版权 "Copyright (c) 2025 Mario Zechner"（[LICENSE](https://github.com/earendil-works/pi/blob/main/LICENSE)）；仓库原地址 `badlogic/pi-mono` 现 301 重定向到 [`earendil-works/pi`](https://github.com/earendil-works/pi)（`results/sources.json.redirect_evidence`）。
- **形态**：本地进程（CLI/TUI）为主体的 agent harness，四种用法：交互 TUI、print/JSON 一次性、**RPC 长驻 JSONL**、**TypeScript SDK**（[pi.dev](https://pi.dev) 原文 "Four modes: interactive, print/JSON, RPC, and SDK"；[docs.pi.dev/latest](https://docs.pi.dev/latest)）。
- **仓库/许可**：MIT；`earendil-works/pi` 单仓 monorepo（`pi-ai` 多 provider LLM 层、`pi-agent-core` agent loop、`pi-coding-agent` CLI、`pi-tui`、`pi-mcp`、`pi-codemode`、`pi-durable` 等）。仓库描述 "AI agent toolkit: unified LLM API, agent loop, TUI, coding agent CLI"；抓取时 star 123,539 / fork 15,957 / created 2025-08-09 / last push 2026-11-23（`results/sources.json`，GitHub REST 快照，后续再抓触发 403 rate limit）。
- **版本**：本次实测 npm `1.6.0`；官方 [Pi 1.0 发布邮件](https://earendil.com/posts/pi-1-0/)（2026-10-01）称 "hardened, minimal, extensible agent harness"。
- **装机与鉴权**：Node >= 22.19（npm `engines`）；官方安装脚本 `curl -fsSL https://pi.dev/install.sh | sh` 或 `npm install -g --ignore-scripts @earendil-works/pi-coding-agent`；**我们用的是本地前缀安装**（`npm install --prefix spike/pi-agent/install`，123 packages / 17s / 无 lifecycle scripts / 无管理员）。模型鉴权：`/login` 走订阅 OAuth，或环境变量/`auth.json` 放各 provider API key，或 `models.json` 配任意 OpenAI-compatible 端点；本 spike 用后者（mock）与 `OPENROUTER_API_KEY`（T6）。
- **公开 API/文档**：RPC 协议、CLI、SDK、扩展、MCP、session 格式全部有公开文档（§8 链接）；`docs.pi.dev/latest` 有 "Integrate with the CLI / Use the SDK / RPC Protocol / RPC Extension UI / Connect MCP Servers / Build Extensions" 等章节。

### 1.2 同名候选辨析（为什么选这个）

| 候选 | 是什么 | 形态/接口 | 取舍 |
|---|---|---|---|
| **Earendil Inc. `Pi`**（[earendil-works/pi](https://github.com/earendil-works/pi) / [pi.dev](https://pi.dev) / npm `@earendil-works/pi-coding-agent`） | 开源 agent harness（MIT） | 本地 CLI + TUI + print/json + **RPC** + **TS SDK**；MCP/扩展/会话持久化齐 | **选它**：唯一「本地、可外部驱动、开源」的 pi；中文社区说的 Pi Agent / π（如知乎「深度解读 Pi Agent：86.5K Star 的极简主义 AI Agent 框架」，正文 403 未读，仅作旁证）指的就是它；npm 周下载 7,372,789（2026-11-16~22） |
| **Inflection AI 的 Pi**（[pi.ai](https://pi.ai) / [hey.pi.ai](https://hey.pi.ai) / [inflection.ai](https://inflection.ai)） | 消费级「personal intelligence」AI 伙伴/App；Inflection 还有 Pi Labs 研究线（[inflection.ai/labs](https://inflection.ai/labs)，Pi Journeys 等） | 云端消费产品 + 移动 App（[help.pi.ai](https://help.pi.ai) 页脚 Inflection AI）；官网/帮助中心没有本地 agent runtime、也没有可驱动的 agent API/仓库 | 排除：不是可接入的 agent 运行时，且强绑厂商云 |
| 社区复刻/发行版：`PI-Desktop`（Electron + Rust host + pi Agent Harness）、`pi_agent_rust`（Rust 重写）、`pi-from-scratch` 等 | 基于/复刻 Earendil pi 的项目 | GitHub 上大量存在（GitHub 仓库搜索 "pi agent" total 5797，含 `vastsa/PI-Desktop` 8.1k star、`Dicklesworthstone/pi_agent_rust` 2.0k star 等） | 只证明「pi agent」这个名字在生态里指 Earendil 的 pi；平台若要的是稳定运行时，直接接上游 Earendil pi，不接第三方复刻 |
| 第三方生态包 `@raindrop-ai/pi-agent`、`pi-agent-dashboard` 等 | 基于 Earendil pi 的观测/插件包 | npm 包 | 不是独立运行时，也不作为接入口 |

> 结论：本任务选的「pi agent」= **Earendil Inc. 的 Pi（earendil-works/pi）**。其余同名者要么是消费级云产品（Inflection Pi），要么是它的复刻/插件生态。

### 1.3 与本平台设计相关的原生形态

| 事 | pi 的做法（文档 + 实测） |
|---|---|
| 外部驱动 | `pi --mode rpc`（JSONL，stdin/stdout）；`RpcClient` 是官方 TS 子进程客户端；SDK `createAgentSession()` 可进程内嵌 |
| 会话持久化 | 默认 `~/.pi/agent/sessions/`（按 cwd 分组）JSONL **append-only 树**；`--session-dir`/`PI_CODING_AGENT_SESSION_DIR` 可换位置；`--session <文件或 id>`、`--session-id <id>`、`--continue`、`--resume`；RPC 有 `get_entries{since}` 持久游标、`get_tree`、`fork`/`clone`/`switch_session`/`export_html` |
| 身份/配置 | 一 agent 一个 **agent 目录**（`PI_CODING_AGENT_DIR`）：`settings.json`/`models.json`/`mcp.json`/`auth.json`/`AGENTS.md`/`SYSTEM.md`/`APPEND_SYSTEM.md`/`extensions/`/`skills/`/`prompts/`；项目级 `.pi/` 需 project trust；上下文文件 AGENTS.md/CLAUDE.md 自动加载 |
| 工具/扩展 | 内置 `read/bash/edit/write`；`--tools`/`--exclude-tools` 裁剪；扩展（TS，进程内）可注册工具、`tool_call`/`tool_result` 钩子、`ctx.ui` 对话框、MCP server；MCP 用户级/项目级 `mcp.json`（stdio + streamable HTTP），工具名 `mcp__<server>__<tool>`，exposure=`codemode|deferred|direct|hidden` |
| 权限 | **无内置权限系统、无沙箱**；官方提供容器化三方案；扩展可实现「permission gate」（官方 examples 里就有 `permission-gate.ts`/`protected-paths.ts`） |
| 联网 | 默认会做模型目录 overlay/版本检查；`--offline`/`PI_OFFLINE=1`、`PI_SKIP_VERSION_CHECK=1`、`PI_TELEMETRY=0` 可关；模型流量取决于所选 provider |

---

## 2. 六指标逐项实测

> 证据口径：每条 check 的 `id + ok + detail` 在 `spike/pi-agent/results/report.json`；
> 原始事件流在 `spike/pi-agent/run/current/<test>/<agent>/events.jsonl`；session 落盘在同目录 `sessions/*.jsonl`；
> 一键复跑 `node spike/pi-agent/scripts/run-all.mjs`（退出码 0 = 全 PASS，本轮 79/79、15.3s）。
> 测试用**本地 mock provider**（`http://127.0.0.1:<随机端口>/v1`，OpenAI-compatible SSE）保证时序确定、零外网零费用；T6 另用真实模型冒烟。

### 2.1 指标 1（外部可驱动）+ 指标 2（常驻）：T1 18/18

**做法**：`spawn(node, [pi, --mode rpc, --offline, --provider mock, --model mock-1, --session-dir …])`，用 JSONL 发 4 轮 `prompt`，中间空闲 3s，再取状态；顺带验 `get_entries` 游标与 `get_session_stats`。

**原始证据**（`results/report.json` T1.evidence）：

```json
{"pid":30878,"sessionId":"01a20b74-…","messageCountAfter":9,"mockRequests":4,
 "eventCounts":{"agent_start":4,"turn_start":4,"turn_end":4,"agent_end":4,"agent_settled":4,
                "message_start":9,"message_end":9,"message_update":16},
 "entries":{"count":11,"leafId":"f81ad783","sinceCount":0},
 "sessionStats":{"tokens":{"total":8},"cost":0,"contextUsage":{"tokens":2,"contextWindow":100000}}}
```

关键 check：4 轮都 `disposition:"started"` 且拿到回复；空闲 3s 后仍能响应并接第 4 轮；`agent_start=4/agent_settled=4`；sessionId 全程不变；`get_entries{since:leafId}` 返回 `entries:[]`（游标有效）。

**边界**：RPC 进程本身不主动退出（常驻），但也意味着 **adapter 必须管生命周期**（stdin 关闭 / SIGTERM 才有序退出）；stdout 必须持续读（背压会把 pi 卡住，官方 rpc.md 明确）。

### 2.2 指标 3（原生 steer）：T2 15/15

**做法**：让 mock 模型先调 `bash {command:"sleep 4; echo TOOL_DONE_7788"}`；在 `tool_execution_start` 后立刻发 `{"type":"steer","message":"STEER_MARK_42_青鸟：…"}`；看 steer 落在哪一步、模型是否看到、已执行结果是否保留，以及 `agent_start` 次数。

**原始证据**：

```text
# 发送 steer 的回执
{"id":"steer-2","type":"response","command":"steer","success":true,"data":{"disposition":"queued"}}
# steer 入队事件
{"type":"queue_update","steering":["STEER_MARK_42_青鸟：不要再用 bash，…"],"followUp":[]}
# 模型第 2 次请求（messages 下标）：toolIdx=3（工具结果在）、steerIdx=4（steer 在它后面）
{"request2":{"toolIdx":3,"steerIdx":4,"steerAfterTool":true,"toolKept":true,"messageCount":5}}
# 整段事件
{"agent_start":1,"turn_start":2,"tool_execution_start":1,"tool_execution_end":1,
 "turn_end":2,"agent_end":1,"agent_settled":1,"queue_update":2}
# 最终回复
STEER_SEEN_7788
```

结论：**同一 run（`agent_start=1`）内、工具之后的下一步 LLM 调用看到 steer，模型改口，已执行工具结果保留**。附带：空闲 steer（`agent_settled` 后）返回 `queued` 且随下一 prompt 生效；`abort` 在 bash `sleep 20` 执行中 3ms 返回，工具 `isError:"Command aborted"`，随后同进程可继续新回合。

**注意**：pi 的「turn」按 assistant 回复计；steer 在同一 run 里产生第 2 个 `turn_start` 是正常语义，**判断「同回合」要看 `agent_start` 是否只有 1 次**（与 Codex 的 `turn/steer` 口径一致）。

### 2.3 指标 4（可恢复）：T3 13/13

**做法**：Phase A 起 session 记住暗号 → `SIGKILL` → Phase B 新进程同 agent 目录 + `--session <file>`；Phase C 在 bash `sleep 20` 执行中 `SIGKILL` 再恢复；Phase D 用 `--session-id platform-agent-4411`（平台自定义 id）重启接回。

**原始证据**：

```json
{"phaseA":{"pid":30956,"sessionId":"01a20b74-…","messageCount":3,
           "tools":["read","bash","edit","write","mcp__demo_r__whoami_r"]},
 "phaseB":{"pid":30963,"sessionId":"01a20b74-…","messageCount":3},
 "resumeRequest":{"secret":true,"identity":true,"agentMd":true,"cwdMd":true,
                  "bash":true,"mcp":true,"toolCount":5},
 "interruptedTurn":{"resumed":true,"messageCount":3,"finalText":"INTERRUPTED_TURN_RESUMED"},
 "platformSessionId":{"requested":"platform-agent-4411","got":"platform-agent-4411"}}
```

恢复后模型请求里：暗号在（上下文）、`APPEND_SYSTEM`/agent `AGENTS.md`/cwd `AGENTS.md` 三层身份标记在、bash 与该 agent 的 MCP 工具在。**中断的工具回合**（工具跑到一半被 SIGKILL）重启后也能继续（pi 在会话里补齐了中断状态，messageCount 3，继续对话正常）。

**风险（见 §0.3-4）**：pi **没有会话所有权锁**——我们实测两个进程可同时打开同一 session 文件、都存活、都追加；平台侧恢复流程必须自带「旧进程确认死亡/租约」逻辑（DSH 有 `SessionAlreadyOwnedError` 兜底，pi 没有）。

### 2.4 指标 5（按 agent 注入配置/工具）：T4 13/13

**做法**：同一台机器起 3 个 pi 进程，各自：

- A：`PI_CODING_AGENT_DIR=/…/agent-a/pi-home` + cwd=`…/agent-a/work`；agent 目录 `mcp.json` 挂 stdio MCP server `demo-a`（工具 `whoami_a`，exposure=direct）；身份三层标记。
- B：自己的 agent 目录 + `extensions/agent-b-tool.ts` 注册 `agent_b_tool`；身份标记与 A 不同。
- C：自己的 agent 目录 + CLI `--tools read`（工具面裁剪）。

**原始证据**：

```json
{"agentA":{"tools":["read","bash","edit","write","mcp__demo_a__whoami_a"],"identity":true,"agentMd":true,"cwdMd":true},
 "agentB":{"tools":["read","bash","edit","write","agent_b_tool"],"identity":true,"agentMd":true,"cwdMd":true},
 "agentC":{"tools":["read"]},
 "sessions":{"a":"01a20b6c-…","b":"01a20b6c-…","c":"01a20b6c-…"}}
```

A 的 MCP 工具真被调用（工具结果 `MCP_ANSWER_AGENT_A` 回到模型），B 的 extension 工具真执行。A/B 的 tool 列表与身份互不串；C 的模型请求工具表只有 `read`。

**结论**：pi 的「按 agent 注入」= **一 agent 一进程 + 一 agent 目录 + 一 cwd**，与 DSH 的「一 agent 一 Host/profile」同构；MCP 走 agent 级 `mcp.json`（或项目 `.pi/mcp.json`，需 trust），工具面可 CLI 参数裁剪，身份靠 APPEND_SYSTEM/AGENTS.md（模型可见）+ MCP env（工具进程可见）。

### 2.5 指标 6（审批可截获）：T5 13/13

**前提**：pi 原生**没有**权限系统（§0.3-1），所以「审批可截获」= **我们放一个 extension 闸门，它通过 RPC 扩展 UI 协议和外部对话**。闸门源码 ≈ 13 行（`scripts/lib/fixtures.mjs` 的 `approvalGateExtensionSource()`）：

```ts
pi.on("tool_call", async (event, ctx) => {
  const ok = await ctx.ui.confirm("平台审批：是否允许执行工具 " + event.toolName + "？",
                                  JSON.stringify(event.input ?? {}).slice(0, 400));
  if (!ok) return { block: true, reason: "未获平台批准：工具调用已被审批闸门拦截" };
});
```

RPC 模式下 `ctx.hasUI=true`，`ctx.ui.confirm` 变成 stdout 的 `extension_ui_request`，客户端回 `extension_ui_response`：

```text
# Pi → 客户端（原始行）
{"type":"extension_ui_request","id":"39fda432-…","method":"confirm",
 "title":"平台审批：是否允许执行工具 bash？",
 "message":"{\"command\":\"echo SIDE_EFFECT_OK > …/side-effect.txt\"}"}
# 客户端回执（deny）
{"type":"extension_ui_response","id":"39fda432-…","confirmed":false}
# Pi 工具结果
{"type":"tool_execution_end","toolCallId":"call_mock_1","toolName":"bash",
 "isError":true,"result":{"content":[{"type":"text","text":"未获平台批准：工具调用已被审批闸门拦截 (pi-agent spike)"}]}}
```

四组结果：

| 场景 | 审批请求 | 工具 | 副作用文件 | 模型看到 |
|---|---|---|---|---|
| 有闸门 + deny | 收到 `confirm` | `isError:true` | **未生成** | 「未获平台批准…」并继续对话（`DENY_FLOW_DONE`） |
| 有闸门 + allow | 收到 `confirm` | `isError:false` | 生成（内容 `SIDE_EFFECT_OK`） | 正常（`ALLOW_FLOW_DONE`） |
| 无闸门（对照） | **0 个** | 直接成功 | 生成 | —（证明原生空洞） |
| 有闸门 + MCP 工具 | 收到 `confirm`（title 带 `mcp__demo_g__whoami_g`） | `isError:true` | — | 「未获平台批准…」（`MCP_GATED_FLOW_DONE`） |

**结论**：审批链路可接，回执真实生效（deny fail-closed、allow 放行），且 **MCP 工具与 bash 走同一条闸门**。两点要写进设计：① 闸门是**策略/审批接缝**不是安全边界（允许 bash 就能绕过文件/网络规则，同 `docs/validation-tool-gate.md` 的 DSH 结论）；② 对话框阻塞，**平台必须应答**，extension 里用 `ctx.ui.confirm(..., {timeout})` 兜底。

### 2.6 附加：真实模型 / 中文 / 成本（T6 7/7）

真实 OpenRouter `deepseek/deepseek-v4.1-flash`，一个中文回合让模型用 bash 执行 `echo 真实模型-你好`：

```json
{"model":{"provider":"openrouter","id":"deepseek/deepseek-v4.1-flash"},
 "latencyMs":2350,
 "toolEnd":{"toolName":"bash","isError":false,"result":"…真实模型-你好…"},
 "usage":{"input":64,"output":11,"cacheRead":7296,"totalTokens":7371,
          "cost":{"total":0.000140829,"totalFromProvider":true}},
 "finalText":"我看到的输出内容是：真实模型-你好"}
```

证明：真实 provider 下 RPC 驱动、中文工具输出、中文回复、身份注入、会话落盘、成本记账全部正常。

---

## 3. pi × DSH × Codex：适配层差异

### 3.1 驱动与常驻

| 维度 | DSH（插件路径） | Codex app-server | **pi RPC** |
|---|---|---|---|
| 接缝 | 独立 profile/DSH_HOME + Host 插件开 unix socket JSONL RPC（自建） | `codex app-server` JSON-RPC | **内置 `--mode rpc` JSONL**（命令/响应/事件三族，命令带 `id` 相关） |
| 建会话 | 插件 `ctx.agents.create()` | `thread/start` | `--session-id`/`--session` 启动，或 RPC `new_session`/`switch_session` |
| 送输入 | `agent.followup()` | `turn/start` | `{"type":"prompt","message":…}`（流式中发需 `streamingBehavior:"steer|followUp"`） |
| 事件 | 插件回推自定义事件 | `item/*`、`turn/*` 通知 | `agent_start`/`turn_start`/`message_update(text_delta)`/`tool_execution_*`/`agent_end`/`agent_settled` |
| 结算信号 | 自建 | `turn/completed` | `agent_settled`（官方推荐：自动重试/压缩/steer 之后才发） |
| 依赖 | 需要写插件（已验证 489 行版） | 需要按 schema 实现客户端 | **零插件即可驱动**；`RpcClient` 官方实现可参考 |

### 3.2 steer

| | DSH | Codex | **pi** |
|---|---|---|---|
| 入口 | 插件 `agent.steer()`（SDK 未暴露；网关已否） | `turn/steer{threadId,expectedTurnId,input}` | `{"type":"steer","message":…}`（无需 turn id） |
| 语义 | 工具执行期间插入，同回合下一步可见 | 同回合下一步（工具完成后 +4ms 出现 userMessage） | 当前 assistant turn 的工具调用结束后、下一次 LLM 调用前插入；同一 run `agent_start=1` |
| 队列控制 | 自建 | 无队列事件 | `queue_update{steering,followUp}`、`set_steering_mode(all|one-at-a-time)`、`follow_up`、`clear_queue` |
| 打断 | 自建 cancel | `turn/interrupt` | `abort`（3ms，工具 `Command aborted`，`agent_settled.aborted=true`），还有 `abort_bash`/`abort_retry` |

### 3.3 恢复

| | DSH | Codex | **pi** |
|---|---|---|---|
| 路径 | 同 DSH_HOME+profile+patch 重放 → `ctx.agents.resume({resumeSessionId})` | `thread/resume`（CODEX_HOME 内） | 同 agent 目录重放 → `--session <file>` 或 `--session-id <id>`（RPC 也可 `switch_session`） |
| 保护 | `SessionAlreadyOwnedError`（内核锁） | 服务端 thread 所有权 | **无锁**（§0.3-4）→ 平台要自建租约 |
| 恢复内容 | 上下文/身份/工具在；中断回合补 `tool/result(isError)` | thread 历史 + config | 上下文/身份/工具在；中断工具回合可继续 |
| 延迟 | 重启到 socket ≈1s，resume 9–24ms | — | spawn→ready **~171ms**；新进程→get_state **~224ms**；switch_session ~188ms（`results/latency.json`） |

### 3.4 按 agent 注入

| | DSH | Codex | **pi** |
|---|---|---|---|
| 隔离单位 | 一 agent 一 Host 进程 + DSH_HOME/profile | 一 app-server 一 CODEX_HOME（thread 级 config 可再注入） | **一 agent 一进程 + `PI_CODING_AGENT_DIR` + cwd** |
| MCP 注入 | `dsh-mcp-client` 插件（--patch） | `config.toml [mcp_servers]` / thread config | agent 级 `mcp.json`（用户级，无 trust）/ 项目 `.pi/mcp.json`（需 trust）/ `--no-mcp` |
| 工具面裁剪 | 插件注册表 | `features`/sandbox 策略 | `--tools`/`--exclude-tools`（实测裁到 `read`） |
| 身份 | 插件拿 agent 上下文；AGENTS.md | 进程 env + `_meta.threadId` | APPEND_SYSTEM/AGENTS.md（模型侧）+ MCP env（工具侧）+ 平台自定 session id |

### 3.5 审批

| | DSH | Codex | **pi** |
|---|---|---|---|
| 原生 | 单一 `approval/request` waterfall，但只覆盖沙箱升级类；读/MCP/网络直通 | 两条：`mcpServer/elicitation` + `item/commandExecution/requestApproval` | **无**（默认直接执行） |
| 接缝 | 插件 `tools/pre-execute` 返回 ask + `ctx.approval.request` | 客户端应答 elicitation/approval | extension `tool_call` 返回 `{block}` + `ctx.ui.confirm/select/input` → RPC `extension_ui_request`/`response` |
| 覆盖 | 闸门能拦读/写/MCP/网络，但允许 bash 可绕过 | 命令 + MCP 两通道 | **所有工具**（含 MCP）都过 `tool_call`；允许 bash 同样可绕过 |
| 超时 | 内核无超时，平台兜底 | 客户端兜底 | 对话框支持 `timeout`/`AbortSignal`（文档确认，未实测），平台仍需兜底 |

### 3.6 adapter 映射（落到 hub 的 AgentHandle）

| AgentHandle 操作 | pi RPC |
|---|---|
| `spawn(agentDir, sessionId)` | `spawn(node, [pi, --mode rpc, --offline, --session-dir <agent>/sessions, --session-id <sessionId>, --provider …, --model …, (--tools …)])`；env：`PI_CODING_AGENT_DIR`、`PI_OFFLINE=1`、`PI_SKIP_VERSION_CHECK=1`、`PI_TELEMETRY=0`；cwd=agent 工作目录 |
| `ready()` | 发 `{"type":"get_state"}` → 有 response 即 ready（~171ms）；同时拿到 `sessionId/sessionFile/messageCount` |
| `send(text)` | `{"type":"prompt","message": text}`；流式中用 `streamingBehavior` |
| `steer(text)` | `{"type":"steer","message": text}` → `disposition:"queued"` |
| `followUp(text)` | `{"type":"follow_up","message": text}` |
| `interrupt()` | `{"type":"abort"}` → `agent_settled{aborted:true}` |
| 事件 | stdout JSONL：`agent_start`/`turn_start`/`message_update(text_delta)`/`message_end`/`tool_execution_*`/`agent_end`/`agent_settled`/`queue_update` |
| `resume(sessionId)` | 新进程 `--session-id <sessionId>`（或 `--session <file>`）→ `get_state` 校验 sessionId 一致 → 直接 `steer/prompt`；**先确认旧 PID 已死** |
| 审批 | 收 `extension_ui_request{method:"confirm|select|input"}` → 平台审批 → 回 `{"type":"extension_ui_response","id":…,"confirmed":bool}` 或 `{"value":…}` 或 `{"cancelled":true}`；必须应答 |
| 水位 | `get_entries` 拿 `leafId`；重连后 `get_entries{since:lastEntryId}` 只取增量（持久游标） |
| 计量 | `get_session_stats` → token/cost/contextUsage |

### 3.7 接入 checklist（必做）

1. **锁定版本**：npm 装 `@earendil-works/pi-coding-agent` 到平台自管目录（不要把 `pi update` 暴露给运行时）；升级前跑 `spike/pi-agent/scripts/run-all.mjs` 做协议回归（79 checks）。
2. **每 agent 一套**：`<agent>/pi-home`（`PI_CODING_AGENT_DIR`）+ `<agent>/work`（cwd）+ `<agent>/sessions`（`--session-dir`）；平台自定 session id（`--session-id`），映射到房间/agent。
3. **审批必装闸门**：每个 agent 目录 `extensions/approval-gate.ts`（§2.5，约 13 行）+ `ctx.ui.confirm(..., {timeout})`；RPC 客户端必须把所有 `extension_ui_request` 转成平台审批事件并保底应答（超时=拒绝+`abort`）。
4. **工具面裁剪**：leader 用 `--tools` 只留平台工具（房间发言/派活等 MCP 工具），不给 bash/read/write；niuma 至少不给「万能执行器」以外的越界路径。
5. **环境边界另做**：pi 无沙箱；要「越界必拦」必须容器/VM/独立 OS 用户（pi 官方容器化方案可参考），不要指望 extension 闸门当安全边界。
6. **恢复加锁**：平台侧维护「session 所有者 + 旧进程死亡确认」；pi 不会替你拒绝第二个写者。
7. **禁用云功能**：不启用 `/share`、Radius、`/bug` 上传；保持 `--offline`/`PI_OFFLINE=1`，模型流量只走平台指定 provider。
8. **模型层自己选**：provider 凭证由平台下发（env/`auth.json` 均可，`auth.json` 在 agent 目录内可 per-agent）；`models.json` 可指向本地/自建 OpenAI-compatible 端点。

---

## 4. 环境、复跑与证据口径

### 4.1 复跑命令

```bash
cd spike/pi-agent
source env.sh                                   # Node >= 22.19；可选 OPENROUTER_API_KEY（只读 ~/.dsh）

# 一次性安装（本地 prefix；本次交付的 install/ 已删除，复跑先执行这一步）
npm_config_cache=$PWD/.npm-cache npm install --prefix install --ignore-scripts \
  --no-audit --no-fund @earendil-works/pi-coding-agent

node scripts/run-all.mjs                        # 79 checks；退出码 0 = 全 PASS（约 15s）
node scripts/test-2-steer.mjs                   # 单组（其余 test-N-*.mjs 同理）
node scripts/bench-latency.mjs                  # 延迟（results/latency.json）
node scripts/probe-edges.mjs                    # --session-id / 空闲 steer / 会话所有权
```

### 4.2 独立环境（用户环境不变）

```text
runDir = spike/pi-agent/run/current/<test>/<agent>/
  pi-home/   = PI_CODING_AGENT_DIR（settings/models/mcp/auth/extensions/AGENTS.md/APPEND_SYSTEM.md）
  work/      = 会话 cwd（AGENTS.md 身份标记）
  sessions/  = --session-dir（session JSONL 落这里）
  events.jsonl / stderr.log = 该进程原始 stdout 记录 / stderr
模型：T1–T5 本地 mock provider（127.0.0.1:<随机端口>，请求体记录在 results/report.json 的 evidence）
      T6 真实 OpenRouter（仅当 env.sh 读到 OPENROUTER_API_KEY），key 只进子进程 env，不落盘不打印
用户目录：~/.pi 未写入（首次 pi --version 碰过默认目录 mtime，配置文件内容未变）；
         ~/.dsh、~/.codex 只读；未装全局包、未用管理员权限、未改 pi 源码
```

### 4.3 本机事实与量级

| 项 | 值 |
|---|---|
| 机器 | macOS darwin 25.2.0 arm64（Apple Silicon） |
| Node | v24.14.0（fnm；pi 要求 >= 22.19） |
| pi | `@earendil-works/pi-coding-agent` 1.6.0（npm，MIT） |
| 安装 | 本地 prefix，123 packages，17s，`--ignore-scripts` 成功（无 lifecycle 依赖） |
| spawn→ready（get_state 有响应） | 平均 **170.7ms**（3 次：180.7/168.1/163.4） |
| prompt→agent_settled（本地 mock） | 平均 **32.1ms** |
| 新进程→get_state | 平均 **223.6ms** |
| switch_session | 平均 **188.4ms** |
| 真实模型一个中文工具回合（T6） | 2.35s（含 1 次 bash 工具） |
| 真实模型成本（同一轮） | $0.000141（provider 回报），input 64 / output 11 / cacheRead 7296 |

---

## 5. 联网 / 中文 / 成本 / 许可

| 项 | 结论 | 说明 |
|---|---|---|
| 厂商云依赖 | **不必须** | pi 本体 MIT 本地二进制；T1–T5 全程 `--offline`+`PI_OFFLINE=1`、模型走本地端点跑通。默认会做模型目录 overlay / 版本检查 / 可选 `/share`，都可关。模型层可接 15+ 云 provider，也可接本地 OpenAI-compatible 端点（本 spike 的 mock 即证明该线路） |
| 中文 | **模型/内容层可以** | 中文提示、中文工具输出、中文 APPEND_SYSTEM 身份都正常（T4/T6）；CLI/TUI/文档无中文界面（未发现 i18n 配置） |
| 成本模型 | **运行时免费 + 模型按量** | pi MIT 无订阅费；成本=$所选 provider 的 token 费；`get_session_stats`/message usage 可计量，catalog 带 cost 元数据，T6 验证 provider 成本回报可用 |
| 许可 | **MIT** | LICENSE 原文 "MIT License / Copyright (c) 2025 Mario Zechner"；可商用、可修改、分发需保留版权声明 |
| 供应链 | 较克制 | 直接依赖 pin 精确版本、有 install-lock、`--ignore-scripts` 可装、无 lifecycle scripts 需求；我们本地安装未触发脚本 |
| 生态/维护 | 活跃 | star 123k / fork 16k（快照）、周下载 7.37M、2026-10-01 发布 1.0、2026-11-23 仍有 push；注意新贡献者 issue/PR 默认自动关闭（维护者复核），治理偏集中 |

---

## 6. 平台接入结论与下一步建议

**结论：pi 可以作为第三类运行时接入（leader 或 niuma 都可以），接入成本低于 Codex。**

- 驱动接缝是现成的（RPC），不需要像 DSH 那样写 Host 插件，也不需要像 Codex 那样自己实现 app-server JSON-RPC 客户端；官方还有 `RpcClient` 与 SDK 可参考。
- 「常驻 / steer / 恢复 / 按 agent 注入」四项与 DSH、Codex 语义对齐，adapter 可以复用同一套 AgentHandle 抽象（§3.6）。
- 两个必须由平台补的洞：**审批闸门**（pi 原生没有，extension 补，已验）与**会话所有权**（pi 原生没有锁，平台补）。
- 安全边界与 DSH/Codex 同结论：运行时层只能做策略/审批/审计，真正的越界边界要下沉到容器/VM/独立用户 + 工具面裁剪。

**建议的下一步（按优先级）**：

1. **真实模型补一轮 T2/T5**（半天）：用平台默认模型在真实工具回合里跑 steer 与审批，确认与 mock 结论一致（重点是 steer 撞回合结算的竞态窗口）。
2. **adapter 最小竖切**（1–2 天）：按 §3.6 实现 `spawn/ready/send/steer/abort/events/resume/approval/watermark/stats`，把 T1–T5 的脚本改造成 adapter 契约测试；验收标准沿用本 spike 的 check 口径。
3. **审批闸门扩展到平台工具面**（1 天）：把 `approval-gate.ts` 从「全部 confirm」改成「平台工具自动放行 + 越界工具 deny-by-default + bash 类必须问」，并用 `docs/validation-tool-gate.md` 的 W 形测试对齐（注意 bash 绕过这个已知坑）。
4. **恢复租约**（0.5 天）：hub 侧记录 session 所有者；重启前确认旧进程死亡（pid/心跳/socket 探活），再 `--session-id` 接回；写一条「双开检测」单测。
5. **容器化基线**（1–2 天，若短期要给 niuma）：选 pi 官方三种方案之一做 niuma 基线镜像，验证审批/网络出口/文件只读。
6. **锁定版本 + 契约回归**：把 `spike/pi-agent/scripts/run-all.mjs` 收进 CI（作为 pi 运行时契约测试），升级 pi 前必跑。

---

## 7. 未验证 / 风险 / 环境限制

| 项 | 说明 |
|---|---|
| 真实模型 steer 竞态 | T2 用 mock 控制时序；真实模型「回合最后一步/工具刚结束」注入窗口建议补测（DSH 的高风险点 1） |
| 审批超时/不回执 | 只读文档确认 `ui.confirm` 支持 `timeout`/`AbortSignal`；未跑；平台必须兜底 |
| abort 撞结算 | 只验「工具执行中 abort」；回合尾毫秒级窗口未压 |
| 容器化 | 未实测 Gondolin/Docker/OpenShell；安全边界结论来自官方文档 |
| 本地真模型 | 未拉 llama.cpp/Ollama；只验了本地 OpenAI-compatible 端点线路 |
| 平台/OS | 仅 macOS arm64；Windows/Linux 未验 |
| 并发/资源 | 3 进程并行已验证；10+ agent 的进程数/内存/启动成本未压测（每 agent 一个 pi 进程，spawn→ready ~171ms，量级可控） |
| 上游演进 | 1.6.0 为主；观察到仓库有 `approvals`/`better-approvals` 分支（未发布，不作为能力）；RPC 协议跨版本兼容性需契约测试兜底 |
| 云功能风险 | `/share`（Radius/gist 上传）、`/bug`（上传会话）、模型目录 overlay 都会外联，平台环境必须关闭 |
| 网络工具限制 | 本次 `web_search` 后端返回 402（DeepSeek 搜索额度不足），改用直接 HTTP 抓取/GitHub/npm API；GitHub API 后段触发 403 rate limit，star/fork 数为当时快照 |

---

## 8. 来源链接

**被测对象（Earendil Pi）**

- 仓库：https://github.com/earendil-works/pi （原 `badlogic/pi-mono` → 301 到此处）
- 官网/文档：https://pi.dev 、https://docs.pi.dev/latest
- 发布说明：https://earendil.com/posts/pi-1-0/ 、https://earendil.com （Earendil Inc.）
- npm：https://www.npmjs.com/package/@earendil-works/pi-coding-agent （`latest` 元数据：1.6.0 / MIT / node>=22.19.0）
- 许可：https://raw.githubusercontent.com/earendil-works/pi/main/LICENSE
- 文档（全部 GitHub 原文）：
  - RPC 模式：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/rpc.md
  - RPC 命令：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/rpc-commands.md
  - RPC 扩展 UI（审批/对话框）：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/rpc-extension-ui.md
  - SDK：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/sdk.md
  - CLI 集成：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/cli-integration.md
  - 会话：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/sessions.md
  - 会话格式：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/session-format.md
  - MCP：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/mcp.md
  - 扩展（含 tool_call/权限闸门示例）：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/extensions.md
  - 安全/沙箱：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/security.md
  - 容器化：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/containerization.md
  - 环境变量：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/environment-variables.md
  - 自定义 provider/本地模型：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/models.md 、https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/custom-provider.md
  - 权限闸门示例：https://github.com/earendil-works/pi/blob/main/packages/coding-agent/examples/extensions/permission-gate.ts

**同名候选/旁证**

- Inflection Pi：https://pi.ai 、https://hey.pi.ai 、https://inflection.ai 、https://inflection.ai/labs 、https://help.pi.ai
- 生态/复刻（区分用）：https://github.com/vastsa/PI-Desktop 、https://github.com/Dicklesworthstone/pi_agent_rust 、https://github.com/qualisero/awesome-pi-agent
- 中文社区解读（正文 403，仅标题旁证）：https://zhuanlan.zhihu.com/p/2070260828587161111

**本仓对照**

- `docs/validation-agent-process.md`、`docs/validation-recovery.md`、`docs/validation-tool-gate.md`、`docs/validation-codex-runtime.md`

---

## 9. 产物索引

```text
spike/pi-agent/
├── README.md                         spike 说明/复跑/隔离
├── env.sh                            PATH + 可选 OPENROUTER_API_KEY（只读 ~/.dsh）
├── install/                          本地 npm 安装的 pi 1.6.0（生成物；本次交付已删除，复跑先装）
├── scripts/
│   ├── run-all.mjs                   六组顺序跑（79 checks，退出码 0）
│   ├── test-1-resident.mjs           指标 1+2（18 checks）
│   ├── test-2-steer.mjs              指标 3 + 空闲 steer + abort（15 checks）
│   ├── test-3-recovery.mjs           指标 4（13 checks，含中断回合/平台 session id）
│   ├── test-4-per-agent.mjs          指标 5（13 checks）
│   ├── test-5-approval.mjs           指标 6（13 checks，deny/allow/无闸门/MCP）
│   ├── test-6-real-model.mjs         真实模型冒烟（7 checks，可选）
│   ├── bench-latency.mjs             启动/恢复/回合延迟
│   ├── probe-edges.mjs               --session-id / 空闲 steer / 双开所有权
│   ├── mock-mcp-server.mjs           最小 MCP stdio server（per-agent 工具）
│   └── lib/{rpc,mock-provider,fixtures,helpers}.mjs
├── run/current/<test>/<agent>/       原始证据：events.jsonl、stderr.log、sessions/*.jsonl
└── results/
    ├── report.json                   79 checks 全量结果 + evidence
    ├── summary.md                    人读版逐条结果
    ├── latency.json                  延迟基准
    ├── edges.json                    --session-id / 空闲 steer / 双开探针
    ├── ownership.json                双开同一 session 的所有权行为
    └── sources.json                  仓库/npm/许可/下载量快照与抓取口径
```

本文：`docs/validation-pi-agent.md`
