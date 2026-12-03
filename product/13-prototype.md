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
- 旧 HTML 文件可直接双击打开；Vue 原型需要 dev server 或 build。

## 核心结构

- 一级导航：Leader / 项目 / 设置；
- Leader 页：桌面列表 + 房间（点击只选中，focus 右侧才展开）；mobile 列表 → 房间详情；
- 房间：直聊 / 会议 / 验收，本质都是聊天室；
- 验收卡是聊天流中的 leader 消息；会议上下文为白板；
- Composer 支持图片附件、@成员/白板节点 token、thread；
- 审批是直聊里的卡片；
- 白板是**需求级**对象：所有会议共享、多页（范围/方案/风险/待讨论）、当前最新决议；会议结束不锁定。

## 覆盖范围

| 页面/流程 | 原型里可做什么 |
|---|---|
| 访问 gate | 输入 token 进入；URL token 模拟 |
| 首次引导 | 品牌欢迎、leader/房间/注意力教育、runtime 检测、创建项目/leader |
| Leader 列表 | 会议/验收待办；审批/知会作为消息；切换 leader |
| 直聊房间 | 聊天、模拟回复、结论卡片、审批卡、图片附件、thread、@成员/白板节点 token |
| 会议房间 | 会议 = 需求白板；页切换、块渲染、节点拖拽排序/复制引用；讨论聊天 |
| 验收房间 | 验收卡作为聊天消息、验证步骤、证据、通过/打回、追问/thread |
| 项目 | 项目切换（页内）、需求 tree/卡片、需求详情（任务含 MR/分支/说明）、需求白板、知识库文件树/阅读、创建/设置项目 |
| 创建 leader | runtime / 模型 / 角色模板 / 默认项目 / 下属数 / 权限等配置 |
| Leader 配置 | 基础 / 提示词 / Skills / 工具与权限 / 团队（niuma） |
| 搜索 | ⌘K / 顶部搜索，覆盖 leader、项目、需求、知识库 |
| 系统设置 | 访问/runtime/Agents 列表/外观/原型/数据目录/git 版本管理/关于 |
| 需求决议白板 | 多页切换、块渲染、左侧 gutter 整行拖拽排序、复制节点引用、会议讨论 @ 白板节点 |
| 手机 | 同一套功能，底部 tab + 单列 |

## 截图

以下截图来自旧 HTML 视觉稿，保留作视觉参考；当前 Vue 原型以实际页面为准。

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
