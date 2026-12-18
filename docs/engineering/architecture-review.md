# Agent Groups 持续迭代架构评审

2026-12-18 · 评审基线 `main@251c1c3` · [整改任务与验收计划](improvement-plan.md) · [当前架构](../architecture.md)

> **2026-12-18 执行更新**：本文保留为架构评审初稿（基线 `251c1c3`）；实际交付状态以 [improvement-plan.md](improvement-plan.md) 顶部“执行状态”与 [self-bootstrap-case.md](self-bootstrap-case.md) §7 为准——W1/A1/G2/E1/N1/R1 与 SQLite/node-local 已合入 main；G1/G3 等待做；各基线 follow-ups 未关闭前不宣称完全达标。

## 项目负责人决策

保留单二进制、Go 模块化单体、Vue、SQLite、Hub 控制面、Node 执行面和每个 Agent 的常驻 Driver。先让一次不安全的改动能在合并前被发现，再用 Runtime 接入和验收业务验证模块边界。M14 自举优先使用低风险、可独立回退的任务。涉及投递、权限或会话恢复的重构须先有对应行为测试。

**当前最大风险是验证时机太晚，第二个风险是一次局部变化需要同时修改多个层。** 项目已有相当完整的系统验收资产，下一阶段应让开发者提交一次改动就能获得这些资产提供的反馈。

本次评审基于版本库源码、配置、历史提交与测试设计抽查。未建立 CodeGraph 索引，未穷举调用链。历史验收结果见 [路线记录](../../ROADMAP.md)，不能据此推算当前稳定性、覆盖率或运行耗时。本文记录架构判断和建议，不代表已实施或已经批准发布。

## 1. 用未来的变化检验现有架构

产品目标是让一个人通过浏览器管理跨 Runtime 的 AI 团队，同时保留自托管和单机安装的便利。系统的核心约束来自 [仓库约定](../../AGENTS.md) 和 [Runtime 标准](../runtime-integration-standard.md)。

| 未来的一次改动 | 希望触及的边界 | 现在的判断 | 验证任务 |
|---|---|---|---|
| 调整 Leader 汇报节奏 | Skill、Persona、Prompt | 已有分层，需保护协作指导与程序授权的边界 | A1–A2 |
| 增加能复用现有能力的 Runtime | Adapter、注册和契约用例 | 注册、探测、默认值和展示散落在多处 | R1–R4、W2 |
| 调整验收参与者规则 | 验收策略及其测试 | 工具入口同时处理角色、事务、成员、消息与审计 | A1–A2 |
| 调整房间在移动端的展示 | 布局和视图组件 | 已有 Store 与 Composable，缺少独立行为回归 | W1、W3 |
| Node 升级、断线、重放 | 协议、检查点与生命周期 | 有真实进程验收，关键故障窗口仍需明确保证范围 | N1–N3 |
| 多 Agent 同时提交改动 | 独立模块、确定的合并检查 | 共享修改点多，仓库工作流集中在发布时 | G1–G3、E1 |

保留 Room 和 Message 作为协作主线。卡片复用消息时间线，审批、会议和验收可以共享身份、权限与通知能力。单机和多机复用同一执行协议，有利于在临时环境复现线上行为。现阶段不引入微服务、外部消息队列、通用规则引擎或动态插件加载。只有出现可测量的独立扩容或隔离需求再评估。

## 2. 关键发现

### P0 · 回归测试与合并脱节

[Makefile](../../Makefile) 的 check 包含格式、vet、Go 测试及前端类型检查，e2e 另行构建并启动 Playwright。[发布工作流](../../.github/workflows/release.yml) 由版本标签或手动触发，执行 check 和构建。基线仓库里没有独立的 PR/main 回归工作流，发布步骤也未串联 Playwright 与 F1–F11。外部 CI 和远端分支保护未核实。

结果是开发者必须自行判断哪些昂贵测试应当运行。对并行开发，两个单独通过的改动合并后仍可能破坏同一业务流程。让 PR 检查快速失败，main 与发布候选对准确的提交执行全量回归。真实模型调用单独控制凭据和成本。不能把跳过的集成测试计入通过数。

### P0 · Runtime 接口已有，跨层配置仍然重复

历史提交 `82e3ea8` 引入 OpenCode 时改到了 Domain、App、探测、Manager、Supervisor、Prompt 和多个 UI 表单。当前仍可对照 [共享枚举](../../internal/domain/shared/types.go)、[探测集合](../../internal/runtime/detect.go)、[Manager](../../internal/runtime/manager.go)、[前端排序](../../web/src/api/meta.ts) 和 [引导页](../../web/src/components/Onboarding.vue)。接入历史用于衡量修改范围，常驻实现以之后的 [M10 收口记录](../stage5/m10-closeout.md) 为准。

