# 可点击原型（v3.0）

- 状态：可 review
- **canonical 主原型（新）**：[`../ui-design/prototype-vue/`](../ui-design/prototype-vue/)（Vue 3.6 Vapor + TS + Vite）
- HTML 版原型（视觉/交互参考）：[`../ui-design/prototype/index.html`](../ui-design/prototype/index.html)
- **白板设计源**：[`../ui-design/whiteboard/index.html`](../ui-design/whiteboard/index.html)
- 性质：纯前端 mock，无后端、无真实 agent；用于验证信息架构、房间交互、配置、白板、文案与视觉。
- 视觉：Layer 2 [`../ui-design/visual-system.md`](../ui-design/visual-system.md)；通用方法见 [`../ui-design/ui-framework.md`](../ui-design/ui-framework.md)。

## 如何打开

```bash
cd product/ui-design/prototype-vue
npm install
npm run dev
```

HTML 版仅作参考：`open product/ui-design/prototype/index.html`。

- 演示 token：`demo-token`（URL 可带 `?token=demo-token`）；
- 首次进入出现全屏引导，可跳过；
- 数据在内存里，刷新即重置；
- 不需要起服务；主原型与白板源在同一个目录层级，会议房间点「白板」会全屏嵌入白板源。

> 主原型现在是**真正的单文件**：会议页直接原生渲染需求决议白板，不再使用 iframe。白板独立源仍保留在 `whiteboard/index.html`，作为设计与交互参考。

## 核心结构

- 一级导航：Leader / 项目 / 设置；
- Leader 页：列表 + 房间；点击 leader 后列表收起，左上角「全部 leader」恢复；
- 房间：直聊 / 会议 / 验收，本质都是聊天室；
- 会议/验收不是表单页，房间上下文卡 + 聊天时间线；
- 审批是直聊里的卡片；
- 白板是**需求级**对象：所有会议共享、多页（范围/方案/风险/待讨论）、当前最新决议；会议结束不锁定。

## 覆盖范围

| 页面/流程 | 原型里可做什么 |
|---|---|
| 访问 gate | 输入 token 进入；URL token 模拟 |
| 首次引导 | 品牌欢迎、leader/房间/注意力教育、runtime 检测、创建项目/leader |
| Leader 列表 | 会议/验收待办；审批/知会作为消息；切换 leader |
| 直聊房间 | 聊天、模拟回复、结论卡片、审批卡、附件选择、文件消息预览 |
| 会议房间 | 议程、决定、结束/取消、聊天；打开需求白板 |
| 验收房间 | 摘要、验证步骤、证据预览、通过/打回、聊天 |
| 项目 | 项目切换（页内）、需求详情（含只读任务列表）、知识库文件页内阅读、创建/设置/归档项目 |
| 创建 leader | runtime / 模型 / 角色模板 / 默认项目 / 下属数 / 权限等配置 |
| Leader 配置 | 基础 / 提示词 / Skills / 工具与权限 / 团队（niuma） |
| 搜索 | ⌘K / 顶部搜索，覆盖 leader、项目、需求、知识库 |
| 系统设置 | 访问/runtime/Agents 列表/外观/原型/数据目录/git 版本管理/关于 |
| 需求决议白板 | 多页切换、真实 Mermaid、简单文本编辑、PC 居中悬浮讨论、手机白板/讨论 tab、自动同步演示 |
| 手机 | 同一套功能，底部 tab + 单列 |

## 截图

当前截图以 `product/ui-design/screenshots/`、`screenshots-v2/` 和 `product/ui-design/whiteboard/screenshots/` 为准。

### Leader · 会议房间

![Leader 会议](../ui-design/screenshots/07-leader-meeting.png)

### Leader · 验收房间

![Leader 验收](../ui-design/screenshots/08-leader-acceptance.png)

### 设置

![设置](../ui-design/screenshots/12-settings.png)

### 需求决议白板（主原型内嵌）

![白板整合](../ui-design/screenshots-v2/21-integrated-whiteboard.png)

### 白板多页 / PC 悬浮讨论

![白板多页](../ui-design/whiteboard/screenshots/12-pc-floating-chat.png)

### 手机端

![手机 Leader](../ui-design/screenshots/18-mobile-list.png)
