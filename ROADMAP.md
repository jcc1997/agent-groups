# Agent Groups Roadmap

- 状态：执行中 · Stage 1–3 已验收关闭（2026-12-16）· **Stage 4 已验收关闭（2026-12-17）** · **Stage 5 进行中（2026-12-17 启动；M8 完成；M9 实现+验证完成，待 boss 审阅；M10 未开始）**
- 更新：2026-12-17
- 原则：MVP 只产出认知，不产出产品；每个 stage 完成并经确认后才进入下一个。

## 总览

| Stage | 内容 | 状态 | 目录 |
|---|---|---|---|
| 0 | MVP 收口 | ✅ 已完成（2026-11-27） | `mvp/`（冻结） |
| 1 | 产品定义 | ✅ **已验收关闭（2026-12-16）**：原 v1.15 验收有效；CR-003 增量（需求/交互/8 步 onboarding/秘书与 site/全局会议文档+原型）经 boss 确认通过 | `docs/stage1/` |
| 2 | 架构与选型 | ✅ **已验收关闭（2026-12-16）**：ADR-0001–0013 全部已定（含 CR-003 ADR-0012、CR-004 ADR-0013）；CR-003 增量随 Stage 3 评审通过 | `docs/stage2/` |
| 3 | 技术方案与工程架构设计 | ✅ **已验收关闭（2026-12-16）**：D1–D8 含 CR-003 增量（secretary/site/全局会议/知识目录）经 boss 验收通过；D8 分布式执行设计完成 | `docs/stage3/` |
| 4 | 按里程碑重建 | ✅ **已验收关闭（2026-12-17）**：M0–M5 既有 + Stage 4 重构（`web/` 还原 Stage 1 原型 IA/视觉；M7 SECRETARY W1–W11；CR-004 卡片即消息与 todos 全删；M6.3b–M6.7，schema 当前 **v8**；MCP 65 工具）；`make check`/`go test ./... -count=1` 绿、E2E **29/29 passed**、distributed **F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS** + **F12 真实 Claude PASS** + **2026-12-17 跨机 C1–C5 ALL PASS（112.2s，`4ea91c5`）**；boss 验收「OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成」；见 [Stage 4 验收记录](docs/stage4/acceptance.md)、[evidence](docs/stage4/evidence/README.md) | 代码仓库根目录（`cmd/` `internal/` `web/` …） |
| 5 | v1 发布与持续交付 | 🔧 **进行中（2026-12-17 启动；M8–M14 里程碑 2026-12-17 确认；M8 完成）**：**M8 完成（2026-12-17）**——OpenCode 第 5 runtime `82e3ea8`、免费模型真实 smoke 2 个 PASS、prompt 两 bug `0da6929`、`make check`/E2E 29/29/distributed F1–F11 ALL PASS 63.0s，证据 [opencode-runtime.md](docs/stage5/opencode-runtime.md)；**M9 角色层落地：实现+验证完成（2026-12-17），待 boss 审阅；M10 未开始（gate：boss 确认 M9 后再进 M10）**——schema **v9** `persona_templates`（5 内置人格）、6 内置 skills（leader 默认 5；`managing-up` + `task-framing` 替代 `requirement-design`）/ 默认矩阵 / 权限、`knowledge/boss/` leader+secretary 读写、Secretary 低自主定位；QA E2E **32/32 passed**（45990 单 runner，1.3m）、`go test ./... -count=1` 全绿；审核包 [m9-review.md](docs/stage5/m9-review.md) → M10 角色层实测 + 项目层生长 skill → M11 文档重建/清理 → M12 发布流水线 + 公网部署硬化 → M13 v1 发布 → M14 自举（boss 实际开始使用时启动；工程侧交付自举 skill，真实迭代由 boss 操作）；含 Stage 4 遗留归属，见 [Stage 5 README](docs/stage5/README.md) §0.1 | `docs/stage5/` |
| Extra | 延后能力（不属于 v1） | 容器/镜像/exec 已移出 v1；能力插件系统研究 | `docs/stage-extra/` |

## 当前 Handoff（Stage 1–4 已验收关闭；Stage 5 进行中：2026-12-17 启动）

### 你在哪

