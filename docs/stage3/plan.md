# Stage 3 技术方案与工程架构设计计划

- 日期：2026-12-07（2026-12-15 因 CR-003 更新；2026-12-16 验收关闭）
- 状态：**已关闭（2026-12-16）**：D1–D8 含 CR-003 增量经 boss 验收通过；ADR-0001–0013 已定
- 当前进度：M6 分布式执行进行中；CR-003（SECRETARY）设计已验收、纳入 v1（新增 M7）；2026-12-16 启动「Stage 4 重构」，M7 与 CR-004 清理纳入其中（M6 后）；Stage 3 关闭
- 上游：Stage 2 已关闭（2026-12-16）；ADR-0001–0013 已定（[ADR 索引](../stage2/decisions/README.md)）
- 代码仓库：**当前仓库根目录**（未来产品代码也放这里，不另起仓库、不建 `app/`）
- 原则：**本阶段只做技术方案与工程架构设计，不写产品代码**；设计要细到 Stage 4 可直接施工

## 一、目标与出口

**目标**：把 10 份 ADR 落成一套完整、可评审、可施工的技术方案与工程架构设计，覆盖 hub、runtime、工具面、存储、可观测、安全、打包、测试与前端工程。

**出口**：

1. 设计文档全套完成并经 boss 评审通过；
2. 关键契约定稿：HTTP API 表、driver 帧协议、MCP 工具 schema、SQLite DDL、配置项表、错误码表；
3. 架构图 / 时序图 / 数据流图齐全；
4. 每条 ADR（含 ADR-0011、ADR-0012）都能映射到具体设计与 Stage 4 施工项；
5. 不写产品代码（可有接口定义 / DDL / mock 级别的草案，不算实现）。

## 二、设计交付物

### D0 变更（CR-001）

- 2026-12-14 新增 Hub–Node 分布式执行：D8 为技术设计，D1–D7 已加 D8 增量；Stage4 新增 M6。

### D0 变更（CR-003，2026-12-15）

- CR-003（SECRETARY）纳入 v1，**重新打开 Stage 2–4**：新增 [ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)；v1 收口顺序 `M6 → M7 SECRETARY → Stage 5`；
- 架构增量：全局唯一 `role=secretary`（普通 runtime agent）；`site=currentRoomId` 作为 presence + 实时投递边界；room kinds 改为 `boss|leader|office|meeting|acceptance`；多 leader 全局会议（request → confirm → close）；自由文档记忆目录（删除 `boss_memories`）；审计 `delegatedBy`；
- 落点：D1 §3/§6/CR-003 增量；D2 §15；D3 §13；D4 §9；D5 §14；D6 §15；D7 §14；D8 §17；Stage 4 新增 [M7 SECRETARY](../stage4/M7-secretary.md)；
- 本阶段仍只改设计与契约，不写产品代码；原型/代码由 Stage 4 M7 实施。
- 2026-12-16：boss 验收通过，Stage 3 关闭；M7 实施归 Stage 4（M6 后），与 CR-004 清理一并纳入 2026-12-16 启动的「Stage 4 重构」。

### D1 工程架构总览

- 仓库布局（**当前根目录**）：`cmd/`、`internal/`、`web/`、`plugins/`、`scripts/`、`test/`、`docs/` 的目录与职责；
- CR-003：9 个领域不新增；SECRETARY 归 `agents` 域；site/currentRoom 归 `rooms` + `delivery`；全局会议归 `todos`（meeting）；自由知识文档归 `knowledge`；D1 更新角色/site/room kind/会议/知识关系图；
- **业务领域模块划分（DDD，参照 MVP `mvp/docs/mvp.md` 第三部分的模块划分方法，但按 Stage 1 对象模型重新划）**：
  - bounded context 清单（建议：work 项目/需求/任务、rooms 房间/消息/线程、delivery 投递/订阅、todos 待办/审批/验收、agents 生命周期/配置、workspace 工作区/容器、knowledge 知识库/白板/记忆、system 设置/接入/运维、platform 底座）；
  - 每个上下文的职责边界、聚合根、实体/值对象、领域服务、应用服务（用例）、领域事件；
  - 上下文之间的协作关系（谁调用谁、谁发事件、禁止跨上下文直接改数据）；
- **模块依赖图与边界规则**：
  - 分层：`web / adapters`（外层）→ `hub`（应用装配）→ `domain modules` → `platform`（store/bus/config/obs/security）；
  - 依赖方向图（mermaid）：domain 只依赖抽象端口（repository/runtime/event），不依赖 SQLite/HTTP/MCP/adapter 具体实现；
  - 禁止项：循环依赖、domain 反向依赖 hub/adapter、跨模块直接读别人的表；
- 进程模型：hub 主进程、每 agent 一个 runtime 子进程、DSH Host 子进程、MCP server 子进程；
- 生命周期：启动 / ready / 崩溃 / 重启 / 优雅退出 / 孤儿回收；
- 数据流：HTTP/SSE、adapter 事件、工具调用、审批、自动 git；
- 版本策略：产品版本、adapter 协议版本、插件版本、DB schema 版本之间如何对应。

