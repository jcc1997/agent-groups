# 可点击原型（CR-003 版）

- 状态：**CR-003 Secretary / site / 全局会议原型**（2026-12-15 更新；已随 Stage 1 验收关闭，2026-12-16）
- **canonical 主原型**：[`ui-design/prototype-vue/`](ui-design/prototype-vue/)（Vue 3.5 + TS + Vite 7，**与 web 同栈**；不再使用 Vue 3.6 Vapor）
- 性质：纯前端 mock，无后端、无真实 agent；**组件、样式、tokens、types、site 计算逻辑按“可直接复制进 web”的标准编写**
- 视觉：Layer 2 [`ui-design/visual-system.md`](ui-design/visual-system.md)；通用方法见 [`ui-design/ui-framework.md`](ui-design/ui-framework.md)
- 实施口径：文案与辅助标签以 [`ui-design/prototype-ui-spec.md`](ui-design/prototype-ui-spec.md) 为准（布局负责解释，统一删 helper label / 说明段 / 重复状态）
- 详细说明 / 验收清单：[`ui-design/prototype-vue/README.md`](ui-design/prototype-vue/README.md)

## 如何打开

```bash
cd docs/stage1/ui-design/prototype-vue
npm install
npm run dev
# 默认 http://127.0.0.1:5174/
```

- 演示 token：`demo-token`（URL 可带 `?token=demo-token`）；
- 首次进入出现 **8 步引导**（01–04 介绍、05 节点、**06 必选创建秘书，无跳过**、07 可选 leader、08 可选项目）；
- 深链验收可用 `?token=demo-token&onboarded=1#/...`；
- 数据在内存里，刷新即重置；
- 质量检查：`npm run check`（spacing audit + vue-tsc + vite build）。

## 路由

```
#/leaders                                  Leader 根（含秘书入口 + 列表）
#/leaders/:leaderId/direct                 Leader 房间（boss + leader + secretary）
#/leaders/:leaderId/acceptance             验收房间
#/leaders/:leaderId/config                 Leader 配置
#/secretary                                boss room（Secretary 全局入口）
#/meetings                                 全局会议列表
#/meetings/:meetingId                      会议房间（白板 + 讨论 / 仅讨论）
#/meetings/:meetingId/chat                 mobile 会议讨论子视图
#/projects
#/projects/:projectId
#/projects/:projectId/settings
#/projects/:projectId/knowledge/:fileId
#/projects/:projectId/requirement/:requirementId
#/settings/:section                        access/runtime/agents/secretary/nodes/prompts/skills/...
```

路由用 hash 适配层（`src/router.ts`）便于静态 demo；移植到 web 时替换为 vue-router 等价 path；组件只依赖 `route` + `onNavigate`，不耦合 hash。

## 与最终代码的关系（可直接复制）

- 同栈：Vue 3.5 SFC + TypeScript + Vite；不再依赖 Vapor；
- `src/styles/` 与 `web/src/styles/` 共用同一套 tokens（`tokens.css` 完全一致）与组件 CSS；
- `src/components/` 是生产级 Vue SFC：props / 回调数据契约、状态分支、空 / 载入 / 错误、移动端断点完整；
- `src/lib/sites.ts` 的 `currentRoomId = site`、`siteLabel`、`buildSiteEntries` 是纯函数，可直接进 `web/src/lib/`；
- `src/types.ts` 的 `Secretary / Meeting / MeetingRequestCard / SiteEntry` 是后端接入时应落到 API / store 的契约；
- `src/data.ts` + `App.vue` 的 mock state 是原型唯一“不可直接复制”的部分，替换为 `web/src/api/*` + Pinia store 即可；
- 未复制任何 mock 数据到 `web/`；本轮不改生产前端。

## 信息架构