建立纯数据描述表，管理 ID、展示名、顺序、默认配置和能力声明。Driver 工厂留在执行面，Hub 读取描述不应引入进程创建依赖。平台支持、节点安装、实例可用需要分别表达。节点未探测到、协议过旧和显式不支持要能区分。前端展示能力不能替代服务端授权。默认模型可以变更，已有用户选择必须保留。

### P0 · 验收流程适合作为模块化单体试点

[App 依赖集合](../../internal/app/app.go) 覆盖存储、Runtime、事件、知识、白板和 Git。[验收提交入口](../../internal/app/tools_work.go#L98) 同时做参数检查、角色和归属判断、房间成员组织、卡片写入、审计与提交后事件发布。当前已有 domain/work 与事务接口，可以沿现有边界演进。

| 约束 | 归属 | 示例 |
|---|---|---|
| 身份及安全隔离 | Hub 强制执行 | 令牌、成员可见性、节点撤销 |
| 产品不变量 | 领域策略与应用事务 | 仅授权人提交、需求通过验收关闭、卡片与审计一致 |
| 协作习惯 | Skill、Persona、Prompt | 汇报频率、材料组织、任务拆解 |

先抽取纯策略，再把事务编排移入有窄依赖的应用服务。MCP 保留输入输出映射、兼容错误码和提示。保持默认成员、权限、事件和事务语义。以能否脱离整个 App 测试规则评估收益。暂缓全量移动目录或拆分共享类型。

### P1 · Node 的故障语义需要可执行说明

[Broker](../../internal/app/node_broker.go) 通过 runtime.Port 屏蔽路由，[Executor](../../internal/node/executor.go) 同时处理 FIFO、ACK、休眠、检查点、路径安全和错误映射。应用测试可注入 Runtime，生产通过 Broker 路由，两个路径的差异需要真实多进程测试补足。

需要区分命令已接收、Runtime 已接收、检查点已持久化、Hub 已收到 ACK、模型已完成、外部工具已产生副作用。持久化 Seq 去重只覆盖部分窗口。特别是 Runtime 接收后、检查点前进程退出，不能由 ACK 去重推导出外部副作用恰好一次。先定义不确定结果如何暴露和恢复，再决定是否引入额外持久化。显式停止、自动休眠、断线、执行失败分别建模，保持单 Agent 单 Turn。

### P1 · 前端缺少快速验证行为的中间层

[引导页](../../web/src/components/Onboarding.vue) 约 1,670 行，包含两类角色配置和运行时默认值。[useLeaderRoom](../../web/src/composables/useLeaderRoom.ts) 同时依赖多个 Store。文件体积只用于筛选审查对象，主要问题在于业务行为难以单独验证。[web/package.json](../../web/package.json) 提供类型检查和构建，未提供独立的组件与状态测试入口。

先补 Store 和表单测试，随后复用 Runtime 配置组件、消息合并逻辑和卡片视图模型。桌面与移动端共享行为，布局可独立变化。暂不按文件行数考核拆分效果。

## 3. 测试框架能否支撑持续迭代

基线有 94 个 Git 跟踪的 Go 测试文件和 24 个 Playwright Spec 文件。文件数不代表用例数或覆盖率。

| 层次 | 值得保留的资产 | 下一步验证 |
|---|---|---|
| 领域与应用 | 角色、业务用例和存储事务测试 | 对拒绝路径验证无副作用，对成功路径验证提交后事件 |
| 数据升级 | [多版本迁移、快照、回滚](../../internal/infra/sqlite/migrations_test.go) 与 [旧数据 E2E](../../test/e2e/tests/11-migration-upgrade.spec.mjs) | 每次 schema 变更沿用旧数据读取、失败回滚、重复启动断言 |
| Driver | 各家 Fake CLI、恢复、隔离与 [真实集成入口](../../internal/runtime/driver_integration_test.go) | 共用五种实现的行为矩阵，真实环境逐项记录两轮结果 |
| Node | [Seq](../../internal/node/seq_test.go)、[生命周期](../../internal/node/lifecycle_test.go) | 增加崩溃窗口和跨版本协议用例 |
| 浏览器 | [真实 Hub、临时目录](../../test/e2e/global-setup.mjs) 与 [单独运行辅助逻辑](../../test/e2e/helpers.mjs) | 当前共享 Hub、单 Worker，先隔离全局写入再提高并发 |
| 分布式 | [F1–F11、跨机 C1–C5](../../test/distributed/README.md) | 本机严格模式常态化，跨机验证单列 |
| Agent 表现 | [Frame 评测实验](../../test/eval/frame-v0/README.md) | 模型表现与确定性平台回归分开，遵循 M10 暂停深评决定 |

## 4. 何时扩大整改范围

完成一个可独立回退的试点后，比较前后修改文件分布、独立验证耗时、共享文件冲突和遗漏回归。若新增一个标准 Runtime 仍需改多个业务表单，或验收策略测试仍要启动完整 Hub，继续修正边界。若收益有限，停止批量迁移。持续更新[架构总览](../architecture.md)与运行标准，避免计划被误读为现状。
