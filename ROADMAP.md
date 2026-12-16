# Agent Groups Roadmap

- 状态：执行中 · Stage 1–3 已验收关闭（2026-12-16）· Stage 4 重构进行中
- 更新：2026-12-16
- 原则：MVP 只产出认知，不产出产品；每个 stage 完成并经确认后才进入下一个。

## 总览

| Stage | 内容 | 状态 | 目录 |
|---|---|---|---|
| 0 | MVP 收口 | ✅ 已完成（2026-11-27） | `mvp/`（冻结） |
| 1 | 产品定义 | ✅ **已验收关闭（2026-12-16）**：原 v1.15 验收有效；CR-003 增量（需求/交互/8 步 onboarding/秘书与 site/全局会议文档+原型）经 boss 确认通过 | `docs/stage1/` |
| 2 | 架构与选型 | ✅ **已验收关闭（2026-12-16）**：ADR-0001–0013 全部已定（含 CR-003 ADR-0012、CR-004 ADR-0013）；CR-003 增量随 Stage 3 评审通过 | `docs/stage2/` |
| 3 | 技术方案与工程架构设计 | ✅ **已验收关闭（2026-12-16）**：D1–D8 含 CR-003 增量（secretary/site/全局会议/知识目录）经 boss 验收通过；D8 分布式执行设计完成 | `docs/stage3/` |
| 4 | 按里程碑重建 | 🔧 **Stage 4 重构进行中（2026-12-16 启动）**：以 Stage 1 原型为前端还原基准，后端 M7 + CR-004 一并重构，旧数据丢弃（均测试数据）。M0–M5 完成（2026-12-10/12）+ Skills v2 + 提示词 4 层；M6 分布式执行进行中（Node 管理/自动本机 node/WSS/Broker 通道已落；2026-12-16 M6.3 第一片：placement API / Node Executor / 协议 v1 / `test/distributed` F1–F4 通过；UI 节点选择、M6.3b、M6.4–M6.7 未做）；CR-003 SECRETARY 设计已验收（2026-12-16）、M7 待实施（M6 后）；CR-004 todos 清理纳入本次重构；M0–M5 E2E 21 用例绿 | 代码仓库根目录（`cmd/` `internal/` `web/` …） |
| 5 | v1 发布与持续交付 | 目标已确认（2026-12-14）；依赖 Stage4 M6 + M7（CR-003 SECRETARY）；含文档重建/远程部署/自举迭代 | `docs/stage5/` |
| Extra | 延后能力（不属于 v1） | 容器/镜像/exec 已移出 v1；能力插件系统研究 | `docs/stage-extra/` |

## 当前 Handoff（Stage 1–3 已验收关闭；Stage 4 重构进行中：M6 → M7 SECRETARY → Stage 5）

### 你在哪

- **2026-12-16 Stage 1–3 验收关闭**：boss 确认 Stage 1 CR-003 原型无疑问、Stage 2/3 无待拍板项；Stage 1–3 关闭（见 [Stage 1 验收记录](docs/stage1/acceptance.md)、[Stage 2 计划](docs/stage2/plan.md)、[Stage 3 计划](docs/stage3/plan.md)）。
- **2026-12-16 启动「Stage 4 重构」**：以 Stage 1 原型为前端还原基准，后端按 M7 SECRETARY + CR-004（todos/相关清理）一并重构；旧数据不保留（均为测试数据，不迁移/不转换）；**重构进行中，尚未完成**。
- **2026-12-15 CR-003 SECRETARY（已验收、纳入 v1；实施中，归 Stage 4 重构）**：A–G 关闭；实施序 **M6 → M7 SECRETARY → Stage 5**（M7 待 M6 后）；详见 [CR-003](docs/changes/CR-003-secretary-role.md)。
- **2026-12-15 CR-004 卡片即消息（2026-12-16 确认）**：todos 表/domain 目标删除，多张未决卡全部展示；Stage1 文档与原型已更新并验收；**后端 todos/相关清理全面纳入本次 Stage 4 重构一并完成（不单独排期）**；旧数据不保留（仅测试数据）；详见 [CR-004](docs/changes/CR-004-cards-as-messages.md) / [ADR-0013](docs/stage2/decisions/ADR-0013-cards-as-messages.md)。
- **Stage 1 已关闭（2026-12-16）**：原 v1.15 验收有效；8 步 onboarding（06 必选秘书）、秘书/ site / 全局会议 / 文档记忆的需求与交互及新原型经 boss 确认通过。
- **Stage 2 已关闭（2026-12-16）**：ADR-0001–0011、ADR-0012（CR-003）、ADR-0013（CR-004）全部已定；关闭条件 = ADR-0012 经 boss 确认 + Stage 3 CR-003 增量设计评审通过，已满足（M6/M7 实施属 Stage 4，不阻塞 Stage 2 关闭）。
- **Stage 3 已关闭（2026-12-16）**：D1–D8 含 CR-003 增量经 boss 验收通过（D8 的 Hub–Node 设计完成，S4/S5 已通过，2026-12-15）；M6/M7 实施属 Stage 4。
- **Stage 4 M0–M5 完成（2026-12-10/12），M6 异地部署/多执行节点进行中（2026-12-16 M6.3 第一片已落，见下）**：Skills v2、提示词 4 层、slug/name、UI E2E 21 用例绿（容器 E7 已移除）；**M7 SECRETARY 设计已验收（2026-12-16），待实施（M6 后）；CR-004 清理纳入本次重构**；Stage 4 在 M6 + M7 完成前不关闭。详见 [CR-001](docs/changes/CR-001-distributed-execution.md)、[CR-003](docs/changes/CR-003-secretary-role.md)、[CR-004](docs/changes/CR-004-cards-as-messages.md)。
- **2026-12-16 M6.3 第一片（Agent 放置与执行）**：Hub 纯控制面（不再创建 `runtime.Manager`，`nodeBroker` 经 WSS 下发 agent start/deliver/stop/cancel）；placement API（`nodeId`、默认本地 node / niuma 默认 leader node、启动校验、启动后锁定）；Node `Executor` + `runtime.Manager`；协议 v1 + 4 MiB read limit + `AG_E2E_FAKE_RUNTIME` 的 `fake` 能力；`node test/distributed/run.mjs` **F1–F4 ALL PASS**，E2E 21/21、`make check` 绿。**M6.3 余项（UI 节点选择器、M6.3b 清理）与 M6.4–M6.7 未做**。详见 [M6](docs/stage4/M6-distributed-execution.md)、[D8 §1.3](docs/stage3/D8-hub-node-execution.md)。

