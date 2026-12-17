> 2026-12-16：**Stage 1 已验收关闭**（CR-003 验收范围通过）；本目录版本 **v1.17**。
> 2026-12-15 CR-004：卡片即消息、todos domain/表删除（方向已定；后端清理已随 2026-12-16 Stage 4 重构实现，E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过）。
> 2026-12-15 CR-003：SECRETARY（全局秘书）纳入 v1（M7）；本目录因 CR-003 重新打开（2026-12-16 验收关闭）。
> 2026-12-15 CR-002：容器/镜像/exec 能力移出 v1，转 Stage Extra；本目录不再要求该能力。

# Agent Groups 产品定义（v1.17）

- 状态：**v1.17（CR-004 卡片即消息；CR-003 Secretary）——已验收关闭（2026-12-16）**；v1.15 基线：异地部署 / 多执行节点、容器能力已移出 v1、agent id=slug + 展示名、Skills v2 已实现
- 日期：2026-12-15
- 说明：本目录只描述**产品行为**（形态、交互、体验、文案、状态），不写版本范围、里程碑与技术实现。
  - 版本范围 / 推进节奏：见 [`ROADMAP.md`](../../ROADMAP.md)（v1 收口顺序：M6 分布式执行 → **M7 SECRETARY** → Stage 5；CR-004 后端清理已随 Stage 4 重构实现，E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过）
  - 变更：见 [`../changes/CR-004-cards-as-messages.md`](../changes/CR-004-cards-as-messages.md)、[`../changes/CR-003-secretary-role.md`](../changes/CR-003-secretary-role.md)
  - MVP 结论与资产：见 [`mvp/docs/mvp-final/`](../../mvp/docs/mvp-final/README.md)

## 文档索引

| 文档 | 内容 |
|---|---|
| [00-product-vision.md](00-product-vision.md) | 产品愿景、原则、不是什么 |
| [01-users-and-jobs.md](01-users-and-jobs.md) | 用户、场景、注意力/未决卡工作方式 |
| [02-product-form.md](02-product-form.md) | 开源自托管、单二进制、多端、部署形态 |
| [03-install-and-runtime.md](03-install-and-runtime.md) | 安装、启动、agent runtime 接入、8 步引导 |
| [04-access-and-token.md](04-access-and-token.md) | token 访问、复制/刷新、安全边界、secretary 身份 |
| [05-information-architecture.md](05-information-architecture.md) | 一级导航、Leader 页（秘书 tab + leader 列表 + 房间）、会议页、页面地图 |
| [06-core-flows.md](06-core-flows.md) | 引导、需求、会议、审批、验收、site 与恢复 |
| [07-components-and-states.md](07-components-and-states.md) | 共享组件、状态矩阵、空/载入/错误、确认与撤销 |
| [08-content-and-copy.md](08-content-and-copy.md) | 文案规范、leader/secretary 汇报格式、错误话术 |
| [09-agent-behavior.md](09-agent-behavior.md) | secretary / leader / niuma 的产品行为约束 |
| [10-metrics-and-acceptance.md](10-metrics-and-acceptance.md) | 产品指标与流程验收 |
| [11-open-questions.md](11-open-questions.md) | 产品决策与剩余待定（含 CR-003 决策） |
| [12-changelog.md](12-changelog.md) | 版本与决策记录 |
| [13-prototype.md](13-prototype.md) | 可点击原型说明与入口（canonical 在 ui-design/prototype-vue；CR-003 版已更新） |
| [15-ui-interaction-spec.md](15-ui-interaction-spec.md) | UI/交互规范、状态矩阵、响应式、可访问性、**§15 交互要求汇总（CR-003）** |
| [16-object-model-and-lifecycle.md](16-object-model-and-lifecycle.md) | 对象模型与生命周期（含 room kind、meeting、site、知识目录） |
| [17-agent-configuration.md](17-agent-configuration.md) | Agent 配置完整化：提示词/Skills/权限/继承/审计（含 role_secretary / SECRETARY） |
| [18-system-capabilities.md](18-system-capabilities.md) | 系统能力：安装/数据/备份恢复/日志诊断/安全 |
| [19-i18n-accessibility-notifications.md](19-i18n-accessibility-notifications.md) | 国际化/可访问性/未读与通知/PWA |
| [20-validation-plan.md](20-validation-plan.md) | 产品级验证计划（含 CR-003 验证项） |
| [21-open-decisions.md](21-open-decisions.md) | 待定决策清单（含 CR-003 已关闭项与剩余待定） |
| [22-skills-and-prompt-requirements.md](22-skills-and-prompt-requirements.md) | Skills/提示词需求方案（含 `secretary-duty`、`role_secretary`） |
| [25-distributed-execution.md](25-distributed-execution.md) | 异地部署与多执行节点（Node/放置/休眠/边界） |
| [26-secretary-role.md](26-secretary-role.md) | **SECRETARY 全局秘书**：定位、能力/权限/审计、生命周期、onboarding、Settings、skills、知识、UI 入口 |
| [27-site-and-rooms.md](27-site-and-rooms.md) | **Site 与房间模型**：5 种 room kind、site 切换、强制召回、会议出入场、成员矩阵、不变量 |
| [28-agent-naming.md](28-agent-naming.md) | **Agent 命名**：形容词+人名生成器、词库、secretary 默认 `Old Humpy`、id/name 规则 |
| [screens/access.md](screens/access.md) | 访问页（token gate） |
| [screens/onboarding.md](screens/onboarding.md) | 首次进入与引导（8 步：01–04 介绍、05 节点、06 创建秘书必选、07 首个 leader 可选、08 首个项目可选） |
| [screens/leaders.md](screens/leaders.md) | Leader 页（秘书 tab + leader 列表 + 房间） |
| [screens/secretary.md](screens/secretary.md) | **秘书 tab / boss room / site 展示规范（CR-003，本轮新建）** |
| [screens/create-leader.md](screens/create-leader.md) | 创建 leader 的配置项 |
| [screens/leader-config.md](screens/leader-config.md) | Leader 配置：提示词 / skills / 工具与权限 |
| [screens/meetings.md](screens/meetings.md) | **全局会议列表 / meeting request / confirm / 多 leader 流程（CR-003，本轮新建）** |
| [screens/meeting-room.md](screens/meeting-room.md) | 会议房间（全局 `#/meetings/<meetingId>`，讨论 + 关联需求白板） |
| [screens/acceptance-room.md](screens/acceptance-room.md) | 验收房间 |
| [screens/approval-card.md](screens/approval-card.md) | Leader 房间里的审批卡片 |
| [screens/whiteboard.md](screens/whiteboard.md) | 需求决议白板（多页 / 所有会议共用 / 块 + markdown + mermaid） |
| [screens/search.md](screens/search.md) | 全局搜索 |
| [screens/team.md](screens/team.md) | 团队 / niuma 管理 |
| [screens/project-requirement.md](screens/project-requirement.md) | 项目/需求页 |
| [screens/settings.md](screens/settings.md) | 设置页（含 **Settings → Secretary**） |
| [screens/nodes.md](screens/nodes.md) | 执行节点管理 |
| [ui-design/prototype-vue/](ui-design/prototype-vue/) | canonical 原型（Vue 3.5 + TS + Vite，与 web 同栈；含 8 步引导 / 秘书 / 全局会议 / site） |
| [ui-design/ui-framework.md](ui-design/ui-framework.md) | Layer 1 通用 UI 设计框架 |
| [ui-design/visual-system.md](ui-design/visual-system.md) | Layer 2 项目视觉系统 |
| [ui-design/theme-tokens.json](ui-design/theme-tokens.json) | 项目主题 token（机器可读） |
| [review/vue-prototype-acceptance.md](review/vue-prototype-acceptance.md) | 历史（CR-003 前）Vue 原型验收记录，已过时；当前见 13 / prototype README |
| [ui-design/spacing-system.md](ui-design/spacing-system.md) | 间距/布局 token、CSS 分层、组件间距表 |

