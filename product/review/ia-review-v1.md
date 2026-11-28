# 信息架构 review（v1）

- 日期：2026-11-28
- 对象：`product/ui-design/prototype/index.html`（当前 HTML 原型）
- 结论：不是单点 bug，是**页面层级和路由模型混用**；会议/白板/配置都在越级替换父级内容。

## 1. 当前层级

```
App shell（左侧全局导航）
└─ Leader 页
   ├─ leader 列表
   └─ leader workspace（右侧）
      ├─ room tabs：直聊 / 会议 / 验收
      │  ├─ 直聊：聊天
      │  ├─ 验收：上下文卡 + 聊天
      │  └─ 会议：直接 return 整个白板页，替换 pageHead + leader 列表 + room
      └─ leader config：替换 room 内容（这是对的）
```

项目页：

```
项目页
├─ 项目列表
└─ 右侧内容（概览 / 需求 / 知识库 / 项目设置）
```

## 2. 具体问题

### 2.1 会议越级替换了 Leader 页

- `viewLeaders()` 里 `state.room === 'meeting'` 直接 `return renderNativeBoard()`；
- 结果：白板成为 `pageHead + leader 列表 + room` 的兄弟，而不是 room 的内容；
- 用户从「直聊」切到「会议」，整个层级跳了一级，返回时又被强制改成直聊；
- 这是 PC/手机都混乱的根因。

### 2.2 同级 tab 的容器行为不一致

- 直聊：替换 room 内容；
- 验收：替换 room 内容；
- 会议：替换整个 Leader 页。
- 同一级的三个 tab，有两个在 room 层，一个在 page 层，信息架构不成立。

### 2.3 会议和白板的关系没有表达出来

- 白板是**需求级**对象，被所有会议共享；
- 会议必须属于某个需求；
- 当前 UI 没有「这个会议在讨论哪个需求」的上下文，直接把会议页变成白板；
- 白板的返回逻辑只能跳回 leader 列表/直聊，没有「会议 → 需求白板 → 返回会议」的层级。

### 2.4 返回路径是状态补丁，不是层级

- 白板返回：`room = direct`；
- Leader config 返回：`room = 上次`；
- 项目设置返回：`projectView = overview`；
- 不同返回逻辑散落在 action 里，没有统一的路由/返回栈。

### 2.5 路由和状态重叠

- `view`、`room`、`projectView`、`leaderConfigPane`、`boardPageId`、`mobileDetail` 同时表达页面位置；
- 页面优先级靠 `if` 顺序，不是明确路由；
- 深链不完整，刷新会回到不明确的位置。

### 2.6 全局设置 / Leader 配置 / 项目设置容器不一致

- 全局设置：App 级页面；
- Leader 配置：Leader 的子页面（方向正确）；
- 项目设置：项目右侧子页面（方向正确）；
- 但三者分别由不同的临时状态控制，没有统一的 Subpage 模式。

## 3. 目标层级

```
App shell
├─ Leaders
│  └─ Leader workspace
│     ├─ 直聊
│     ├─ 会议
│     │  └─ 需求白板（会议的内容）
│     ├─ 验收
│     └─ Leader 配置（子页面）
├─ Projects
│  └─ Project workspace
│     ├─ 概览 / 需求 / 知识库
│     └─ 项目设置（子页面）
└─ Settings
   └─ 分区
```

核心规则：

1. **会议不越级**：进入会议，只替换 leader workspace 里的 room 内容；Leader 页、leader 列表、room tabs 仍在。
2. **会议里的白板是会议内容**：白板是需求级的，但 UI 上通过「当前会议关联的需求」进入；返回回到会议，而不是回直聊。
3. **配置是子页面**：Leader 配置、项目设置都是父容器的 child route，返回父页面。
4. **全局设置是 App 级**：不再和 Leader 配置混用同一套临时状态。
5. **所有层级由 route 表达**，不从多个布尔值推断。

## 4. 目标路由

```
/leaders
/leaders/:leaderId/:room        direct | meeting | acceptance
/leaders/:leaderId/config
/projects
/projects/:projectId
/projects/:projectId/settings
/settings/:section
/requirements/:requirementId/board   （可选深链，进入后归属当前会议/需求）
```

约束：

- `/leaders/:id/meeting` 的页面容器仍是 Leader workspace；
- 会议页内部再渲染 board workspace；
- back 使用路由返回，不手工改 `room`；
- 刷新/深链可恢复。

## 5. 目标组件树

```
AppShell
├─ GlobalNav
├─ LeaderIndex
├─ LeaderWorkspace
│  ├─ LeaderHeader
│  ├─ RoomTabs
│  └─ Room
│     ├─ DirectChat
│     │  ├─ ApprovalMessageCard
│     │  └─ NoticeMessageCard
│     ├─ MeetingRoom
│     │  └─ BoardWorkspace
│     │     ├─ PageTabs
│     │     ├─ BoardBlocks
│     │     └─ DiscussionPanel
│     └─ AcceptanceRoom
├─ LeaderConfigPage
├─ ProjectWorkspace
│  └─ ProjectSettingsPage
└─ SettingsPage
```

## 6. 验收标准

- 从直聊切到会议，Leader 页、leader 列表、room tabs 不消失；
- 会议里打开白板，返回回到会议，不回直聊；
- 从会议返回 leader 列表，再进入仍能回到会议；
- Leader 配置只替换聊天窗口，返回聊天；
- 项目设置只替换项目右侧内容，返回项目；
- 刷新/深链能恢复当前层级；
- 手机端是列表→leader workspace→房间；底部只保留 APP 全局 tabbar，白板/讨论在该房间内容顶部切换，不再叠第二层底部导航；
- 不再用 iframe 嵌入白板。

## 7. 原型实现方向

- 新原型改用 **Vue 3.6 Vapor + TypeScript + Vite**，不再单文件手写；
- 路由显式化；
- 页面层级用嵌套 layout/组件表达；
- 现有 HTML 原型仅作为视觉参考，不再继续改。