- **2026-12-16 Stage 1–3 验收关闭**：boss 确认 Stage 1 CR-003 原型无疑问、Stage 2/3 无待拍板项；Stage 1–3 关闭（见 [Stage 1 验收记录](docs/stage1/acceptance.md)、[Stage 2 计划](docs/stage2/plan.md)、[Stage 3 计划](docs/stage3/plan.md)）。
- **2026-12-17 Stage 4 验收通过并关闭，Stage 5 启动**：boss 原话「OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成」；见 [Stage 4 验收记录](docs/stage4/acceptance.md)。验收范围：M0–M5 既有 + Stage 4 重构（Stage 1 原型前端还原 + M7 SECRETARY W1–W11 + CR-004 + M6.3b–M6.7，schema 当前 **v8**）；2026-12-17 跨机 Hub↔Node 补验 C1–C5 在 `4ea91c5`。**Stage 5 进行中（2026-12-17 启动；M8–M14 里程碑 2026-12-17 确认）**，入口见 [docs/stage5/README.md](docs/stage5/README.md) §0.0（启动与 Stage 4 遗留）与 §0.1（M8–M14：**M8 完成**；**M9 实现+验证完成待 boss 审阅；M10 未开始（gate）**；**M14 boss 实操 + 自举 skill**）。
- **2026-12-17 Stage 5 M8 完成（OpenCode 第 5 runtime）**：`82e3ea8`（OpenCode adapter / 注册 / 检测 / Node 能力 / Manager / UI + `docs/stage5/opencode-runtime.md` + guides 5 runtime）；真实免费模型 smoke 2 个 PASS（`opencode/deepseek-v4.1-flash-free`：turn1 whoami/room_say，stop→start 同 session 召回 marker；`opencode/big-pickle`）；MCP 65 工具、系统提示 instructions marker 生效；两个 prompt bug 已修 `0da6929`；Frame v0 冻结；lead 合并后 HEAD 复跑门禁：`make check` 绿、E2E **29/29 passed**、distributed **F1–F11 ALL PASS 63.0s**。证据 [opencode-runtime.md](docs/stage5/opencode-runtime.md)。**下一步 M9 角色层落地（随后 M9 已实现+验证完成、待 boss 审阅，见上条 2026-12-17 M9 条）**。
- **2026-12-17 Stage 5 M9 角色层落地：实现+验证完成，待 boss 审阅；M10 未开始（gate：boss 确认 M9 后再进 M10）**：schema **v9** `persona_templates`（**5 内置人格**：`leader-design-veteran`[default] / `leader-eng-pragmatic` / `leader-product-delivery` / `secretary-default` / `niuma-default`；custom boss CRUD、copy-on-create + provenance、`"none"` 基线；prompt-preview 5 层）；固定 L0（PlatformIntro + CollaborationWorkflow + hardRules）→ 可编辑 persona → skills；移除 `RoleCommon`/旧 `role_*` 注入（legacy `[prompts].role_*` 解析但忽略+warn）；Secretary 低自主助理/文书定位（旧 bug 修）；niuma 不继承 leader 人格（旧 bug 修）；**6 内置 skills**（`platform-model` / `managing-up` / `team-delivery` / `task-execution` / `task-framing` / `review-practice`；**leader 默认 5**、secretary 仅 `managing-up`、niuma 无默认；退役 **5**：`boss-alignment` / `team-roles` / `secretary-duty` / `git-workflow` / `requirement-design`；旧别名 `boss-communication` 遗留 platform 行清理）+ 审阅反馈 addendum（`boss-communication`→`managing-up`；`task-framing` 替代 `requirement-design`）；skills 权限矩阵（secretary 可改/删 platform 固定外一切；leader 可改/删 leader-created；`defaultSelected` 仅 boss；niuma forbidden）；**`knowledge/boss/` leader+secretary 可读/写/删、niuma 不可**；UI 模板选择/保存、Settings 06 固定层预览、Prompt Preview。验证：QA 单 runner **E2E 32/32 passed**（45990，1.3m；24 spec/32 tests；21/29 基线修到 32/32；onboarding `secretary-duty` 旧 id 400 已由 fe-m9 修）；`go test ./... -count=1` 全绿（be-opencode/be-core 实测）；`go build ./...`、gofmt/vet 干净；lead 合并后 HEAD 复跑：`make check` 绿、E2E **32/32**、distributed **F1–F11 ALL PASS 65.0s**。审核包：[m9-review.md](docs/stage5/m9-review.md)（[m9-builtin-personas.md](docs/stage5/m9-builtin-personas.md)、[managing-up-skill.md](docs/stage5/managing-up-skill.md)、[prompt-skill-candidate-01.md](docs/stage5/prompt-skill-candidate-01.md)、[project-playbook-skill.md](docs/stage5/project-playbook-skill.md)）。**待 boss 审阅；M10 未开始；Stage 5 进行中不变**。
- **2026-12-16 Stage 4 重构 / M6 / M7 实现+验证完成（历史；2026-12-17 已随 Stage 4 验收通过）**：M6 收口（M6.3b–M6.7；schema v8；F1–F11 本地/远程 ALL PASS；F12 真实 Claude smoke PASS；跨机 C1–C5 ALL PASS）+ M7 SECRETARY + CR-004（todos/相关清理）+ 前端还原；旧数据不保留（均为测试数据，不迁移/不转换）。
- **2026-12-15 CR-003 SECRETARY（已验收、纳入 v1；M7 已随 Stage 4 验收通过 2026-12-17）**：A–G 关闭；实施序 **M6 → M7 SECRETARY → Stage 5** 已走完 M6/M7；M7 W1–W11 主体已落地（见 [M7-secretary.md](docs/stage4/M7-secretary.md)）；详见 [CR-003](docs/changes/CR-003-secretary-role.md)。
- **2026-12-15 CR-004 卡片即消息（2026-12-16 已实现；2026-12-17 随 Stage 4 验收通过）**：todos 表/domain/API/SSE/tool/one-pending 已全删；多张未决卡由消息 `card` 投影派生、全部展示；旧数据不保留（仅测试数据）；详见 [CR-004](docs/changes/CR-004-cards-as-messages.md) / [ADR-0013](docs/stage2/decisions/ADR-0013-cards-as-messages.md)。
- **Stage 1 已关闭（2026-12-16）**：原 v1.15 验收有效；8 步 onboarding（06 必选秘书）、秘书 / site / 全局会议 / 文档记忆的需求与交互及新原型经 boss 确认通过。
- **Stage 2 已关闭（2026-12-16）**：ADR-0001–0011、ADR-0012（CR-003）、ADR-0013（CR-004）全部已定；关闭条件 = ADR-0012 经 boss 确认 + Stage 3 CR-003 增量设计评审通过，已满足（M6/M7 实施属 Stage 4，不阻塞 Stage 2 关闭）。
- **Stage 3 已关闭（2026-12-16）**：D1–D8 含 CR-003 增量经 boss 验收通过（D8 的 Hub–Node 设计完成，S4/S5 已通过，2026-12-15）；M6/M7 实施属 Stage 4，已随 Stage 4 验收通过（2026-12-17）。
- **Stage 4 M0–M5 完成（2026-12-10/12）；M6 已收口（2026-12-16；2026-12-17 随 Stage 4 验收通过）**：M6.3 第一片 → UI 节点选择器 + M6.3b 清理 → M6.4 sleep/wake/session → M6.5 **schema v8** 持久 seq/replay/离线排队（`deliveries.seq` + `UNIQUE(agent_id, seq)`；Node `lastAppliedSeq`）→ M6.6 reconcile/ownership fence/revoke/安全部署文档 → M6.7 远程 Linux 验收 + 2026-12-17 跨机 Hub↔Node 补验；`test/distributed` **F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS（`--strict`）**，**F12 真实 Claude Code sleep→wake 同 session PASS**（仅 Claude），**跨机 C1–C5 ALL PASS（112.2s，Mac Hub ↔ `ssh cloud` Linux Node，SSH 反向同端口隧道，fake runtime 仅远程）**。**M7 SECRETARY + CR-004 + 前端还原主体已落**：前端还原 Stage 1 原型 IA（17 条路由、8 步 onboarding、秘书 tab/boss room、全局会议、Settings 11 节、Search/Cmd+K、SitePanel、@/skill composer、cards-as-messages；保留技能仓库/LeaderConfig 全字段/team/nodes/projects/knowledge/board/acceptance 真实能力），后端 schema v7（M6.5 起 v8）、CR-004 清理、M7 W1–W11（secretary 单例、site×delivery、五类 room、共享 office、/meetings*、knowledge_*、审计、门禁）落地，MCP 65 工具；旧数据丢弃（均测试数据）。`make check` 绿、`go test ./... -count=1` 全绿、`make build` 可用、**E2E 29/29 passed**（23 spec 文件 / 29 tests，schema v8 适配后，单 runner，1.2m，exit 0；旧 21 条已按新 IA/契约重写/扩展）。**M6 + M7 已随 Stage 4 验收通过；Stage 4 已关闭，Stage 5 已启动**。详见 [CR-001](docs/changes/CR-001-distributed-execution.md)、[CR-003](docs/changes/CR-003-secretary-role.md)、[CR-004](docs/changes/CR-004-cards-as-messages.md)、[M6](docs/stage4/M6-distributed-execution.md)、[M7](docs/stage4/M7-secretary.md)、[evidence](docs/stage4/evidence/README.md)、[Stage 4 验收记录](docs/stage4/acceptance.md)。
- **2026-12-16 M6.3 第一片（Agent 放置与执行；历史）**：Hub 纯控制面（不再创建 `runtime.Manager`，`nodeBroker` 经 WSS 下发 agent start/deliver/stop/cancel）；placement API（`nodeId`、默认本地 node / niuma 默认 leader node、启动校验、启动后锁定）；Node `Executor` + `runtime.Manager`；协议 v1 + 4 MiB read limit + `AG_E2E_FAKE_RUNTIME` 的 `fake` 能力；`node test/distributed/run.mjs` F1–F4 在该片时通过（后续 M6.3b–M6.7 已收口，跨机 C1–C5 补验 ALL PASS）。详见 [M6](docs/stage4/M6-distributed-execution.md)、[D8 §1.3](docs/stage3/D8-hub-node-execution.md)。

