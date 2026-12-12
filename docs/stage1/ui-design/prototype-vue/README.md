# Agent Groups 原型（Vue 3.6 Vapor + TS + Vite）

- 状态：新原型骨架，替代直接手写单文件 HTML 的迭代方式
- 技术：Vue 3.6.0-rc.17 Vapor、TypeScript、Vite 7
- 目的：用框架结构化表达信息架构，不再靠多层 `if` 和临时状态

## 运行

```bash
cd docs/stage1/ui-design/prototype-vue
npm install
npm run dev
```

默认 `http://127.0.0.1:5174/`。

## 路由

```
#/leaders
#/leaders/:leaderId/direct
#/leaders/:leaderId/meeting/board
#/leaders/:leaderId/meeting/chat
#/leaders/:leaderId/acceptance
#/leaders/:leaderId/config
#/projects
#/projects/:projectId
#/projects/:projectId/settings
#/settings/:section
```

## 信息架构

```
AppShell
├─ GlobalNav（Leader / 项目 / 设置）
└─ Page
   ├─ LeaderPage
   │  ├─ LeaderIndex
   │  └─ LeaderWorkspace
   │     ├─ RoomTabs（直聊 / 会议 / 验收）
   │     ├─ DirectRoom（审批/知会是消息卡）
   │     ├─ MeetingRoom → BoardWorkspace（白板在会议内容里）
   │     ├─ AcceptanceRoom
   │     └─ LeaderConfig（替换聊天窗口）
   ├─ ProjectPage
   │  ├─ ProjectList
   │  └─ ProjectWorkspace / ProjectSettings
   └─ SettingsPage（左侧目录 + 右侧内容）
```

核心约束：

- 进入会议只替换 Leader workspace 的 room 内容，不替换 Leader 页/leader 列表；
- 白板是会议内容，不是 App 级页面；
- Leader 配置、项目设置是父级下的子页面；
- 配置/设置统一「左侧目录 + 右侧内容」；
- 没有全局通知按钮、通知中心、免打扰、诊断模块；
- 移动端底部只保留 APP 全局 tabbar（Leader/项目/设置）；白板/讨论是会议内容顶部的小切换，不再叠第二层底部导航。

## 当前覆盖

- App shell / 左侧导航 / 顶栏（无通知按钮）；
- Leader 列表、选中收起、返回；
- 直聊消息、审批卡、知会卡；
- 会议内容：多页白板、页切换、桌面讨论、手机白板/讨论 tab；
- Leader 配置：左侧目录 + 表单/提示词/Skills（从统一仓库选择，已选集合按 leader 独立）/工具/团队（创建/配置 niuma、skills 热更）；
- 项目页：需求、任务只读、项目设置子页；
- 设置页：访问 / 运行时 / Agents / **Skills 仓库（列表+搜索+详情编辑）** / 外观 / 数据 / 关于。

## 非目标

- 不是最终工程代码；
- 暂不接真实 API、agent、SSE；
- 视觉细节会继续从 `visual-system.md` 迁移。