### D2 Runtime 层技术方案

- CR-003：SECRETARY 就是普通 `role=secretary` agent，复用 4 个 runtime、session、Node 放置、skills/prompt；不新增 runtime/进程/服务；Settings → Secretary、onboarding 06、重置会话、runtime 切换新 session 在 D2 §15；
- adapter 契约细化：消息/事件/能力/错误码/超时/重试/幂等/取消/恢复/背压；
- adapter manager：spawn、ready、send、steer、stop、崩溃重启、孤儿回收；
- 4 个 adapter 详细时序：
  - DSH：Host-only 插件 + unix socket JSONL（插件形态、版本、安装/更新、steer/审批路径）；
  - Codex：app-server JSON-RPC（thread/turn/steer/interrupt/resume）；
  - Claude Code：stream-json（steer 下一步插入、followup 独立回合、cancel/resume）；
  - Pi：`--mode rpc`（prompt/steer/abort/session）；
- 能力矩阵与降级规则（steer 不可用时排队/报错的平台行为）；
- DSH 插件与 hub 的版本兼容策略（S1 结论落地）。

### D3 工具面与接口契约

- CR-003（D3 §13）：`site/currentRoom` 语义与 `whoami`/`room_enter`/`room_say` 变更；meeting `request/confirm/close/create` 与全局会议 API；secretary 管理/会议/knowledge 工具；知识目录工具与权限矩阵；`decision` 对 secretary 开放；删除 `boss_memories`/`memory_capture`/`boss_memory_*` 目标；
- 平台工具清单与语义（房间/消息/通知 inbox/任务/需求/验收/白板/知识库…最小集）；工具分 **sync / async**，async 仅容器类（无通用 job 概念），无 artifact 工具；
- 共享 HTTP MCP endpoint：握手、session、工具 schema、错误模型、鉴权、并发/超时/trace；
- 审批/知会是 `room_say` 的消息卡（裁决为 boss 的 `decision` 消息），不是独立工具族（ADR-0002 修订：审批不在 adapter 契约）；
- repo 类工具（tree/log/read/search/diff/merge）全部移出：仓库读写/查询/合并交 agent 原生 git，平台不建 diff 视图（boss 不看 diff）；
- 大输出写 agent cwd 下 tmp 目录，agent 用 runtime 原生工具读；平台不提供 bash/文件/exec 工具；
- 每个 runtime 挂载 MCP 的具体配置形态（DSH profile patch / Codex mcp_servers / Claude --mcp-config / Pi mcp.json）。

### D4 存储与自动 git 方案

- CR-003（D4 §9）：`agent_sites`（含 boss）、room kinds `boss|leader|office|meeting|acceptance`、`meetings` + `meeting_participants`（去 `leader_id`）、`messages.author_kind=secretary`、`audit_log.delegated_by/source_*`、删除 `boss_memories`、无新 memory/open-item 表；`knowledge/agents/<id>` + `knowledge/boss` + 项目知识/白板目标路径；迁移 v7 与 as-built 区分；
- 数据目录布局（`~/.agent-groups` 下 db / projects / knowledge / boards / workspaces / logs / tmp）；
- SQLite schema v1 DDL：room / message（含卡片 kind+data）/ thread / cursor / notice / board page+block / todo / acceptance / image / container / container_exec / audit 等最小集，索引与并发约束；**无 jobs/artifacts/approvals 表**；
- 迁移机制：append-only、事务、`user_version`、失败回滚、旧库兼容；
- 自动 git：触发点、防抖/合并、WAL checkpoint、ignore 规则、commit 失败处理、gc 策略、恢复=用户 `git checkout`（ADR-0010）。

### D5 可观测、安全与打包方案

- 排障优先（不做性能采集/指标平台）：trace_id 串联的 trace + 结构化日志 + turn 记录、少量排障计数、轮转/脱敏/保留；
- CR-003（D5 §14）：secretary 自己的 token（不冒用 boss）、`actor=secretary/delegatedBy=boss` 审计、消息 authorKind、site 切换/强制召回/会议/知识写入审计；不新增权限硬闸门、无新进程/打包变化；
- 安全：token 生成/存储/刷新/失效、Origin/Host 校验、监听地址、data 目录权限、runtime 权限模式默认值；
- 打包：单二进制构建（Go + `go:embed` 前端）、交叉编译、安装脚本、升级/迁移/回滚、版本检查、签名/公证 checklist（ADR-0007）。

### D6 测试、CI 与前端工程方案