## 当前完成度

- 产品形态、访问方式、安装/runtime、信息架构、核心流程已成型；
- **角色**：boss / secretary / leader / niuma；SECRETARY 全局唯一、onboarding 第 06 步必选创建、Settings → Secretary 配置（[26](26-secretary-role.md)）；
- **房间与 site**：boss room / leader room（Leader 房间）/ office room / meeting room / acceptance room；site 切换、强制召回、会议自动入场与回退、成员边界（[27](27-site-and-rooms.md)）；
- **会议**：全局「会议」导航与会议列表；多 leader；leader 只能 request，boss 确认后建会并自动跳转；只有 boss / secretary 可 close；纪要为 workflow 期望；无一次性会议总结 LLM；
- **知识**：三层（agent 个人 / boss 偏好 / 项目知识）纯 markdown 自由目录；无 `boss_memories` 等 DB 记忆表；
- 页面规格：访问、首次引导（8 步）、Leader（秘书 tab + leader 列表 + 房间）、全局会议列表 / 会议房间、验收房间、审批卡片、项目、设置（含 Secretary / 执行节点）；
- 首次引导含品牌露出 + 4 步基础教育 + 05 接入节点 + **06 必选创建秘书** + 07 可选 leader + 08 可选项目；
- 创建 leader 支持 runtime/模型/专属 prompt/权限等配置；Leader 配置：提示词/Skills/团队/工具权限；
- niuma 团队管理、设置页 Agents 列表/状态/目录、数据/版本管理等系统设置；
- 需求决议白板：多页、所有会议共用、当前最新决议（仅当会议关联需求时显示），含技术调研/验证引用；
- 项目页需求/知识库可点击进入详情；Vue 原型已有需求详情路由、知识库文件阅读、需求白板；
- 异地部署：Hub 远程控制面 + 每台执行机器 `ag-node`；leader / secretary 选 Node，niuma 默认 leader Node；所有 agent 只经 Hub 交互；代码来源不属于 AG；
- 可点击原型：`docs/stage1/ui-design/prototype-vue/`（Vue 3.5 + TS + Vite，与 web 同栈，组件 / 样式 / tokens 可复制）；已更新 CR-003 交互（8 步引导 / 秘书 tab / boss room / 全局会议 / site 在场面板 / Settings → Secretary）；
- 产品决策与剩余待定记录在 11 / 21。
