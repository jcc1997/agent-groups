> **历史记录（2026-12-15）**：本文件是 CR-003 前（Vue 3.6 Vapor / 6 步引导 / 会议在 leader 房间）的验收记录，已过时。当前原型见 [`../13-prototype.md`](../13-prototype.md) 与 [`../ui-design/prototype-vue/README.md`](../ui-design/prototype-vue/README.md)。

# Vue 原型验收说明（v0.6）

- 原型：`docs/stage1/ui-design/prototype-vue/`
- 技术：Vue 3.6.0-rc.17 Vapor + TypeScript + Vite
- 目标：可进入 review 的完整原型，不是最终工程代码

## 1. 运行

```bash
cd docs/stage1/ui-design/prototype-vue
npm install
npm run dev
# http://127.0.0.1:5174/
```

首次进入：token gate（`demo-token`）→ 6 步引导（4 介绍 + leader + 项目）→ 主应用。

- 裸访问 `/` 始终显示 token gate；
- 直接深链验收可用 `?token=demo-token#/...` 跳过 gate；
- 视觉回归脚本用带 token 的深链，不受此影响。
原型不写 localStorage / sessionStorage（草稿用内存级按房间缓存；最终产品要求刷新保留，见 `15-ui-interaction-spec.md`）。当前步骤由 URL 承载：裸访问走 gate → onboarding；完成后 URL 带 `?token=demo-token&onboarded=1#/...`，刷新可恢复；深链验收可用 `?token=demo-token&skipOnboarding=1#/...`。

## 2. 路由与页面

| 路由 | 页面 | 验收要点 |
|---|---|---|
| `#/leaders` | Leader 根页面 | 列表、APP 底部 tab；创建 leader |
| `#/leaders/:id/direct` | 直聊 | 消息、审批/知会消息卡、发送 |
| `#/leaders/:id/meeting/board` | 会议 · 白板 | 会议内容 = 需求白板；页 tabs；固定输入框 |
| `#/leaders/:id/meeting/chat` | 会议 · 讨论 | 讨论消息；固定输入框；URL 可刷新 |
| `#/leaders/:id/acceptance` | 验收 | 验收卡作为聊天消息；通过/打回；thread/输入框 |
| `#/leaders/:id/config` | Leader 配置 | 子页面，左右目录+内容；Skills 从仓库选择；团队里创建/配置 niuma 并热更 |
| `#/projects` | 项目根 | 列表、APP 底部 tab |
| `#/projects/:id` | 项目详情 | 需求 tree/卡片、知识库文件树；项目设置入口 |
| `#/projects/:id/requirement/:reqId` | 需求详情（mobile 路由；PC 为右侧面板状态） | 目标/验收/任务/MR/白板入口 |
| `#/projects/:id/knowledge/:fileId` | 知识库文件 | markdown/csv/pdf 阅读（PC 右侧 / mobile 路由） |
| `#/projects/:id/settings` | 项目设置 | 子页面，返回项目 |
| `#/settings/:section` | 设置 | 左目录 sticky、9 section 纵向堆叠、scroll spy；Skills 仓库支持列表/搜索/详情编辑 |
| gate / onboarding | 首次进入 | 6 步：4 步介绍 + runtime 检测/创建首个 leader（名称 refresh、默认 prompt、runtime，可跳过）+ 创建首个项目（名称 + 自动 git 默认勾选，可跳过） |

## 3. PC / mobile 两套 IA

- PC：主从结构；全局左导航常驻；点 leader 只选中、右侧保持窄栏，点击/focus 右侧房间才展开；room tabs 在 workspace 内；config/project settings 是右侧子页面。
- Mobile：页面栈；根页面显示 APP 底部 tab（Leader/项目/设置）；进入 leader/config/project 等 detail 隐藏 APP tabbar。
- Mobile 顶部是一条上下文栏：返回 + 头像 + leader 名 + 当前 room/runtime/status + 设置入口；不再重复第二遍标题/头像。
- Mobile room 无卡片外壳；直聊和会议共用固定底部输入框。
- Meeting 按屏宽三种实现：
  - 大宽度 ≥1200：无白板/讨论 tab，白板与讨论左右分栏、竖线分隔；讨论复用普通聊天消息组件；
  - 中宽度 721–1199：无 tab，白板为主，底部悬浮输入框，focus/点击输入框向上展开讨论；
  - 小宽度 ≤720：嵌套 tab，`直聊/会议` 与右侧小号 `白板/讨论` 属同一个组件。
- 会议 URL 编码当前子视图：`meeting/board` / `meeting/chat`；刷新可恢复。
- Mobile 设置：目录隐藏，8 个 section 单列。

## 4. 组件库

`src/components/ui/`：

Button、IconButton、Avatar、Tag、StatusDot、Field、Composer、PageHeader、SectionHeader、SplitLayout、ListRow、EmptyState、MessageBubble、Tabs。
领域组合：MessageCard（审批/知会）。

规则：页面只组合组件；一个视觉模式只有一个实现；状态/尺寸用 variant，不复制 CSS。

## 5. 视觉还原基线

- 设置：176px 目录 + gap 48 + 内容 max 720；目录 hairline + 铜色 active；8 section 全量堆叠；
- 全局导航 active：浅底 + 左侧铜线；
- Leader：列表宽度动态（宽列表 420 / compact 72）；头像垂直过渡；room tabs；直聊 timeline 760；
- 会议：白板在 room 内容内；桌面讨论 z 轴浮层/侧栏按宽度变化；
- 页面标题 32px serif；section 标题 22px serif；正文 12–14px。


## 6. 当前验收状态

已通过：

- build：`npm run build` 成功；
- `npm run check` = spacing audit + build；spacing audit 0 裸值；
- gate / onboarding / leader list / leader direct / approval card / meeting board / discussion / acceptance / leader config / project detail / project settings / settings；
- 创建 leader / 创建项目弹窗；需求详情、任务详情、白板入口；知识库文件树/文件阅读；
- composer：图片附件、thread、@成员、白板节点 token、粘贴引用转 token；
- 搜索：PC dialog / mobile 页面，四类结果跳转；
- 通知：权限请求、设置页模拟新消息、点击通知进入对应 room；
- 草稿按 leader + 房间内存缓存。
- 1440 与 390 无横向溢出；
- console/page error 0；
- PC/mobile 导航规则；
- 设置页 8 section / scroll spy / active 状态；
- UI kit 已接入 LeaderPage / BoardWorkspace / MessageCard / SettingsPage / ProjectPage / LeaderConfig；
- BoardBlock 已抽成独立组件；
- 1440 白板正文实测 760px；桌面讨论改为底部悬浮，不再挤压白板；
- spacing/layout token 与 CSS `@layer` 已建立；`padding/margin/gap` 已全部 token 化，audit 通过；

待收口：

- SettingsPage / ProjectPage / LeaderConfig 尚未全部换成 UI kit 组合；
- 创建 leader / 创建项目弹窗已实现；
- 语言切换、PWA 仍是原型示意；
- 逐屏像素级对照未全部完成。

## 7. 验收方式

1. 打开 `http://127.0.0.1:5174/`；
2. 先用 `demo-token` 走 gate + onboarding；
3. PC 1440 检查：Leader 根 → Brave Alice → 直聊/会议/验收 → 配置；项目 → 设置；
4. mobile 390 检查：根 tabbar → leader 页面栈 → 会议白板/讨论；设置根 → section；
5. 按当前 Vue 页面检查，不再对照已删除的 HTML 原型截图；
6. 所有问题按页面/端/严重级别记录，不再用“差不多”关闭。