### 先读什么

1. 本文件；
2. 使用与运维：[`docs/guide/operator.md`](docs/guide/operator.md)、[`docs/guide/boss-usage.md`](docs/guide/boss-usage.md)、[`docs/guide/troubleshooting.md`](docs/guide/troubleshooting.md)；
3. [`docs/stage3/README.md`](docs/stage3/README.md)（设计 D1–D8）；
4. [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（已定 ADR）；
5. 需要 MVP 证据时读 [`mvp/README.md`](mvp/README.md) 和 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](mvp/docs/mvp-final/decisions/MVP-BASELINE.md)。

- **代码 review 材料（2026-12-10）**：`docs/stage4/review/` 23 篇（结构/架构/构建/共享底座 + 9 domain + 8 flow + 文档与测试），对应提交 `beedc49`；包含设计 vs 实现偏差与全部已知问题。

### 下一步（Stage 4 重构进行中：M6 → M7 SECRETARY → Stage 5 v1）

- **2026-12-14 变更 CR-001**：异地部署/多执行节点；文档拆入 Stage1 25 + ADR-0011 + D8 + M6；详见 [`docs/changes/CR-001-distributed-execution.md`](docs/changes/CR-001-distributed-execution.md)；S4（Node transport）/S5（session sleep-resume）与 D8 已通过评审（2026-12-15）；M6 实施进行中；
- M6 完成前 Stage 4 不关闭，Stage 5 不开始；M6 完成后进入 M7 SECRETARY（以 Stage 1 原型为前端还原基准，与 CR-004 清理一并重构），之后才进入 Stage 5。
- **Stage 4 重构范围（2026-12-16 启动）**：以 Stage 1 原型为前端还原基准，后端 M7 SECRETARY + CR-004（todos/相关清理）一并重构；旧数据不保留（均为测试数据，无需迁移兼容）；M0–M5 既有 as-built 作为重构基础，M6.3 已落状态保留。
- **M6.3 第一片已落（2026-12-16）**；下一步：M6.3 余项（UI 节点选择器、M6.3b 清理、终验）→ M6.4 sleep/wake → M6.5 持久 seq/replay/离线排队 → M6.6 reconcile/安全/部署 → M6.7 远程 Linux flow 验收；详见 [M6](docs/stage4/M6-distributed-execution.md)。
- Stage 5：v1 发布与持续交付——移除过程文档、重建对外/开发文档、GitHub tag 自动部署到 43.153.79.19、生产自举迭代；详见 [`docs/stage5/README.md`](docs/stage5/README.md)；
- 完成标准：PR 单元测试绿 + 现有 UI E2E 回归绿 + M6 分布式 flow（Node/放置/休眠/replay/重启）绿；4 runtime 真机 smoke 里程碑手工跑；
- 设计依据：[`docs/stage3/README.md`](docs/stage3/README.md)（D1–D8 已验收，2026-12-16）+ [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（ADR-0001–0013）。

### 决策日志（Stage 2）

- 2026-12-04：单二进制是硬条件；首版不做成本能力（ADR-0009）；10 份 ADR 收敛到评审版。
- 2026-12-04：S1 spike 完成（Node SEA vs Go 最小 hub：内存 / 体积 / 启动 / 插件形态，见 `docs/stage2/spikes/S1-packaging-memory.md`）。
- 2026-12-07：ADR-0001 定：hub 用 **Go**（生效条件：S2 用真实 DSH 跑通 adapter 链路）。
- 2026-12-07：ADR-0002 范围定：v1 支持 **DSH / Codex / Claude Code / Pi** 4 种 runtime；S2 用各自最便宜模型验证 adapter 契约。
- 2026-12-07：S2 完成：4 runtime × 最便宜模型 × 统一 adapter 契约全部真机跑通（`docs/stage2/spikes/S2-adapter-matrix.md`）；DSH 插件路径留 Stage 3 第一项；审批移出 adapter 契约，改为平台 approval MCP。
- 2026-12-07：ADR-0004 定 SQLite；ADR-0005 定本地 OTel（无云遥测；“健康摘要”一词删除，/api/health 仅存活探针，运行状态用 OTel metrics）。
- 2026-12-07：ADR-0006 不做桌面壳；ADR-0007 方案 A（单二进制+安装脚本）；ADR-0008 token-only；ADR-0010 改为自动 git 保存整个数据目录，无手动备份（取代 Stage 1 的 C1 开关/C4 backup 命令）。

### 决策日志（Stage 3）

- 2026-12-16：**Stage 1–3 验收关闭；启动「Stage 4 重构」**：boss 确认 Stage 1 CR-003 原型无疑问、Stage 2/3 无待拍板项；Stage 1–3 关闭（Stage 2 关闭条件 = ADR-0012 经 boss 确认 + Stage 3 CR-003 增量评审通过，已满足）。启动 Stage 4 重构：以 Stage 1 原型为前端还原基准，后端 M7 SECRETARY + CR-004（todos/相关清理）一并重构；旧数据不保留（均测试数据），不迁移/不转换；M7 在 M6 后实施。
- 2026-12-16：**M6.3 第一片（Agent 放置与执行）落地**：Hub 去掉 `runtime.Manager`（`nodeBroker` 经 WSS 下发 start/deliver/stop/cancel）；placement API（`nodeId`、默认本地/leader node、启动校验/锁定）；Node `Executor` + `runtime.Manager`；协议 v1、4 MiB read limit、`AG_E2E_FAKE_RUNTIME` 的 `fake` 能力；`test/distributed` F1–F4 通过，E2E 21/21、`make check` 绿。未做：UI 节点选择器、M6.3b 清理、M6.4–M6.7。
- 2026-12-14：**Stage 1–4 重新打开（CR-001）**：Hub 纯控制面 + ag-node 执行面；agent 选 Node；niuma 默认 leader Node；runtime session 跨进程 resume；idle 休眠；delivery seq/checkpoint replay；所有 agent 只经 Hub；代码来源不属于 AG；不做 Stage4 兼容。
- 2026-12-15：**CR-003 SECRETARY 设计收敛并纳入 v1**：新增全局唯一 secretary 角色、boss room/多领导者会议/自由知识目录等；v1 收口顺序改为 M6 → M7 SECRETARY → Stage 5；详见 [CR-003](docs/changes/CR-003-secretary-role.md)。

- 2026-12-07：D1–D4 设计评审通过（D1/D2 已确认；D3/D4 按 boss review 修订）：
  - 工具面收敛：取消**通用 job 概念**（保留 sync/async 工具；async 仅 `image_build`/`container_exec`，返回领域句柄，状态用 `image_list`/`container_logs` 查）；取消 artifact 工具（大输出 = agent cwd 下 tmp 目录、runtime 原生工具读）；
  - 审批/知会合并进 `room_say` 消息卡（回归 Stage 1「审批是直聊时间线里的消息卡」；无 approvalId/status/list；裁决 = boss 的 `decision` 消息）；
  - `room_say` 支持一次多条消息 + `threadRootId`（`thread_say` 合并）；
  - 平台不提供 bash/通用文件/exec 工具；容器/镜像工具保留（其中 2 个 async）；repo 类工具（tree/log/read/search/diff/merge）全部移出 v1（agent 原生 git；boss 不看 diff）；
  - SQLite 去掉 jobs/artifacts/approvals 表（容器/镜像/exec 用领域表），待办派生自卡片消息；
  - 恢复 agent inbox：`notice_list` / `notice_read` + `notices` 表（平台→agent 跨房间通知，不占房间 seq/水位；delivery 合并推送）；`notice_to_boss` 仍并进 `room_say` 知会卡。

- 2026-12-08：**D3 通过**（工具面 51 个：sync/async、`room_say` 卡片消息、tmp 输出目录、agent inbox；无 job/artifact/repo 工具）；D4 进入评审。
- 2026-12-08：**D4 通过**（27 张普通表 + 1 个 FTS5 索引；`config.toml` 为配置唯一真源；白板/知识库内容真源在 markdown，不建 DB 索引表）。
- 2026-12-09：**D5 通过**（排障优先：trace + 结构化日志 + turn 记录 + 5 个排障计数；不做性能采集/指标平台）；D6（测试/CI/前端）设计中。
- 2026-12-09：**D6 通过**（只有单元测试 + E2E；main E2E 通过 = ready to use；前端无单测；nightly/release 延后到对外前）；D7 汇总评审材料提交。
- 2026-12-09：**D7 通过，Stage 3 完成**；boss 确认 4 项：①Stage 4 真机资源用现有 4 runtime + 最便宜模型；②v1 容器工具依赖本机 docker，缺 docker 报 `CONTAINER_UNAVAILABLE` 可接受；③E2E 绿后 boss 手工走查 M2–M5 = ready to use；④签名/分发/升级演练/nightly 延后到 Stage 5。
- 2026-12-09：**Stage 4 开始并完成 M0**：Go 工程骨架、config.toml、SQLite 27 表 + FTS5 迁移、boss/agent token 鉴权、/health、/meta、MCP endpoint 骨架；`make test` 绿。
- 2026-12-10：**Stage 4 整改完成**：gap register 全部条目落地（团队/workspace/工具面/可靠性/观测/E2E 16 用例/文档 as-built），review 材料按最终实现重出，待 boss review；DSH/Pi 真机凭据外部阻塞。
- 2026-12-10：**Stage 4 判定不通过**：review 发现 D1–D6 规格未实现（niuma/workspace/硬化/观测/工具面等）；建立 gap register，按批次整改。
- 2026-12-12：**Skills v2 + agent slug 实现**：DB v4 `skills` 仓库、boss HTTP CRUD、leader MCP 5 工具（工具面 61）、每 leader 已选独立、niuma 创建/修改选 skills 并热更、删除/停用跳过、Markdown 编辑前端；agent id 改为 slug（`brave-otter`）+ 展示名（`Brave Otter`）；E2E 扩到 20 用例，`make check` 绿。
- 2026-12-10：**代码 review 材料产出**：`docs/stage4/review/`（23 篇，对应提交 beedc49），Stage 4 待 boss review 通过。
- 2026-12-09：**进程边界修订（v0.3）**：取消 adapter 子进程/子命令，进程统一为 hub + agent 两类；driver 改为 hub 内 goroutine（D2 v0.3 §1.1.1、ADR-0003 修订）；单测/E2E E1–E10 重跑全绿。
- 2026-12-09：**M4–M5 完成 + Stage 4 完成**：项目/需求/任务/知识库/白板/容器工具与前端页面、会议、自动 git、tmp 输出策略、SPA 内嵌单二进制；E2E E1–E10 全绿 = ready to use。
- 2026-12-09：**M1–M3 完成**：agents/rooms/delivery/SSE + MCP 工具面（whoami/room_read/room_say/no_reply/notice_*/acceptance_submit/work 工具）、审批/知会/验收卡与裁决、通知 inbox、Vue 前端（setup/直聊/验收/设置）；runtime manager + DSH 控制面（真实 DSH + plugins/dsh + HTTP MCP 验证通过）+ codex/claude/pi adapter；E2E E1/E2/E4/E5 绿。

### 决策日志（Stage Extra）

- 2026-12-15：**容器/镜像/exec 能力移出 v1**（CR-002）；转入 Stage Extra。原因：能力增强而非核心闭环、场景未验证、可独立上线、可能需要 AG 级插件系统。未来方向：Hub 作为 OCI 镜像源 + Node/外部部署，可选 AG 托管部署；本期不实现。当前 as-built 容器代码需在 M6 清理。

### 不要做什么

- 不要继续扩 Stage 1 原型；
- 不要把 MVP 代码当产品底座；
- 不要把已经否决的 DSH Web 网关重新引入；
- 不要在 ADR 未定前写生产代码。

## 目录

```text
ROADMAP.md
mvp/                  冻结的 MVP 代码、文档、证据
docs/stage1/          Stage 1 产品定义、Vue 原型、交互规范
docs/stage2/          Stage 2 计划、当前 ADR（ADR-0001–0013）
docs/stage3/          Stage 3 工程底座计划
docs/stage4/          Stage 4 按里程碑重建（Stage 4 重构进行中）
docs/stage5/          Stage 5 v1 发布与持续交付
docs/changes/         跨 stage 变更请求（CR-001–004）
```

## 历史

- Stage 0 结论：`mvp/docs/mvp-final/`
- Stage 1 验收：`docs/stage1/acceptance.md`
- Stage 2 计划：`docs/stage2/plan.md`
