# Leader 配置

- 页面 ID：`leader-config`
- 路由：`#/leaders/<leaderId>/config`
- 版本：v2.1（2026-12-15，CR-003：提示词/知识/秘书边界；交互要求补齐）
- 状态：已实现（2026-12-14）；CR-003 增量已随 2026-12-16 Stage 4 重构实现（E2E 29/29 通过；2026-12-17 随 Stage 4 验收通过）
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[leaders.md](leaders.md)、[team.md](team.md)、[settings.md](settings.md)、[create-leader.md](create-leader.md)

## 1. 目标

boss 能配置一个 leader 的运行时、提示词、skills、工具与权限；这是产品对 leader 行为的人工入口。**SECRETARY 不在本页配置**（它有自己的 Settings → Secretary，见 [settings.md](settings.md) §4）；本页也不管 niuma 的配置（niuma 在「团队」里逐个配置）。

## 2. 入口

- Leader 页头部「配置」icon；
- 创建 leader 后自动进入（可选）；
- 深链 `#/leaders/<leaderId>/config`；
- 设置页「默认配置」入口（后续）。

## 3. 结构

```
Leader 配置：Brave Alice
├─ 左侧目录：基础 / 提示词 / Skills / 工具与权限 / 团队 / 知识
├─ 右侧：当前分区内容
└─ 顶部：[图标返回] 取消 / 保存
```

- 与全局设置同一套「左侧目录 + 右侧内容」布局；
- 配置页替换 leader 的聊天窗口，不替换整个 leader 区域；
- 返回用图标，不用文字返回按钮；返回回该 leader 的 Leader 房间。

## 4. 分区

### 4.1 基础

| 字段 | 说明 |
|---|---|
| 名字 | 显示名 |
| 执行节点 | leader 所在的 Node；启动后只读 |
| runtime | DSH / Codex / Claude Code / Pi |
| 模型 | runtime 下可选；默认「runtime 默认」 |
| 默认项目 | 可空 |
| 工作语言 | 中文 / English |
| 头像颜色 | 视觉标识 |
| site（只读） | `site: <当前 label>`（如 `Brave Alice room` / `Brave Alice office room` / `meeting room · <标题>` / `acceptance room · Brave Alice`）；仅展示，**不可在此手工修改** |

- site 只随发消息 / 强制召回 / 会议出入场 / 显式 `room_enter` 改变；在配置页停留不改变 site；
- 成员关系相关只读提示：leader room 固定成员 = boss + 该 leader + secretary；新 leader room 自动包含 secretary（由创建流程保证，不在本页编辑）。

### 4.2 提示词

分层展示，不允许把平台层改坏：

| 层 | 来源 | 可编辑 | 说明 |
|---|---|---|---|
| 平台介绍 | 产品固定 | 否 | Agent Groups 是什么与平台边界：Hub 提供 room / 知识 / 记忆 / 工具等基础设施，how-to 在 skills / system prompt / AGENTS.md |
| 角色通用职责 | 全局配置 | 全局 | leader 通用职责；设置 → 提示词 中编辑 |
| 专属 prompt | boss 配置 | 是 | 该 leader 的偏好、汇报方式、额外职责 |
| 选中的 Skills | Skills 仓库 | 本页 Skills 区 | 默认平台默认项 |
| 项目说明 | leader 进入项目时自行查询 | 否 | 不注入系统提示词 |

- 编辑器：「专属 prompt」多行文本，带 placeholder 示例和字数提示；
- 不再有「角色模板」字段和「重新应用角色模板」；
- 平台介绍只读；角色通用职责只读展示，跳转全局设置编辑；
- 保存前提示影响：下一次对话/start 生效，不改变历史；
- 秘书不在本页：SECRETARY 的 prompt 分层（含 `role_secretary`）见 [settings.md](settings.md) §4.3；secretary 的 `secretary-duty` 不会自动注入 leader。

### 4.3 Skills

- 列出**统一 skill 仓库**中的 skill：名称、描述、创建者/更新时间；
- boss 勾选该 leader 使用的 skill；**不做推荐组合/自动套用**；
- 提供「管理 skill 仓库」入口（新增/编辑/停用/删除；人可操作）；
- skill 是**建议**，不是硬规则；
- 注入方式由 runtime 决定：原生发现优先，无原生能力时折进提示词；
- 保存后只影响该 leader；leader 与 niuma / secretary 的 skills 互不继承；
- `secretary-duty` 默认只在 SECRETARY 选中；本页不默认勾选（boss 手动选也可以）。

