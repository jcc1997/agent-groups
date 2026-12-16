# 团队（niuma 管理）

- 页面：Leader 配置 → 团队（`#/leaders/<leaderId>/config` → 团队）
- 版本：v2.1（2026-12-15，CR-003：niuma site 展示、知识目录、秘书不属于团队、交互要求补齐）
- 状态：初稿
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[leader-config.md](leader-config.md)、[create-leader.md](create-leader.md)、[settings.md](settings.md)、[secretary.md](secretary.md)

## 1. 目标

boss / leader 能查看和管理该 leader 的 niuma：状态、任务、配置、启停、site。**秘书不属于任何 leader 的团队，也没有自己的 niuma**；本页不出现秘书入口或秘书团队。

## 2. 结构

```
Leader 配置 · 团队
├─ 说明：niuma 继承 leader 的 runtime/权限；skills 独立配置；niuma 只可处 office / meeting room
├─ niuma 列表
│  ├─ 头像/名字/状态/当前任务/site（office room 或 meeting room）
│  └─ [启动/停止] [配置]
└─ [创建 niuma]
```

## 3. 字段

- 名字、执行节点、runtime、模型、**专属 prompt（必填）**、默认项目、当前任务、**site（只读）**；
- 不再有「角色模板」选择；开发/QA 等分工写进该 niuma 的专属 prompt；
- 继承 leader runtime/权限（默认开）；
- **skills：leader 创建 niuma 时从统一 skill 仓库选择**；与 leader / secretary 的 skills 无继承关系；
- 长期知识：niuma 个人目录 `data/knowledge/agents/<agentId>/`（自由文档，owner 读写；boss 可读）；见 §6。

## 4. 行为

- leader 默认最多 N 个 niuma（来自 leader 配置）；
- leader 创建 niuma 时必须填写专属 prompt；Node 默认 = leader 当前 Node，允许选择其他在线 Node；
- 选择其他 Node 后 runtime/model 按新 Node 能力刷新；创建后 Node 只读；
- leader 创建 niuma 时选择该 niuma 的 skills（可参考默认选中项，但由 leader 决定）；
- leader 可在创建后继续修改 niuma 的 skills；保存后热更（下一次对话生效，不重启该 niuma）；
- 启动 / 停止；配置修改只影响该 niuma；
- **office room**：每个 niuma 属于其 leader 的 office room（成员 leader + niuma）；创建 niuma 前必须先有 office room（leader 创建时保证存在）；
- **site**：niuma 只可处 `office room` / `meeting room`；**不可处验收房**；
  - 默认 site = `<leader 名> office room`；
  - 被会议邀请 → 会议创建时自动进入 `meeting room · <标题>`（记录 `preMeetingSiteId`）；会议关闭回 `preMeetingSiteId`（若仍在会议房）；被强制召回离开后保留当前 site；
  - 在 meeting room 中，只有 boss / secretary 的 @ 能把 niuma 强制召回会议房；niuma 的 @ 不触发；
  - boss 不是 office room 成员，因此看不到 office 内部消息（niuma site 不在「在场」面板展示）；
- 删除 / 归档（后续）；不提供删除 secretary 或把 niuma 变 secretary 的操作。

## 5. 状态矩阵

| 状态 | 界面 | 可用操作 |
|---|---|---|
| 空 | 引导创建 niuma | 创建 |
| 运行中 | 绿点 + 当前任务 | 停止 / 配置 |
| 空闲 | 灰点 | 停止 / 配置 |
| 休眠 | 灰点 `休眠`；消息/@/会议唤醒 | 启动/配置 |
| 停止 | 灰点 + `启动` | 启动 / 配置 |
| runtime 不可用 | 不可启动 + 指引 | 去设置检查 |
| Node 离线 | 不可启动 + 提示 | 等节点恢复/改 Node（如允许） |
| 加载中 | 列表骨架 | 等待 |
| 加载失败 | 错误块 + 重试 | 重试 |
| 保存失败 | 行内错误 + 重试 | 重试 |
| 无权限/非本人团队 | 无权提示 | — |

## 6. 知识 / 记忆（只读说明）

- 长期记忆不使用 DB 表，不提供「记忆条目 / 保留策略 / 记忆开关」表单；
- niuma 的个人长期知识目录：`data/knowledge/agents/<agentId>/`（owner 读写；boss 可读；其他 agent 默认不可读）；
- 项目知识：`data/projects/<projectId>/knowledge/`；需求白板：需求级 markdown 页（目标归项目下）；
- boss 偏好：`data/knowledge/boss/`（secretary 写；boss + 所有 leader 读；niuma 不写）；
- 团队/配置页仅提示目录路径与权限（只读）；查看走数据目录或项目页知识库文件树；本页不提供知识文件 CRUD UI；
- 重置会话（在各 agent 管理入口）只清对话上下文，不清知识文档。

## 7. 交互要求

### 7.1 入口 / 退出