- 测试：单元测试（PR）+ UI 端到端测试（main）；**D8 新增 headless 分布式 flow 测试**（Hub+Node 多进程/远程 Node，不跑 UI）；
- CR-003（D6 §15）：onboarding 8 步（06 秘书必选）、秘书 tab/boss room、site 展示与切换、meeting request→confirm→auto-jump→multi-leader→close、@secretary、Settings → Secretary、knowledge 目录；E2E 增量：**2026-12-16 已落地并验证 29/29 passed（23 spec / 29 tests；旧 21 条重写/扩展 + M7 用例）**；更新 E1/E10 目标；
- 前端不做单测（PR 只做 typecheck/build）；真机 smoke、nightly/release 延后到对外前；
- 前端工程：Vue 构建、静态资源 embedding、API client 边界、路由/状态层划分（设计到 Stage 4 可施工；本阶段不实现）；
- 错误码与日志字段规范、配置项清单。

### D7 评审材料（原 Stage3 汇总）

- 架构图（组件 / 部署 / 进程；D8 后增加 hub/node/agent 三进程图）；
- 领域关系图（领域清单 + 直接关系）、模块依赖图（mermaid）；
- 关键时序图（DSH 插件回合、Codex turn、工具调用、审批/知会卡片、自动 git commit）、数据流图；
- ADR → 设计 → Stage 4 施工项 的映射表；
- 每份设计的范围 / 接口 / 流程 / 错误 / 测试策略 / 风险。
- CR-003（D7 §14）：秘书/site/全局会议/知识目录的评审入口、决议快照、工作流、Stage4 M7 映射与风险；Stage 3 已于 2026-12-16 验收通过并关闭。

## 三、设计阶段里程碑

| 里程碑 | 内容 | 预计 |
|---|---|---|
| D1 | 架构总览、仓库布局（当前根目录）、领域划分 + 领域关系图 + 模块依赖图、进程/生命周期 | 2–3 天 |
| D2 | Runtime/adapter 技术方案 + 4 adapter 时序 + DSH 插件方案 | 2–3 天 |
| D3 | 工具面 MCP + 接口契约/错误码（审批/知会=消息卡，无 job/artifact 工具） | 2–3 天 |
| D4 | 存储 schema/DDL + 迁移 + 自动 git | 1–2 天 |
| D5 | 可观测 + 安全 + 打包/安装/升级 | 1–2 天 |
| D6 | 测试/CI/前端工程 + 配置/错误码规范 | 1–2 天 |
| D7 | 汇总评审材料、ADR 映射、boss 评审 | 1 天 |
| D8 | Hub–Node 分布式执行（2026-12-14 新增） | 设计完成（2026-12-15；S4/S5 通过），已通过验收（2026-12-16） |
| D0/CR-003 | SECRETARY/site/全局会议/知识目录增量（2026-12-15 重开 D1–D8） | 已通过验收（2026-12-16）；Stage 3 关闭 |

## 四、出口标准

- 关键契约可直接进入 Stage 4 施工：HTTP API 表、driver 帧协议、MCP tool schema、DDL、配置项、错误码；
- DDD 领域模块划分与依赖图评审通过（bounded context、聚合根、依赖方向、禁止项）；
- 每条 ADR 有对应设计，ADR 里的"待 Stage 3 定"项全部有结论；
- **CR-003 增量**：D1/D2/D3/D4/D5/D6/D7/D8 已按 CR-003 更新；ADR-0012 已映射到 D1/D3/D4/D5/D6/D8 与 M7；A–G 结论无遗漏（site/room/meeting/memory/audit/onboarding/UI/tests）；
- **架构级选择必须披露 alternatives + trade-off + 结论**（如进程边界、传输、存储形态），不允许把选择当前置假设；
- 风险与未决项显式记录（不允许"到时候再说"混过去）；
- boss 评审通过。

**出口状态（2026-12-16）**：以上出口已满足；boss 验收通过，Stage 3 关闭。CR-003 设计已验收，M7 实施归 Stage 4（M6 后）；CR-004 后端清理纳入 2026-12-16 启动的「Stage 4 重构」。

## 五、本阶段不做

- 不写产品代码（不建 Go 工程、不写 CI 脚本、不实现 adapter）；
- 不做 UI、不打包发布、不做签名；
- 不基于 MVP 代码改产品；
- 不重开 Stage 2 已定 ADR-0001–0011；CR-003 的架构变更由 ADR-0012 单独裁决，不再重新发散 A–G。

## 六、boss 确认（2026-12-16 已确认通过）

> 2026-12-16：以下 1–4 项已经 boss 确认通过（无待拍板项）；Stage 3 关闭。

1. 交付物范围是否如上（是否包含接口定义 / DDL 草案 / mermaid 图）；
2. 评审方式：逐份评审（D1→D7）还是一次汇总评审；
3. 设计文档语言与形式：中文 Markdown + mermaid 是否可接受。
4. **CR-003 增量评审**：确认 ADR-0012 与 D1 §CR-003、D3 §13、D4 §9、D5 §14、D6 §15、D7 §14、D8 §17 的 target 设计（尤其 `agent_sites` 表、meeting participants、自由文档目录与 `boss_memories` 移除）。