### 4.4 工具与权限

| 配置 | 默认 | 说明 |
|---|---|---|
| 允许创建 niuma | 开 | 关闭后不能招聘 |
| 允许工作区操作 | 开 | git/worktree |
| 允许网络访问 | 开 | web_fetch/search |
| 危险操作需审批 | 开 | 越界/写工作区外/删除 |
| 最大下属数 | 5 | 软限制 |
| 可见工具白名单 | 全部 | 可按类别关闭 |

- 权限变更说明：只影响该 leader；不改变平台安全边界；
- 审批的裁决者仍是 boss（sees leader 发出的审批卡，见 [approval-card.md](approval-card.md)）；
- 这里是 leader 的权限，不适用于 secretary（secretary 能力面与 boss 同级，不设 per-tool 裁剪）。

### 4.5 团队

- 管理该 leader 的 niuma（列表、状态、配置、启停）；见 [team.md](team.md)；
- 每个 niuma 行显示其 `site:`（`<leader> office room` 或 `meeting room · <标题>`）；
- secretary 不属于任何 leader 的团队，也没有自己的 niuma；
- niuma 的 office room 成员 = 该 leader + niuma（boss/secretary 不在其中）；niuma 不可进验收房。

### 4.6 知识（只读）

- **长期记忆不建固定数据模型/DB 表**，不提供记忆开关/保留策略/记忆条目表单；
- leader 的个人长期知识是自由目录文档：`data/knowledge/agents/<leaderId>/`（owner 读写；boss 可读；其他 agent 默认不可读）；由 agent 自行组织；
- 项目知识：`data/projects/<projectId>/knowledge/`（沿用项目成员权限）；在项目页知识库文件树浏览；
- 需求白板：需求级共享的 markdown 页（目标路径 `data/projects/<projectId>/requirements/<requirementId>/board/`）；见 [whiteboard.md](whiteboard.md)；
- boss 偏好：`data/knowledge/boss/`（secretary 写；boss + 所有 leader 读；leader 不写）；
- 本页只展示目录路径与权限说明（只读），不提供知识条目 CRUD UI；如需查看，走数据目录或项目知识库文件树；
- 「重置会话」清对话上下文，**不清**这些知识文档（重置入口在 SECRETARY/各 agent 管理处；本页不提供）。

### 4.7 高级（后续）

- 模型参数（temperature 等）；
- 预算/调用限额；
- 长期记忆不再是配置项：无「记忆保留策略」开关（CR-003 F）。

## 5. 状态矩阵

| 状态 | 触发 | 界面 |
|---|---|---|
| 默认 | 打开 | 当前配置回填；site 只读显示 |
| 未保存 | 修改任一字段 | 顶部提示「有未保存修改」；离开确认 |
| 校验错误 | 名字空/重复/数字非法 | 行内错误 |
| 保存中 | 提交 | 按钮 loading |
| 成功 | 保存 | toast；配置下一次生效 |
| 失败 | 接口失败 | 行内错误 + 重试；字段保留 |
| runtime 不可用 | runtime 缺失 | 字段禁用 + 提示 |
| Node 不可用/离线 | 节点下线 | 字段禁用 + 指引 |
| site 变化 | 外部 site 更新 | 只读 site 值实时更新，不打断编辑 |
| 保存后 site 不变 | — | 不改 site |

## 6. 交互要求

### 6.1 入口 / 退出

- **进入**：Leader 房间头部配置 icon；`#/leaders/<leaderId>/config`；创建 leader 后（可选）；
- **退出**：左上图标返回 → 该 leader 的 Leader 房间（`#/leaders/<leaderId>/direct`）；`取消`；浏览器返回；
- 离开时若有未保存修改 → 确认 `有未保存的修改，离开将丢失。`；
- 打开/退出配置页不改变 site。

### 6.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 保存（主） | 顶部/底部 `保存` | 校验 → 保存 → toast；下次对话生效 |
| 取消 / 返回 | 图标返回；`取消` | 有未保存则确认；否则直接回 Leader 房间 |
| 切换分区 | 左侧目录项（整行可点） | 切换分区；保留未保存草稿 |
| 编辑专属 prompt | 多行 textarea | 本地草稿；保存后生效 |
| 勾选 skill | skill 行/复选框 | 更新选中；保存后生效 |
| 修改权限 | 开关/数字/下拉 | 保存后生效 |
| 管理 skill 仓库 | `管理 skill 仓库` | 跳 设置 → Skills 仓库（07） |
| 查看通用职责 | 只读文本 + `去设置编辑` | 跳 设置 → 提示词（06）的 leader 通用职责段 |
| 打开团队 | 目录「团队」 | 显示 team 管理（见 team.md） |

