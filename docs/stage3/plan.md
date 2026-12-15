# Stage 3 技术方案与工程架构设计计划

- 日期：2026-12-07
- 状态：**2026-12-15**：D1–D7 已确认；D8 设计完成，S4/S5 通过；待 boss 确认 D8
- 当前进度：D1–D7 已确认；D8 设计完成，S4/S5 通过；Stage4 M6 实施中（节点通道已完成）
- 上游：Stage 2 已完成，ADR-0001–0010 全部已定（[ADR 索引](../stage2/decisions/README.md)）
- 代码仓库：**当前仓库根目录**（未来产品代码也放这里，不另起仓库、不建 `app/`）
- 原则：**本阶段只做技术方案与工程架构设计，不写产品代码**；设计要细到 Stage 4 可直接施工

## 一、目标与出口

**目标**：把 10 份 ADR 落成一套完整、可评审、可施工的技术方案与工程架构设计，覆盖 hub、runtime、工具面、存储、可观测、安全、打包、测试与前端工程。

**出口**：

1. 设计文档全套完成并经 boss 评审通过；
2. 关键契约定稿：HTTP API 表、driver 帧协议、MCP 工具 schema、SQLite DDL、配置项表、错误码表；
3. 架构图 / 时序图 / 数据流图齐全；
4. 每条 ADR（含 ADR-0011）都能映射到具体设计与 Stage 4 施工项；
5. 不写产品代码（可有接口定义 / DDL / mock 级别的草案，不算实现）。

## 二、设计交付物

### D0 变更（CR-001）

- 2026-12-14 新增 Hub–Node 分布式执行：D8 为技术设计，D1–D7 已加 D8 增量；Stage4 新增 M6。

### D1 工程架构总览

- 仓库布局（**当前根目录**）：`cmd/`、`internal/`、`web/`、`plugins/`、`scripts/`、`test/`、`docs/` 的目录与职责；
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

- 平台工具清单与语义（房间/消息/通知 inbox/任务/需求/验收/白板/知识库…最小集）；工具分 **sync / async**，async 仅容器类（无通用 job 概念），无 artifact 工具；
- 共享 HTTP MCP endpoint：握手、session、工具 schema、错误模型、鉴权、并发/超时/trace；
- 审批/知会是 `room_say` 的消息卡（裁决为 boss 的 `decision` 消息），不是独立工具族（ADR-0002 修订：审批不在 adapter 契约）；
- repo 类工具（tree/log/read/search/diff/merge）全部移出：仓库读写/查询/合并交 agent 原生 git，平台不建 diff 视图（boss 不看 diff）；
- 大输出写 agent cwd 下 tmp 目录，agent 用 runtime 原生工具读；平台不提供 bash/文件/exec 工具；
- 每个 runtime 挂载 MCP 的具体配置形态（DSH profile patch / Codex mcp_servers / Claude --mcp-config / Pi mcp.json）。

### D4 存储与自动 git 方案

- 数据目录布局（`~/.agent-groups` 下 db / projects / knowledge / boards / workspaces / logs / tmp）；
- SQLite schema v1 DDL：room / message（含卡片 kind+data）/ thread / cursor / notice / board page+block / todo / acceptance / image / container / container_exec / audit 等最小集，索引与并发约束；**无 jobs/artifacts/approvals 表**；
- 迁移机制：append-only、事务、`user_version`、失败回滚、旧库兼容；
- 自动 git：触发点、防抖/合并、WAL checkpoint、ignore 规则、commit 失败处理、gc 策略、恢复=用户 `git checkout`（ADR-0010）。

### D5 可观测、安全与打包方案

- 排障优先（不做性能采集/指标平台）：trace_id 串联的 trace + 结构化日志 + turn 记录、少量排障计数、轮转/脱敏/保留；
- 安全：token 生成/存储/刷新/失效、Origin/Host 校验、监听地址、data 目录权限、runtime 权限模式默认值；
- 打包：单二进制构建（Go + `go:embed` 前端）、交叉编译、安装脚本、升级/迁移/回滚、版本检查、签名/公证 checklist（ADR-0007）。

### D6 测试、CI 与前端工程方案

- 测试：单元测试（PR）+ UI 端到端测试（main）；**D8 新增 headless 分布式 flow 测试**（Hub+Node 多进程/远程 Node，不跑 UI）；
- 前端不做单测（PR 只做 typecheck/build）；真机 smoke、nightly/release 延后到对外前；
- 前端工程：Vue 构建、静态资源 embedding、API client 边界、路由/状态层划分（设计到 Stage 4 可施工；本阶段不实现）；
- 错误码与日志字段规范、配置项清单。

### D7 评审材料（原 Stage3 汇总）

- 架构图（组件 / 部署 / 进程；D8 后增加 hub/node/agent 三进程图）；
- 领域关系图（领域清单 + 直接关系）、模块依赖图（mermaid）；
- 关键时序图（DSH 插件回合、Codex turn、工具调用、审批/知会卡片、自动 git commit）、数据流图；
- ADR → 设计 → Stage 4 施工项 的映射表；
- 每份设计的范围 / 接口 / 流程 / 错误 / 测试策略 / 风险。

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
| D8 | Hub–Node 分布式执行（2026-12-14 新增） | 待排期 |

## 四、出口标准

- 关键契约可直接进入 Stage 4 施工：HTTP API 表、driver 帧协议、MCP tool schema、DDL、配置项、错误码；
- DDD 领域模块划分与依赖图评审通过（bounded context、聚合根、依赖方向、禁止项）；
- 每条 ADR 有对应设计，ADR 里的"待 Stage 3 定"项全部有结论；
- **架构级选择必须披露 alternatives + trade-off + 结论**（如进程边界、传输、存储形态），不允许把选择当前置假设；
- 风险与未决项显式记录（不允许"到时候再说"混过去）；
- boss 评审通过。

## 五、本阶段不做

- 不写产品代码（不建 Go 工程、不写 CI 脚本、不实现 adapter）；
- 不做 UI、不打包发布、不做签名；
- 不基于 MVP 代码改产品；
- 不重开 Stage 2 已定 ADR（有冲突先提出，由 boss 决定）。

## 六、需要 boss 确认

1. 交付物范围是否如上（是否包含接口定义 / DDL 草案 / mermaid 图）；
2. 评审方式：逐份评审（D1→D7）还是一次汇总评审；
3. 设计文档语言与形式：中文 Markdown + mermaid 是否可接受。