- **进入**：Leader 配置 → 左侧目录「团队」；`#/leaders/<leaderId>/config` → 团队；
- **退出**：切左侧目录；返回 Leader 配置/Leader 房间；手机返回；
- 打开/离开团队页、启停/配置 niuma **不改变任何 site**（niuma 的 site 由 office/meeting 规则决定）。

### 7.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 创建 niuma（主） | `＋ 创建 niuma` | 打开 niuma 创建表单（必填专属 prompt；Node 默认 leader Node） |
| 配置 niuma | 行内 `配置` / 点击 niuma 行 | 打开 niuma 配置（姓名/prompt/skills/Node 只读等） |
| 启动 / 停止 | 行内 `启动` / `停止` | 切换状态；loading；失败提示 |
| 查看 site | 行内只读 `site: <label>` | 只读；不可在此改 site |
| 查看 task | 行内当前任务文案 | 只读（可展开全文） |
| 创建 niuma 提交 | 表单 `创建` | 校验 + 提交；成功后列表新增 |

- 没有「创建第二个秘书」「删除秘书」；没有「把 niuma 设为 secretary」；没有手工改 site 的控件。

### 7.3 菜单与快捷键

- `⌘K` 全局搜索（搜 leader/项目/需求/知识库，不含 secretary；不搜 niuma 单独列表内？沿用现有范围）；
- 无团队专属快捷键；`Esc` 关闭 niuma 配置/创建弹层；多行 prompt Enter 换行。

### 7.4 键盘与焦点

- niuma 行内按钮可 Tab 聚焦；当前行/弹层焦点管理同 leader-config；
- 创建 niuma 表单：focus trap、校验错误 `aria-describedby`、失败 `role=alert`；
- 启停 loading `aria-busy`；状态点附文字（不只颜色）；
- 长列表可键盘滚动。

### 7.5 状态矩阵

见 §5。

### 7.6 过渡与自动跳转

- 创建 niuma 成功 → 关闭表单，列表新增该 niuma（默认 site = office room）；不跳转、不切 site；
- 启停/配置保存 → 就地更新状态，不跳转；
- 失败不关闭表单，保留内容 + 重试；
- niuma 被会议邀请自动进 meeting room → 行内 site 就地更新（无需刷新），会议关闭后回 office room（若仍在会议房）。

### 7.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | Leader 配置左目录 + 右侧 niuma 列表（可表格/卡片）；操作按钮右侧对齐 |
| 平板 721–1199 | 同上，操作区换行；列表可滚动 |
| 手机 ≤720 | 目录收为分段；niuma 卡片式列表（名字/状态/任务/site/操作）；创建与配置为全屏或底部弹层 |

### 7.8 site 变化

- 团队页本身打开/操作不改变 site；
- niuma 的 site 展示：`<leader 名> office room` / `meeting room · <标题>`（只读、实时）；
- 会议创建 → niuma 自动进 meeting room（若参会）；会议关闭 → 仍在会议房则回 `preMeetingSiteId`；被强制召回离开则保留当前 site；
- niuma 永不在验收房；boss/secretary 不在 office room。

### 7.9 角色差异

- **boss**：可查看/管理所有 leader 的团队（本页 UI）；
- **leader**：可创建/配置/启停自己的 niuma（通过工具/配置能力）；
- **niuma**：被管理者，无本页 UI；其 site 可被 boss/secretary 在会议中强制召回；不能把 niuma 拉进验收房；
- **secretary**：不属于任何团队、没有自己的 niuma；不在此页出现；其能力面可达团队管理工具（审计 actor=secretary/delegatedBy=boss）。

### 7.10 失败与重试

- 列表加载失败：错误块 + 重试；
- 创建 niuma 失败：行内错误 + 重试，不产生半成品；Node 不可用则禁用创建 + 指引；
- 启停/配置保存失败：行内错误 + 重试；状态显示实际值；
- 超过 max_niuma：禁用创建 + 说明（软限制）；
- 断网：顶部离线条，操作再试；重连同步。

## 8. 文案

- 说明：`niuma 继承 leader 的 runtime/权限；skills 独立配置；niuma 只可处 office / meeting room。`
- 空态：`还没有 niuma。创建一个，让 leader 把细节交给它。`
- 超限：`已达到该 leader 的下属数上限。`
- 状态：`运行中` / `空闲` / `休眠` / `停止` / `runtime 不可用`
- site：`site: Brave Alice office room` / `site: meeting room · 支付对账跨零点范围`
- 知识：`niuma 的长期知识保存在个人目录（data/knowledge/agents/<id>/），不提供记忆条目管理。`
- 失败：`加载失败，请重试。`、`创建 niuma 失败，请重试。`

## 9. 验收标准

- 能创建/配置/启停 niuma；创建时必须填写专属 prompt；Node 默认 leader Node、可改选；skills 独立。
- 能看到当前任务与状态；继承关系可见。
- niuma 行展示只读 site；office/meeting 切换按规则更新；niuma 不可在验收房。
- 秘书不出现在团队/团队成员中；团队不提供任何秘书管理入口。
- 知识/记忆为只读说明，无 DB 记忆 UI。
- 手机可用；交互要求状态覆盖完整。