```
AppShell
├─ AppTopbar（site: 当前 site → 在场面板；搜索 Cmd+K；主题；设置）
├─ GlobalNav（Leader / 会议 / 项目 / 设置）
└─ Page
   ├─ LeaderPage
   │  ├─ LeaderIndex（秘书 pinned 第一 + leaders）
   │  ├─ LeaderWorkspace（Leader 房间 / 验收 / Leader 配置）
   │  └─ SecretaryPage（boss room，秘书 tab）
   ├─ MeetingsPage（待确认会议请求 + 进行中 / 已结束）
   ├─ MeetingRoomPage（会议成员、site、结束会议、白板/讨论或仅讨论）
   ├─ ProjectPage
   └─ SettingsPage
      ├─ Secretary section（runtime / model / system prompt / skills / status / site）
      └─ Other sections
```

核心约束：

- 一个 agent 同一时间只在一个 room；`site = currentRoomId`；
- 打开页面 / 切换 tab / Cmd+K **不切 site**；只有实际发消息、强制召回、会议进出场、显式 `room_enter` 会切；
- currentRoom 只决定实时投递；其他 room 是 backlog，成员可读可发言，不改变 site；
- boss 当前 site 在顶部 `site:` / 房间头；在场面板只列 `Secretary → 全部 leader`（不列 Boss / niuma 行）；
- Leader 页面不再有会议 tab；会议升级为全局会议空间（多 leader 同会）；
- 秘书在 Leader 列表最前面；`Cmd+K` 仍是全局搜索；Secretary 使用专属唯一头像资产 `jelly-secretary.svg`（不与 leader 共用）；
- 列表行状态用小状态图标（idle / working / meeting / stopped），`title` + 行 `aria-label` 承载状态，行内不显示英文状态文案；
- 聊天消息文本 / 气泡最大宽度约为消息列宽 72–78%，boss 消息右对齐且同比例；Leader 房间 / 老板房 / 会议 / 验收一致；
- 老板房不提供快捷指令 / 快捷 prompt chips；输入区只有输入框 + 发送；
- 聊天 composer 支持 `@` 成员候选与 `/` / `/skill` skill 候选：两者共用同一竖排候选浮层（`@` = 名称 + 角色 / 描述，skill = skill id + description；可滚动、hover / active、↑↓、Enter、Esc；选中插入 token），适用于 Leader 房间 / 老板房 / 会议 / 验收；
- 身份头：Leader 房间（含验收）与老板房头部 / 手机 contextbar **无头像**；老板房头部只留名称 + `Secretary` Tag + `site:`，不再显示 `随行` 等状态 Tag；列表行与聊天消息头像 32px（Secretary + leader / 四类消息），其余头像上下文不变（在场面板、设置、引导、会议成员行）；列表行状态图标与 Settings 状态保留；
- Leader 页桌面 >900 保持列表 + 房间 master-detail 与宽度动画；收起只横向收窄（保留 `Leaders 04` 标题块与所有行纵向位置），图标栏在 avatar 下方显示 name、行右上角显示状态图标（0.32s 前半程保持、后半程淡入 / 淡出）；721–900 为页面栈（列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`），不是列表叠在房间上方；点击 leader / Secretary 行只更新选中与 URL、列表保持展开（窄栏），点击右侧房间才展开；
- 秘书也有 name（默认 `Old Humpy`，可改/refresh）；所有 agent 名称由「形容词 + 人名」统一生成器生成（[28](28-agent-naming.md)）；
- onboarding = 8 步：01–04 介绍、05 节点、06 必选创建秘书、07 可选 leader、08 可选项目。
- 文案按「布局负责解释」：SectionHeader 不传 description；BossRoom 无 kicker / 副标 / 引导段；会议列表无副标、由分区承载状态；会议房 sub 只显示创建 / 结束时间；onboarding 无重复 kicker。逐页见 [prototype-ui-spec.md](ui-design/prototype-ui-spec.md)。

## 当前覆盖

| 页面 / 流程 | 原型可做什么 |
|---|---|
| 访问 gate | `?token=demo-token` 进入；输入 token 进入 |
| 8 步引导 | 介绍 → 接入节点 → 必选创建秘书（runtime / model / prompt / secretary-duty）→ 可选 leader → 可选项目；第 06 步不能跳过；无重复步骤 / block kicker |
| Leader 列表 | 秘书 pinned 第一（专属头像 32px、未读、site、状态图标）；leaders（状态图标）；创建 leader；site 标签 |
| Leader 房间 | 聊天（消息最大宽约 72–78% 列宽）、审批卡、会议请求卡、@Secretary、`/` `/skill` 竖排候选、图片 / thread / tokens；发消息切 site；不再有会议 tab；头部无头像 |
| 会议请求 | leader 发起（`<leader> 发起` + 参会人）→ boss 确认 → 创建会议、全员入场、自动跳转；暂不开；确认后只写状态、无脚注 |
| 全局会议 | 待确认请求、进行中 / 已结束列表（状态由分区承载，已结束卡 footer `只读`）、多 leader 参与者、关联项目、点击进入 |
| 会议房间 | 成员 / site、时间 sub、结束会议确认（只写后果）、关闭后只读 & 历史可查；关联需求 = 白板 + 讨论；无关联需求 = 仅讨论；@Secretary、`/` `/skill` 竖排候选；关闭后 site 回位 |
| 秘书 | Leader 列表秘书入口 → boss room；未读；直接输入（无快捷指令）；回复；可按 idle / 进度 / 会议 / 删除等语境回复；打开不切 site，发消息切 boss room；头部无头像 / 无状态 Tag |
| 在场 site 面板 | `Secretary → 全部 leader` 的当前 site（无 Boss / niuma 行）；顶部 site 按钮；Escape / 遮罩关闭 |
| 验收房间 | 保留：验收卡、通过 / 打回、thread、@Secretary、`/` `/skill` 竖排候选；头部无头像 |
| Leader 配置 | 基础 / 提示词 / Skills / 工具与权限 / 团队；不改本轮 |
| 设置 | 新增 Secretary section：runtime / model / system prompt / skills / status / site / reset；无 SectionHeader description / 身份段落 / 重复 Provider·Site 字段；其余既有 section |
| 项目 / 知识库 / 白板 | 需求树、任务、知识库、白板（既有）；不新增 mock 文件系统 UI |

## 非目标

- 不接真实 API / agent / SSE / SQLite；不实现真实文件目录写入；
- 不实现真实会议纪要生成；只展示 prompt / skill workflow 应有的状态；
- 不实现多标签页 presence 同步；
- 既有产品模块（项目、白板内容编辑、Skills 编辑器）沿用，不在本轮重做。

## 验收建议

1. `?token=demo-token` 走 8 步引导，重点看 06 创建秘书、无跳过；
2. Leader 列表顶部秘书 tab → boss room，直接输入一条消息（如询问 leader 进度）看回复；确认输入区没有快捷指令 chips；
3. 打开 boss room 后不发消息 → 顶栏 site 不变；发消息 → site 变 boss room；
4. 去 Brave Alice 的 Leader 房间 → 确认会议请求 → 自动跳转 → 看 site 面板 Secretary 与 leader 位置 → 结束会议 → 回位；
5. 顶栏 `site:` 打开在场面板，看 `Secretary → 全部 leader` 的 site；
6. Leader 房间里 `@Secretary` 发消息 → Secretary 在房间回复；
7. 设置 → Secretary 改 prompt / skills / 停止 / 重置会话；
8. 手机宽度看：Leader 列表秘书入口、会议列表、会议房间、site 面板、Secretary 设置（contextbar 为姓名 + `Secretary`，无头像 / 无状态）；721–900 看 Leader 页页面栈（列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`）；桌面 >900 看点击 Secretary / leader 行保持列表展开（窄栏），点右侧房间才展开。
9. 在 Leader 房间 / 老板房 / 会议 / 验收的 composer 输入 `@` 与 `/` 或 `/skill`：看同款竖排候选（名称 + 角色 / 描述；skill id + description）、↑↓ / Enter / Esc，选中后成为 token。

- 异地部署相关原型：设置 → 执行节点（Node 列表 / 添加 / join 命令 / 状态）、创建 leader 的 Node 选择、Setup 05 选择执行机、niuma 默认 leader Node。实现见 `ui-design/prototype-vue/`。
