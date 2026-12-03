# Agent Groups 产品定义（v2.1）

- 状态：v3.0，需求决议白板 + 主原型整合；视觉规范沿用
- 日期：2026-11-27
- 说明：本目录只描述**产品行为**（形态、交互、体验、文案、状态），不写版本范围、里程碑与技术实现。
  - 版本范围/推进节奏：见 [`docs/roadmap-v2.md`](../docs/roadmap-v2.md)
  - MVP 结论与资产：见 [`docs/mvp-final/`](../docs/mvp-final/README.md)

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
| [14-ui-style.md](14-ui-style.md) | UI 风格定义与候选 |
| [15-ui-interaction-spec.md](15-ui-interaction-spec.md) | UI/交互规范、状态矩阵、响应式、可访问性 |
| [16-object-model-and-lifecycle.md](16-object-model-and-lifecycle.md) | 对象模型与生命周期 |
| [17-agent-configuration.md](17-agent-configuration.md) | Agent 配置完整化：提示词/Skills/权限/继承/审计 |
| [18-system-capabilities.md](18-system-capabilities.md) | 系统能力：安装/数据/备份恢复/日志诊断/安全 |
| [19-i18n-accessibility-notifications.md](19-i18n-accessibility-notifications.md) | 国际化/可访问性/通知/PWA |
| [20-validation-plan.md](20-validation-plan.md) | 产品级验证计划 |
| [21-open-decisions.md](21-open-decisions.md) | 待定决策清单（A–F，含推荐值） |
| [07-components-and-states.md](07-components-and-states.md) | 状态矩阵、空/载入/错误、确认与撤销 |
| [08-content-and-copy.md](08-content-and-copy.md) | 文案规范、leader 汇报格式、错误话术 |
| [09-agent-behavior.md](09-agent-behavior.md) | leader/niuma 的产品行为约束 |
| [10-metrics-and-acceptance.md](10-metrics-and-acceptance.md) | 产品指标与流程验收 |
| [11-open-questions.md](11-open-questions.md) | 产品决策与剩余待定 |
| [12-changelog.md](12-changelog.md) | 版本与决策记录 |
| [13-prototype.md](13-prototype.md) | 可点击原型说明与入口（canonical 在 ui-design/prototype-vue） |
| [prototype/](prototype/) | 历史功能原型（旧视觉） |
| [../ui-design/prototype/](../ui-design/prototype/index.html) | 旧单文件 HTML 原型（视觉/fidelity 参考） |
| [../ui-design/prototype-vue/](../ui-design/prototype-vue/) | 当前 canonical Vue 原型（Desktop/Mobile Shell 拆分） |
| [../ui-design/ui-framework.md](../ui-design/ui-framework.md) | Layer 1 通用 UI 设计框架 |
| [../ui-design/visual-system.md](../ui-design/visual-system.md) | Layer 2 项目视觉系统 |
| [../ui-design/theme-tokens.json](../ui-design/theme-tokens.json) | 项目主题 token（机器可读） |
| [../ui-design/prototype-coverage.md](../ui-design/prototype-coverage.md) | 原型覆盖清单 / 未做项 |
| [review/product-gap-review.md](review/product-gap-review.md) | 产品完备性 review（当前缺口清单） |
| [review/doc-review-v3.md](review/doc-review-v3.md) | v3.0 文档一致性 review（已修/未修） |
| [review/ia-review-v1.md](review/ia-review-v1.md) | 信息架构 review：会议/白板/配置层级问题与目标模型 |
| [review/html-fidelity-checklist.md](review/html-fidelity-checklist.md) | Vue 原型对原 HTML 的还原验收清单 |
| [review/vue-prototype-acceptance.md](review/vue-prototype-acceptance.md) | Vue 原型验收说明：路由/双端/组件/状态 |
| [ui-design/spacing-system.md](ui-design/spacing-system.md) | 间距/布局 token、CSS 分层、组件间距表与视觉回归 |
| [review/vue-prototype-acceptance.md](review/vue-prototype-acceptance.md) | Vue 原型验收入口 |

## v1.6 完成度


- 产品形态、访问方式、安装/runtime、信息架构、核心流程已成型；
- 页面规格：访问、首次引导、Leader、会议房间、验收房间、审批卡片、项目、设置；
- 首次引导含品牌露出 + 4 步基础教育 + runtime/项目/leader 初始化；
- 创建 leader 支持 runtime/模型/角色模板/权限等配置；
- Leader 配置：提示词/Skills/团队/工具权限；
- 全局搜索、niuma 团队管理、设置页 Agents 列表/状态/目录、数据/版本管理等系统设置；
- 需求决议白板：多页、所有会议共用、当前最新决议，含技术调研/验证引用。
- Leader 配置页覆盖提示词分层、skills、工具与权限；
- 项目页需求/知识库可点击进入详情；Vue 原型已有需求详情路由、知识库文件阅读、需求白板；
- 可点击原型：`product/ui-design/prototype-vue/`（Vue 3.6 Vapor；旧单文件 HTML 原型保留为视觉参考）；
- 产品决策与剩余待定记录在 11；UI 风格候选在 14。