### 先读什么

1. 本文件；
2. 使用与运维：[`docs/guide/operator.md`](docs/guide/operator.md)、[`docs/guide/boss-usage.md`](docs/guide/boss-usage.md)、[`docs/guide/troubleshooting.md`](docs/guide/troubleshooting.md)；
3. [`docs/stage3/README.md`](docs/stage3/README.md)（设计 D1–D8）；
4. [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（已定 ADR）；
5. 需要 MVP 证据时读 [`mvp/README.md`](mvp/README.md) 和 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](mvp/docs/mvp-final/decisions/MVP-BASELINE.md)。

- **代码 review 材料（2026-12-10，较早基线）**：`docs/stage4/review/` 23 篇（结构/架构/构建/共享底座 + 9 domain + 8 flow + 文档与测试），对应提交 `beedc49`；M6/M7/Stage4 重构的当前 as-built 与证据以 [stage4/README.md](docs/stage4/README.md)、[M6](docs/stage4/M6-distributed-execution.md)、[M7](docs/stage4/M7-secretary.md)、[evidence/README.md](docs/stage4/evidence/README.md) 为准（review/README 顶部已注明）。

### 下一步（Stage 5 进行中，2026-12-17 启动）

- **Stage 4 已验收关闭（2026-12-17）**：见 [Stage 4 验收记录](docs/stage4/acceptance.md)；[Stage 5 README](docs/stage5/README.md) §0.0 记录启动决定与 Stage 4 遗留。
- **Stage 5 里程碑 M8–M14（2026-12-17 boss 确认）**：**M8 完成（2026-12-17）**——OpenCode 第 5 runtime `82e3ea8`（真实免费模型 smoke 2 个 PASS；MCP 65 工具、系统提示 marker、同 session 续聊）、prompt 两 bug `0da6929`；lead 合并后 HEAD 复跑：`make check` 绿、E2E **29/29 passed**、distributed **F1–F11 ALL PASS 63.0s**；证据 [opencode-runtime.md](docs/stage5/opencode-runtime.md)。**M9 角色层落地：实现+验证完成（2026-12-17），待 boss 审阅；M10 未开始（gate：boss 确认 M9 后再进 M10）**——schema v9、5 内置人格、6 内置 skills（leader 默认 5；managing-up / task-framing）/权限、`knowledge/boss/` leader+secretary 读写、Secretary 低自主定位；QA 单 runner E2E **32/32 passed**（45990，1.3m）、`go test ./... -count=1` 全绿；lead 合并后 HEAD 复跑：`make check` 绿、E2E **32/32**、distributed **F1–F11 ALL PASS 65.0s**；审核包 [m9-review.md](docs/stage5/m9-review.md)（[m9-builtin-personas.md](docs/stage5/m9-builtin-personas.md)、[managing-up-skill.md](docs/stage5/managing-up-skill.md)、[prompt-skill-candidate-01.md](docs/stage5/prompt-skill-candidate-01.md)、[project-playbook-skill.md](docs/stage5/project-playbook-skill.md)）。M10 角色层实测 + 项目层生长 skill（未开始）；M11 v1 文档重建 + 旧过程文档清理；M12 发布流水线 + 公网部署硬化；M13 v1 发布；M14 自举（boss 实际开始使用生产实例时启动；工程侧交付自举 skill，真实迭代由 boss 操作）。Frame 依据 `prompt-skill-frame.md`（`frame-v0` 冻结）；旧 `role-layer-guidance.md` 已作废；Stage 4 遗留归属见 [Stage 5 README](docs/stage5/README.md) §0.1。
- **Stage 4 遗留归属（随验收接受；不写成已修复）**：公网直连 WSS/TLS 证书验证与部署硬化 → **M12**；真实 runtime 覆盖（OpenCode/Codex/DSH/Pi、真实模型 UI 走查）→ **M8/M10**；E2E 偶发 SQLite 锁/稳定性 → **M8/M12**（视需要）；旧 23 篇 review / 旧过程文档 → **M11**；角色层 prompt/skills、项目层生长 skill → **M9/M10**（旧 role-layer-guidance 已作废）；远程 tmp 跨机传输、跨机 F6–F8、Cmd+K 知识全文、图片/富文本 token、`cancel` harness 等非发布阻塞项 → **M14 / 自举 backlog**。
- **Stage 4 最终门禁（已满足，2026-12-17 验收）**：`make check` 绿、`go test ./... -count=1` 全绿、`make build` 可用、E2E **29/29 passed**（23 spec / 29 tests，单 runner，schema v8）、distributed **F1–F11 本地 64.7s / 远程 49.7s ALL PASS** + **F12 真实 Claude PASS** + **跨机 C1–C5 ALL PASS（112.2s）**；证据 [evidence/README.md](docs/stage4/evidence/README.md)。
- **设计依据**：[`docs/stage3/README.md`](docs/stage3/README.md)（D1–D8 已验收，2026-12-16）+ [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（ADR-0001–0013）。
- **2026-12-14 变更 CR-001**：异地部署/多执行节点；文档拆入 Stage1 25 + ADR-0011 + D8 + M6；S4/S5 与 D8 已通过评审（2026-12-15）；**M6 已随 Stage 4 验收通过（2026-12-17）**。
- **Stage 5**：v1 发布与持续交付——**进行中（2026-12-17 启动；M8 完成；M9 实现+验证完成，待 boss 审阅；M10 未开始）**：**M8 完成**——OpenCode 第 5 runtime `82e3ea8` + 免费模型 smoke 2 PASS + gates（make check / E2E 29/29 / distributed 63.0s）；**M9 角色层落地：实现+验证完成（2026-12-17），待 boss 审阅；M10 未开始（gate）**——schema v9、5 内置人格、6 内置 skills（leader 默认 5；managing-up / task-framing）/权限、boss memory 权限、E2E **32/32**、Go tests 全绿；审核包 [m9-review.md](docs/stage5/m9-review.md)；→ M10 实测 + 项目层生长 skill → M11 文档重建/清理 → M12 发布流水线 + 公网部署硬化 → M13 v1 发布 → M14 自举（boss 实操 + 自举 skill）；详见 [`docs/stage5/README.md`](docs/stage5/README.md) §0.1。

### 决策日志（Stage 2）

- 2026-12-04：单二进制是硬条件；首版不做成本能力（ADR-0009）；10 份 ADR 收敛到评审版。
- 2026-12-04：S1 spike 完成（Node SEA vs Go 最小 hub：内存 / 体积 / 启动 / 插件形态，见 `docs/stage2/spikes/S1-packaging-memory.md`）。
- 2026-12-07：ADR-0001 定：hub 用 **Go**（生效条件：S2 用真实 DSH 跑通 adapter 链路）。
- 2026-12-07：ADR-0002 范围定：v1 支持 **DSH / Codex / Claude Code / Pi** 4 种 runtime；S2 用各自最便宜模型验证 adapter 契约。
- 2026-12-07：S2 完成：4 runtime × 最便宜模型 × 统一 adapter 契约全部真机跑通（`docs/stage2/spikes/S2-adapter-matrix.md`）；DSH 插件路径留 Stage 3 第一项；审批移出 adapter 契约，改为平台 approval MCP。
- 2026-12-07：ADR-0004 定 SQLite；ADR-0005 定本地 OTel（无云遥测；“健康摘要”一词删除，/api/health 仅存活探针，运行状态用 OTel metrics）。
- 2026-12-07：ADR-0006 不做桌面壳；ADR-0007 方案 A（单二进制+安装脚本）；ADR-0008 token-only；ADR-0010 改为自动 git 保存整个数据目录，无手动备份（取代 Stage 1 的 C1 开关/C4 backup 命令）。

### 决策日志（Stage 3）

- 2026-12-17：**Stage 5 M9 角色层落地：实现+验证完成，待 boss 审阅；M10 未开始（gate）**：schema **v9** `persona_templates`（5 内置：`leader-design-veteran`[default] / `leader-eng-pragmatic` / `leader-product-delivery` / `secretary-default` / `niuma-default`；custom boss CRUD、copy-on-create + provenance、`"none"` 基线；prompt-preview 5 层）；固定 L0（PlatformIntro + CollaborationWorkflow + hardRules）→ 可编辑 persona → skills；移除 `RoleCommon`/旧 `role_*` 注入，legacy `[prompts].role_*` 忽略+warn；Secretary 低自主助理/文书定位；niuma 不继承 leader 人格；**6 内置 skills**（platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；**leader 默认 5**、secretary 仅 managing-up、niuma 无默认；退役 **5**：boss-alignment / team-roles / secretary-duty / git-workflow / requirement-design；旧别名 boss-communication 遗留 platform 行清理）；审阅反馈 addendum：`boss-communication`→`managing-up`、`task-framing` 替代 `requirement-design`；skills 权限矩阵（secretary 可改 platform 固定外一切；leader 可改 leader-created；defaultSelected 仅 boss；niuma forbidden）；`knowledge/boss/` leader+secretary 读写删；UI 模板/固定层预览/Prompt Preview。验证：QA 单 runner **E2E 32/32 passed**（45990，1.3m；24 spec/32 tests；21/29 基线修到 32/32；onboarding `secretary-duty` 旧 id 400 已由 fe-m9 修）；`go test ./... -count=1` 全绿；`go build`/gofmt/vet 干净；lead 合并后 HEAD 复跑：`make check` 绿、E2E **32/32**、distributed **F1–F11 ALL PASS 65.0s**。**M9 待 boss 审阅（审核包 [m9-review.md](docs/stage5/m9-review.md)），M10 未开始；不写 M9 已验收**；Stage 4 已关闭、Stage 5 进行中不变。
- 2026-12-17：**M9 审阅反馈 addendum（已实施）**：boss 反馈后 `boss-communication` → `managing-up`（英文职场词；中文名仍「与 boss 沟通」）；`task-framing`（接任务先定框）替代 `requirement-design`（正式需求规则并入）；当前内置 **6**：platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；**leader 默认 5**；secretary 默认仅 `managing-up`；niuma 无默认；**退役 5**：boss-alignment / team-roles / secretary-duty / git-workflow / requirement-design（旧别名 boss-communication 遗留 platform 行清理，用户自建保留）。**术语表（Frame / Brief / Swarm / Handback / Rollup / Playbook）已作为固定 L0 `Terms we use` 嵌入 CollaborationWorkflow（prompt-v5；所有角色可见；不是 skill）**，`docs/stage5/glossary.md` 为审核稿。整体状态仍为 **M9 实现+验证完成，待 boss 审阅；M10 未开始**；addendum 最终门禁（lead 复跑）：`make check` 绿、E2E **32/32 passed**、distributed **F1–F11 ALL PASS 65.1s**、`go test ./... -count=1` 全绿。见 [m9-review.md](docs/stage5/m9-review.md)、[glossary.md](docs/stage5/glossary.md)、[task-framing-skill.md](docs/stage5/task-framing-skill.md)、[managing-up-skill.md](docs/stage5/managing-up-skill.md)。
- 2026-12-17：**Stage 5 M8 完成：OpenCode 第 5 runtime 接入并验证**：`82e3ea8`（OpenCode adapter / 注册 / 检测 / Node 能力 / Manager / UI + `docs/stage5/opencode-runtime.md` + guides 5 runtime）；真实免费模型 smoke 2 个 PASS：`opencode/deepseek-v4.1-flash-free`（leader / session 续聊召回 marker）与 `opencode/big-pickle`，MCP 65 工具、系统提示 instructions marker 生效；两个 prompt bug 修复 `0da6929`；Frame v0 冻结、`prompt-layers-design.md` 设计稿、候选 `prompt-skill-candidate-01.md` 已交 boss 看（待反馈）；lead 合并后 HEAD 复跑：`make check` 绿、E2E **29/29 passed**、distributed **F1–F11 ALL PASS 63.0s**（be-opencode 合并前另跑 64.0s；E2E 曾遇一次已知 08-autogit 偶发超时，重跑通过）。**下一步 M9 角色层落地（随后已实现+验证完成，待 boss 审阅，见上方 M9 条）**；M14 仍为 boss 实操 + 自举 skill；Stage 4 已关闭、Stage 5 进行中不变。见 [opencode-runtime.md](docs/stage5/opencode-runtime.md)、[Stage 5 README](docs/stage5/README.md) §0.1。
- 2026-12-17：**boss 确认 Stage 5 里程碑 M8–M14，并给定两点调整**：**M9 角色层落地时先给 boss 看**（交付后先确认再进入 M10）；**M14 自举由 boss 实际开始使用生产实例时触发**——工程侧交付自举 skill 给 Agent Groups 项目团队，真实迭代由 boss 操作，不由 lead 代跑。M8 评测底座 + OpenCode runtime（当时进行中；后于同日完成，见上条；Secretary 角色层 / niuma 继承 leader prompt 两 bug 已修，`0da6929`）；M9 角色层落地；M10 角色层实测 + 项目层生长 skill；M11 文档重建/清理；M12 发布流水线 + 公网部署硬化；M13 v1 发布；M14 自举（boss 验收后 Stage 5 关闭）。Stage 4 遗留归属见 [Stage 5 README](docs/stage5/README.md) §0.1；旧 `role-layer-guidance.md` 草稿作废（历史参考），当前依据 `prompt-skill-frame.md`（frame-v0 冻结）/ `prompt-layers-design.md`（设计稿待审）。**Stage 4 已关闭、Stage 5 进行中不变**。
- 2026-12-17：**Stage 4 验收通过并关闭，Stage 5 启动**：boss「OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成」。验收范围：M0–M5 既有 + Stage 4 重构（前端还原 + M7 W1–W11 + CR-004）+ M6.3b–M6.7；2026-12-17 跨机 Hub↔Node 补验 C1–C5 ALL PASS（`4ea91c5`；Mac Hub ↔ `ssh cloud` Linux Node，SSH 反向同端口隧道真实 WSS，fake runtime 仅远程，112.2s）。最终门禁：`make check` 绿、`go test ./... -count=1` 全绿、E2E 29/29 passed、distributed F1–F11 本地 64.7s / 远程 Linux 49.7s ALL PASS、F12 真实 Claude PASS。Stage 4 已知边界（TLS/部署硬化、远程 tmp 跨机、跨机真实模型/F6–F8、SQLite 单 runner 偶发 08-autogit 锁、F12 仅 Claude、review 未重写、角色/项目指引待落地）随验收接受，由 Stage 5 自举/发布处理（不视为已修复）。**Stage 4 关闭；Stage 5 进行中（2026-12-17 启动）**。见 [Stage 4 验收记录](docs/stage4/acceptance.md)、[Stage 5 README](docs/stage5/README.md) §0.0。
- 2026-12-16：**Stage 4 重构主体落地并完成自动化验证（M7 + CR-004 + 前端还原；E2E 29/29 通过；2026-12-17 验收通过）**：`web/` 整体换成 Stage 1 原型 IA/视觉（17 条路由、8 步 onboarding 06 必选 secretary、秘书 tab/boss room、全局 Meetings/会议房、Settings 11 节含 Secretary、Projects/Requirements/Knowledge/Board、Search/Cmd+K、SitePanel、@/skill composer、cards-as-messages；保留技能仓库/LeaderConfig 全字段/team/nodes/projects/knowledge/board/acceptance 真实能力；旧页面/旧壳/todos web 代码删除；图片 token 富文本/知识全文搜索后置）。后端 schema v7 单 append-only（删 todos/boss_memories/subscriptions，加 agent_sites/meeting_participants、重建 meetings、audit 3 列、boss/secretary partial unique、9 skill seed）；CR-004 卡片即消息（消息派生 card 投影、多未决卡、`pending_cards`；todos domain/表/API/SSE/tool/one-pending 全删）；M7 主体：五类 room kind、每 leader 共享 office（多 niuma，boss/secretary 不可见）、`/secretary` GET/POST（不自动启动，默认 Old Humpy/`secretary-duty`，boss room，回填既有房）、`/sites`、`/agents` restart/reset-session/delete（secretary 不可删）、`/meetings*` list/detail/create/confirm/close（状态机/幂等/回位/无纪要闸门）、MCP 65 工具（+knowledge_* 6、agent_* 7、settings_* 2、meeting_confirm/create；删 memory 4）、知识自由目录 `knowledge/agents/`、`knowledge/boss/`、白板新路径 `projects/<pid>/requirements/<rid>/board/<pageId>.md`、onboarding/settings 门禁（缺 secretary→409 `SECRETARY_REQUIRED`，`/meta` needsSecretary/onboardingCompleted）、path 变更（agent token `agents/<id>.json`、tmp `<hubData>/tmp/<id>/.agent-groups/tmp`、local node 数据目录 `<hubDataDir>-node`）。**验证结果（2026-12-16）**：`make check` 绿；`go test ./... -count=1` 全绿；`gofmt`/`go vet` 干净；`go build ./...` 通过；`make build` 可用；`tokens.css` 与原型 diff 为空、`pnpm audit:spacing` 通过；**E2E 全量 29/29 passed**（23 spec 文件 / 29 tests，1.2m，exit 0；`make build` 后单 runner `E2E_HUB_PORT=45995 E2E_WEB_PORT=5273 npx playwright test`，qa-e2e-2 最终）：旧 21 条已按新 IA/契约重写/扩展为 29 条，覆盖 8 步 onboarding + 06 必选 secretary、Leader 房/审批/验收、meeting request→confirm 自动跳→多 leader/site→close 回位、Secretary tab/boss room/site/SitePanel、@Secretary 冷召回+/skill、Settings Secretary、autogit/restart/embedded/migration v1→v8/team/office/OBS/ADMIN/skills/names/project/prompts/nodes；**`test/distributed` F1–F4 ALL PASS**（当时范围；共享 office 适配后连续 4 次 ALL PASS，含同 roomId、boss 403、先 room_read 追平再 room_say、一次广播两 niuma 回复、二次发言回归；后续 M6 收口扩展为 F1–F11 本地/远程 ALL PASS，见下条）。本轮修复（简述）：fake 回声风暴、boss 被当 agent 投递、boss/secretary site 标签、fake whoami 1KB spill、09 跨 worker 重启、16-skills 加载时序、共享 office 多 niuma 等。非阻塞观察：并发两个 E2E runner 时 SQLite 偶发 busy（建议单 runner）；MCP 1KB 截断需读 tmp；Cmd+K 知识全文、图片/富文本 token 后置（hub 重启旧 idle agent 由 F8 replay 唤醒的缺口已随 M6.6 收口补齐）。**M7 主体已落、E2E 通过；M6 于同日收口（见下条）；均于 2026-12-17 随 Stage 4 验收通过（见 2026-12-17 条）**。
- 2026-12-16：**M6 收口完成（M6.3b–M6.7；实现+验证完成；2026-12-17 验收通过）**：`247d5f7`（M6.3b 清理：Hub 无 workspace/repo/worktree 与执行期 `dshDefaults`、project `repoUrl` 元数据；M6.4 idle sleep/wake + `processState/sessionState/nodeStatus/nodeName` + snapshot/hello；M6.5 **schema v8** `deliveries.seq`/`UNIQUE(agent_id, seq)` + Node `state.json` `lastAppliedSeq/lastAppliedMode` + 离线 pending/replay/ack 丢失/Hub 重启/site cancel；M6.6 startup/hello/snapshot reconcile、ownership fence、`RevokeNode` 收尾与审计）、`6652b3b`（E2E schema v8 适配，**29/29 passed**）、`7cbb203`（`docs/guide/distributed-node.md` 部署/TLS/systemd/launchd 文档 + `M6-completion-plan.md`）、`1d4f9e8`（final harness + evidence：**本地 F1–F11 ALL PASS 64.7s、远程 Linux OpenCloudOS F1–F11 ALL PASS 49.7s（`--strict`）**，**F12 本机真实 Claude Code sleep→wake 同 session 并召回 marker PASS**）。最终门禁：`make check` 绿、`go test ./... -count=1` 全绿、`gofmt`/`go vet`/`go build ./...` 通过；已知限制：F12 仅 Claude（Codex/DSH/Pi 未跑，Pi 外部阻塞）、远程验收为同机单 runner + fake runtime（非跨机 Hub↔Node、未跑远程真实 claude）、ack 丢失短路由 Go fake-WS 覆盖、远程 tmp 跨机传输与真实证书/安装器/token 轮换留 Stage 5、并发 E2E 建议单 runner、`cancel` 帧 harness 未单独断言、旧 `/tmp/ag-s4` 未动。**M6 + M7 于 2026-12-17 随 Stage 4 验收通过（见 2026-12-17 条）**。详见 [M6](docs/stage4/M6-distributed-execution.md)、[evidence](docs/stage4/evidence/README.md)。
- 2026-12-16：**Stage 1–3 验收关闭；启动「Stage 4 重构」**：boss 确认 Stage 1 CR-003 原型无疑问、Stage 2/3 无待拍板项；Stage 1–3 关闭（Stage 2 关闭条件 = ADR-0012 经 boss 确认 + Stage 3 CR-003 增量评审通过，已满足）。启动 Stage 4 重构：以 Stage 1 原型为前端还原基准，后端 M7 SECRETARY + CR-004（todos/相关清理）一并重构；旧数据不保留（均测试数据），不迁移/不转换；M7 在 M6 后实施。
- 2026-12-16：**M6.3 第一片（Agent 放置与执行）落地**：Hub 去掉 `runtime.Manager`（`nodeBroker` 经 WSS 下发 start/deliver/stop/cancel）；placement API（`nodeId`、默认本地/leader node、启动校验/锁定）；Node `Executor` + `runtime.Manager`；协议 v1、4 MiB read limit、`AG_E2E_FAKE_RUNTIME` 的 `fake` 能力；`test/distributed` F1–F4 通过，E2E 21/21（Stage4 重构前基线；重构后 29/29）、`make check` 绿。后续收口：UI 节点选择器、M6.3b 清理、M6.4–M6.7 均已完成（见 M6 收口条）。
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
docs/stage4/          Stage 4 按里程碑重建（已验收关闭，2026-12-17；含 M6 + M7 + Stage 4 重构）
docs/stage5/          Stage 5 v1 发布与持续交付（进行中，2026-12-17 启动）
docs/changes/         跨 stage 变更请求（CR-001–004）
```

## 历史

- Stage 0 结论：`mvp/docs/mvp-final/`
- Stage 1 验收：`docs/stage1/acceptance.md`
- Stage 2 计划：`docs/stage2/plan.md`
- Stage 4 验收：`docs/stage4/acceptance.md`
