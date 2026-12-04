# Agent Groups v2 路线图（落档）

- 状态：执行中 · 逐 stage 推进
- 建立：2026-11-27
- 原则：MVP 只产出认知，不产出产品；真实产品从产品定义重新开始；**一次只推进一个 stage，完成并经确认后再进入下一个**。

## 总览

| Stage | 名称 | 状态 | 出口条件 |
|---|---|---|---|
| 0 | MVP 收口 | ✅ 已完成（2026-11-27） | MVP 结论文档完成并冻结 |
| 1 | 产品定义 | ✅ 已完成（2026-12-04，boss 验收） | 产品文档 + 房间化原型 + 首次引导 + 搜索/通知/配置/系统能力 + 视觉规范 |
| 2 | 架构与选型 | ⏳ 进行中（MVP 历史归档 + ADR-0001..0010 初稿，待 spike） | 关键 ADR 有结论或 spike 结果 |
| 3 | 工程底座 | 未开始 | 新仓库/CI/日志/trace/metrics/安装骨架就绪 |
| 4 | 按里程碑重建 | 未开始 | 每个里程碑按验收标准通过 |
| 5 | 真实使用与发布 | 未开始 | 真实 boss 跑通一个项目，阻塞问题清零 |

## Stage 0：MVP 收口（已完成）

目标：只整理文档，形成 MVP 结论与 v2 输入；不修功能。

产出：

- [`mvp/docs/mvp-final/README.md`](../mvp/docs/mvp-final/README.md)
- [`mvp/docs/mvp-final/conclusions.md`](../mvp/docs/mvp-final/conclusions.md)
- [`mvp/docs/mvp-final/v2-inputs.md`](../mvp/docs/mvp-final/v2-inputs.md)
- [`mvp/docs/mvp-final/evidence.md`](../mvp/docs/mvp-final/evidence.md)

结论：MVP 验证了核心链路和角色模型；代码冻结，不作为 v2 基础。

## Stage 1：产品定义（已完成）

目标：先回答「真实产品是什么」，不碰技术选型。

需要产出：

1. 产品一页纸：用户、问题、形态、核心价值、非目标；
2. PRD 目录与首版范围：项目/需求/任务/房间/交付/验收/记忆/可观测；
3. 关键流程原型（低保真）：boss 建项目 → 提需求 → leader 交付 → 验收 → 关闭；
4. 成功指标：boss 干预次数、wall time、成本、返工率、崩溃次数；
5. 首发形态决策：本地桌面 / 本地服务 + 浏览器 / 云端；
6. 首发平台与用户：macOS 优先？只给自己还是小范围外部 boss。

当前状态（2026-12-04）：

- [x] 产品一页纸 / PRD 目录与首版范围；
- [x] 房间化可点击原型：Vue 3.6 Vapor，DesktopShell / MobileShell 已拆；
- [x] 首次引导、创建 leader/项目、房间、项目/需求/知识库、设置；
- [x] 视觉规范与 Vue 原型 visual-diff 基线（12 组对比）；
- [x] 原型交互冻结在 v1.6（不再继续加功能）；
- [x] 搜索已进原型：PC 居中 dialog / mobile 全屏页，Leader/项目/需求/知识库分组；
- [x] 通知已进原型：浏览器权限、设置页模拟新消息、点击通知进入 room；真实消息源接入留 Stage 4；
- [x] boss 已完成 Stage 1 验收确认（2026-12-04）。

出口条件：已满足。验收记录见 [`stage1-acceptance.md`](stage1-acceptance.md)。

## Stage 2：架构与选型（进行中）

目标：用 ADR + spike 决定技术方向，不先写产品功能。计划见 [`stage2-plan.md`](stage2-plan.md)。

ADR 候选：

- ADR-001 hub 运行时（Go / Rust / 其他）；
- ADR-002 agent runtime（继续 DSH / 其他）；
- ADR-003 hub ↔ agent 协议（stdio / Unix socket / JSON-RPC）；
- ADR-004 存储（SQLite / 其他）；
- ADR-005 日志、trace、metrics 规范；
- ADR-006 桌面外壳（Tauri / 原生 / 浏览器）；
- ADR-007 安装、签名、升级；
- ADR-008 权限与安全模型；
- ADR-009 成本核算与控制；
- ADR-010 数据目录、备份与迁移。

