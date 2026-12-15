> 2026-12-15 CR-002：容器/镜像/exec 能力移出 v1，转 Stage Extra；本目录不再要求该能力。

# Agent Groups 产品定义（v1.15）

- 状态：v1.15，异地部署/多执行节点（2026-12-14，待验收）；容器能力已移出 v1；agent id=slug + 展示名；Skills v2 已实现
- 日期：2026-12-12
- 说明：本目录只描述**产品行为**（形态、交互、体验、文案、状态），不写版本范围、里程碑与技术实现。
  - 版本范围/推进节奏：见 [`ROADMAP.md`](../../ROADMAP.md)
  - MVP 结论与资产：见 [`mvp/docs/mvp-final/`](../../mvp/docs/mvp-final/README.md)

## 文档索引

| 文档 | 内容 |
|---|---|
| [00-product-vision.md](00-product-vision.md) | 产品愿景、原则、不是什么 |
| [01-users-and-jobs.md](01-users-and-jobs.md) | 用户、场景、待办型工作方式 |
| [02-product-form.md](02-product-form.md) | 开源自托管、单二进制、多端、部署形态 |
| [03-install-and-runtime.md](03-install-and-runtime.md) | 安装、启动、agent runtime 接入 |
| [04-access-and-token.md](04-access-and-token.md) | token 访问、复制/刷新、安全边界 |
| [05-information-architecture.md](05-information-architecture.md) | Leader 页、导航、页面地图 |
| [06-core-flows.md](06-core-flows.md) | 需求、会议、审批、验收、异常恢复 |
| [screens/access.md](screens/access.md) | 访问页（token gate） |
| [screens/onboarding.md](screens/onboarding.md) | 首次进入与引导（品牌 + 教育 + 初始化） |
| [screens/leaders.md](screens/leaders.md) | Leader 页（leader 列表 + 房间） |
| [screens/create-leader.md](screens/create-leader.md) | 创建 leader 的配置项 |
| [screens/leader-config.md](screens/leader-config.md) | Leader 配置：提示词 / skills / 工具与权限 |
| [screens/meeting-room.md](screens/meeting-room.md) | 会议房间 |
| [screens/acceptance-room.md](screens/acceptance-room.md) | 验收房间 |
| [screens/approval-card.md](screens/approval-card.md) | 直聊里的审批卡片 |
| [screens/whiteboard.md](screens/whiteboard.md) | 需求决议白板（多页 / 所有会议共用 / 块 + markdown + mermaid） |
| [screens/search.md](screens/search.md) | 全局搜索 |
| [screens/team.md](screens/team.md) | 团队 / niuma 管理 |
| [screens/project-requirement.md](screens/project-requirement.md) | 项目/需求页 |
| [screens/settings.md](screens/settings.md) | 设置页 |
| [screens/nodes.md](screens/nodes.md) | 执行节点管理 |
| [25-distributed-execution.md](25-distributed-execution.md) | 异地部署与多执行节点（Node/放置/休眠/边界） |
| [15-ui-interaction-spec.md](15-ui-interaction-spec.md) | UI/交互规范、状态矩阵、响应式、可访问性 |
| [16-object-model-and-lifecycle.md](16-object-model-and-lifecycle.md) | 对象模型与生命周期 |
| [17-agent-configuration.md](17-agent-configuration.md) | Agent 配置完整化：提示词/Skills/权限/继承/审计 |
| [18-system-capabilities.md](18-system-capabilities.md) | 系统能力：安装/数据/备份恢复/日志诊断/安全 |
| [19-i18n-accessibility-notifications.md](19-i18n-accessibility-notifications.md) | 国际化/可访问性/通知/PWA |
| [20-validation-plan.md](20-validation-plan.md) | 产品级验证计划 |
| [21-open-decisions.md](21-open-decisions.md) | 待定决策清单（A–F，含推荐值） |
| [22-skills-and-prompt-requirements.md](22-skills-and-prompt-requirements.md) | Skills/提示词需求方案（已确认并实现；剩余 B2/B3 等非阻塞项见 §5） |
| [07-components-and-states.md](07-components-and-states.md) | 状态矩阵、空/载入/错误、确认与撤销 |
| [08-content-and-copy.md](08-content-and-copy.md) | 文案规范、leader 汇报格式、错误话术 |
| [09-agent-behavior.md](09-agent-behavior.md) | leader/niuma 的产品行为约束 |
| [10-metrics-and-acceptance.md](10-metrics-and-acceptance.md) | 产品指标与流程验收 |
| [11-open-questions.md](11-open-questions.md) | 产品决策与剩余待定 |
| [12-changelog.md](12-changelog.md) | 版本与决策记录 |
| [13-prototype.md](13-prototype.md) | 可点击原型说明与入口（canonical 在 ui-design/prototype-vue） |
| [ui-design/prototype-vue/](ui-design/prototype-vue/) | canonical Vue 原型（Desktop/Mobile Shell 拆分） |
| [ui-design/ui-framework.md](ui-design/ui-framework.md) | Layer 1 通用 UI 设计框架 |
| [ui-design/visual-system.md](ui-design/visual-system.md) | Layer 2 项目视觉系统 |
| [ui-design/theme-tokens.json](ui-design/theme-tokens.json) | 项目主题 token（机器可读） |
| [review/vue-prototype-acceptance.md](review/vue-prototype-acceptance.md) | Vue 原型验收说明：路由/双端/组件/状态 |
| [ui-design/spacing-system.md](ui-design/spacing-system.md) | 间距/布局 token、CSS 分层、组件间距表 |

## 当前完成度


- 产品形态、访问方式、安装/runtime、信息架构、核心流程已成型；
- 页面规格：访问、首次引导、Leader、会议房间、验收房间、审批卡片、项目、设置；
- 首次引导含品牌露出 + 4 步基础教育 + runtime 检测 + 可跳过的首个 leader/项目；
- 创建 leader 支持 runtime/模型/专属 prompt/权限等配置；
- Leader 配置：提示词/Skills/团队/工具权限；
- niuma 团队管理、设置页 Agents 列表/状态/目录、数据/版本管理等系统设置；全局搜索仍是占位；
- 需求决议白板：多页、所有会议共用、当前最新决议，含技术调研/验证引用。
- Leader 配置页覆盖提示词分层、skills、工具与权限；
- 项目页需求/知识库可点击进入详情；Vue 原型已有需求详情路由、知识库文件阅读、需求白板；
- 异地部署：Hub 远程控制面 + 每台执行机器 `ag-node`；leader 选 Node，niuma 默认 leader Node；所有 agent 只经 Hub 交互；代码来源不属于 AG；
- 可点击原型：`docs/stage1/ui-design/prototype-vue/`（Vue 3.6 Vapor）；
- 产品决策与剩余待定记录在 11。