- 没有「角色模板」按钮；没有删除 leader 的入口；没有 secretary 配置入口（去 设置 → Secretary）。

### 6.3 菜单与快捷键

- `⌘K` 全局搜索（打开搜索会离开配置页；有未保存修改时按离开确认处理）；
- 无配置专属快捷键；`Esc` 关闭弹层（不保存）；
- 多行 textarea 中 Enter 换行，不提交保存。

### 6.4 键盘与焦点

- 左侧目录可 Tab 聚焦 + Enter 切换；当前分区 `aria-current`；
- 表单 Tab 顺序与视觉一致；校验错误 `aria-describedby`；保存失败 `role=alert`；
- 离开确认弹层：焦点移入、初始焦点 `取消`、Esc 取消、关闭后回触发元素；
- 保存成功 toast 可读屏播报；加载/保存 loading `aria-busy`。

### 6.5 状态矩阵

见 §5。

### 6.6 过渡与自动跳转

- 分区切换不刷新页面；不丢草稿；
- 保存成功 → 停留本页，toast `配置已保存，下一次对话生效。`；不自动离开；
- 保存后修改 runtime/model：提示「下一次对话生效」；不重启该 leader（按现有规则）；不改 site；
- 其他 agent 修改本配置（如 secretary 代表 boss 修改）→ 若本页打开且未保存，显示「配置已更新」提示，不覆盖用户当前输入（可重载）；
- 返回 Leader 房间不切 site。

### 6.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 左侧目录 + 右侧分区内容（替换 leader 聊天窗）；顶部图标返回 + 保存 |
| 平板 721–1199 | 左目录可收窄；内容单列 |
| 手机 ≤720 | 目录收为顶部下拉/横向分段；单列表单；底部保存按钮固定；返回回 Leader 房间 |

### 6.8 site 变化

- 打开/编辑/保存配置、切换分区、返回：**不改变任何 site**；
- 「基础」里的 site 只读展示，随外部事件实时更新（如 boss 发消息后 leader site 变回 leader room，此时若该页打开则显示更新）；不可手工改；
- 工具/权限/团队操作不改变 site。

### 6.9 角色差异

- 仅 boss 有本页 UI；secretary 能力与 boss 同级、可经工具修改，审计 actor=secretary / delegatedBy=boss；
- 本页只配置该 leader，不影响其他 leader / niuma / secretary；修改通用职责才影响所有 leader；
- 团队区只展示该 leader 的 niuma；secretary 不在任何团队中。

### 6.10 失败与重试

- 保存失败：行内错误 + `重试`；字段保留；不部分生效；
- 保存校验失败：行内字段错误，聚焦第一个错误字段；
- 配置加载失败：错误块 + 重试；不显示半截表单；
- skill 仓库加载失败：Skills 区错误 + 重试；其他区可继续；
- 未保存离开确认：`取消` 留本页、`离开` 丢弃；
- 断网：顶部离线条；保存失败可重试；重连后同步最新配置。

## 7. 文案

- 标题：`Leader 配置`
- 未保存：`有未保存的修改，离开将丢失。`
- 保存成功：`配置已保存，下一次对话生效。`
- skill 说明：`skill 是建议，不是硬性流程。`
- 知识：`长期知识以文档形式保存在数据目录中，不提供记忆条目管理。`
- 提示词只读层：`角色通用职责在 设置 → 提示词 中编辑。`
- site 只读：`site 只随发消息、强制召回、会议进出场或 room_enter 改变。`

## 8. 验收标准

- 能改该 leader 的 runtime / 模型 / 专属 prompt / skills / 权限；Node 启动前可选、启动后只读；site 只读展示、不可手改。
- 平台介绍只读；角色通用职责只能全局编辑；不再出现角色模板字段。
- 保存后只影响该 leader；有未保存提示；失败可重试。
- 本页不配置 secretary；secretary 配置只在 设置 → Secretary；leader 与 secretary/niuma 的 skills 互不继承。
- 知识/记忆为只读说明（目录 + 权限），无 DB 记忆 UI、无「记忆保留策略」开关。
- 手机可用；交互要求各状态覆盖。