出口条件：ADR-001/002/003/004/006/007 有明确结论或 spike 证据。

## Stage 3：工程底座

目标：先搭真实工程能力，再写业务功能。

- 新 git 仓库、分支/commit 规范；
- CI：lint / typecheck / test / build / release；
- 结构化日志、trace id、metrics、运行记录；
- DB migration、备份/恢复；
- 本地服务生命周期、端口/锁、崩溃恢复；
- 打包、签名、安装、自动更新骨架；
- 测试分层与真实流程回归框架。

出口条件：骨架可安装、可启动、可观测、可升级，空业务也能跑通 CI 与发布。

## Stage 4：按里程碑重建

原则：按产品需求重做，不搬 MVP 代码。

候选里程碑：

1. 基础编排：项目 / 需求 / 任务 / 房间 / 交付 / 验收；
2. 记忆：profile / boss memory / curator / 注入 / 去重；
3. 可观测与恢复：health / 日志 / 重试 / 崩溃恢复；
4. UI 与安装体验；
5. 真实项目 dogfooding。

每个里程碑定义验收标准，不通过不进入下一个。

## Stage 5：真实使用与发布

- 选一个真实项目，由真实 boss 使用；
- 只修阻塞问题，不扩功能；
- 稳定后再考虑外部 beta / 发布。

## 推进规则

1. 一个 stage 完成并确认后，才开始下一个；
2. 每个 stage 的产出必须落档到仓库；
3. 重要决策记录在 ADR 或本文件的决策日志；
4. MVP 代码不再改动，除结论性勘误；
5. 每个 stage 结束时更新本文件的进度表。

## 决策日志

| 编号 | 日期 | 决策 |
|---|---|---|
| D-001 | 2026-11-27 | MVP 只作为验证，不作为产品基础；代码冻结 |
| D-002 | 2026-11-27 | 真实产品另起仓库；MVP 目录作为历史证据 |
| D-003 | 2026-11-27 | Stage 0 完成；Stage 1 产品定义待启动 |
| D-004 | 2026-11-27 | 产品形态确定：MIT 开源、自托管、单二进制、macOS+Linux、Web 多端、token 访问、多 runtime（DSH/Codex/Claude Code/Pi） |
| D-005 | 2026-11-27 | Stage 1 v0.1 产品定义草稿完成，待 boss review |
| D-006 | 2026-11-27 | Stage 1 v1.0 产品定义 + 可点击原型完成，待 boss review |
| D-007 | 2026-11-27 | 修正为房间化 UI：Leader 页 = leader 列表 + 房间（直聊/会议/验收）；新增 UI 风格候选与交互规范 |
| D-008 | 2026-11-27 | 补齐首次进入引导（品牌 + 4 步教育 + runtime/项目/leader 初始化）；UI 风格拆为独立话题 |
| D-009 | 2026-11-27 | 创建 leader 配置扩展；项目需求/知识库可点击进入详情；移除顶部全局项目切换 |
| D-010 | 2026-11-28 | 视觉规范定稿；原型补齐搜索/通知/团队/更多配置/系统设置/附件，进入 v2.0 完备版 review |
| D-011 | 2026-12-03 | Vue 3.6 Vapor 原型成为 canonical；Desktop/Mobile shell 与页面拆分；交互冻结在 v1.6 |
| D-012 | 2026-12-04 | 产品文档按 Vue 原型同步；Stage 1 仍未完成，不进入 Stage 2；剩余项为 boss Stage 1 最终确认 |
| D-013 | 2026-12-04 | 搜索范围定为 leader/项目/需求/知识库文件；通知定为浏览器通知（任何房间新消息，不做通知中心）；搜索/通知原型已补，待 boss Stage 1 验收 |
| D-014 | 2026-12-04 | Stage 1 产品定义通过 boss 验收；原型 v1.6 冻结；进入 Stage 2 架构与选型，先做 ADR/spike，不写产品功能 |
