# 设置页

- 页面 ID：`settings`（分区 `#/settings/<section>`）
- 版本：v2.0（2026-12-15，CR-003：新增 Secretary section、提示词增加 secretary 通用职责、知识目录说明、section 排序调整）
- 状态：初稿
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[secretary.md](secretary.md)、[leader-config.md](leader-config.md)、[nodes.md](nodes.md)、[project-requirement.md](project-requirement.md)
- UI 文案与辅助标签以 [prototype-ui-spec.md](../ui-design/prototype-ui-spec.md) 为准（布局负责解释；本文只记功能、字段与必须保留的文案意图）

## 1. 目标

完成访问、runtime、**Secretary**、Agents 总览、提示词、Skills 仓库、外观等少量必要设置；不变成复杂后台。

## 2. 分区顺序（index）

左侧目录 / 手机分段（编号为目录序号）：

| # | 分区 | 说明 |
|---|---|---|
| 01 | 访问 | 访问链接、刷新 token |
| 02 | Agent 运行时 | DSH / Codex / Claude Code / Pi 状态与重新检测 |
| **03** | **Secretary** | **全局唯一秘书的 runtime / model / system prompt / skills / 状态 / site（新增）** |
| 04 | Agents | 所有 **leader / niuma**（不含 secretary）的状态、runtime、角色、执行节点、数据目录 |
| 05 | 执行节点 | 节点列表、添加/重命名/撤销（见 [nodes.md](nodes.md)） |
| 06 | 提示词 | 平台介绍（只读）、leader 通用职责、**secretary 通用职责**、niuma 通用职责 |
| 07 | Skills 仓库 | 统一仓库、新增/编辑/停用/删除 |
| 08 | 外观 / 语言 | 暗色、语言、PWA |
| 09 | 通知 | 浏览器通知权限 |
| 10 | 数据 | 数据目录、知识目录说明、平台托管 git |
| 11 | 关于 | 版本 / License / 仓库 / 重新查看引导 |

- 排序变更：**Secretary 紧随「Agent 运行时」之后、Agents 之前**（它是全局单例，不是 Agents 普通列表的一员）；其余相对顺序不变。
- 手机：左侧目录收为顶部横向分段/下拉；`#/settings/secretary` 可深链直达。
- 顶栏「设置」入口默认进 01 访问；从秘书 tab/老板房去配置进 `#/settings/secretary`。

## 3. 布局（桌面）

```
设置
├─ 01 访问
│  ├─ 当前访问链接（隐藏 token）
│  └─ [复制访问链接] [刷新 token]
├─ 02 Agent 运行时
│  └─ DSH / Codex / Claude Code / Pi
├─ 03 Secretary
│  ├─ 概览：Old Humpy · 随行 · site: boss room（只读 chip）
│  ├─ 配置：名称 / Runtime / Model / System prompt / Skills
│  ├─ 提示词：System prompt（可编辑）
│  ├─ Skills：与 leader 相同的统一列表；默认选中 secretary-duty
│  └─ 操作：[保存配置] [停止秘书 / 启动秘书] [重置会话]（不可删除）
├─ 04 Agents（leader / niuma，不含 secretary）
├─ 05 执行节点
├─ 06 提示词（平台介绍 / leader / secretary / niuma 通用职责）
├─ 07 Skills 仓库
├─ 08 外观 / 语言
├─ 09 通知
├─ 10 数据（数据目录 / 知识目录 / 平台托管 git）
├─ 11 关于（版本 / License / 仓库 / 重新查看引导）
```

### 3.1 SectionHeader 与 section 规则

- `SectionHeader` 只传 `num` + `title`，**不传 description**；section 下不写复述标题 / 字段的说明段或 helper 文案。
- 只有非显而易见的约束 / 风险才在相关控件旁显示一行 hint 或确认；其余 section 只保留标题 + 字段 / 行。
- 字段按「先身份 / 状态，再运行配置，再 prompt / skills / 生命周期」分组；短字段两栏 `form-grid`，`System prompt`、`Skills` 单列整宽。
- 只有 1 个可选项的 select 不渲染字段（如只有 `runtime 默认` 的 Provider）；有 ≥2 个真实选项再显示。

## 4. Secretary section

> 全局唯一、一等 agent（role=secretary）；不是 leader、不是 niuma；不进入 Agents 普通列表；**没有新建 / 多实例 / 删除入口**。

### 4.1 概览

- 标题：`Secretary`（title case；只传 `num` + `title`），不再有 section 描述副标；
- 身份行（紧凑一行，紧贴 section 标题下）：Secretary 专属头像（不与 leader 共用） + **`<secretary.name>`（默认 `Old Humpy`）** + 一个状态 Tag（`工作中` / `随行` / `已停止` 等）+ `site: <当前 label>` 只读 chip（与顶栏同源）；**不重复角色 Tag、不出现非状态 badge、不写身份段落或 site 辅助说明**；名称可编辑/refresh（见 [28](../28-agent-naming.md)）；
- 状态：`工作中`（running/busy）/ `随行`（idle）/ `休眠`（sleeping）/ `已停止`（stopped）/ `无响应`（error/stalled），带状态点；同一状态只标一次；
- **site 只展示一次**：身份行右侧 `site: <当前 label>`（实时 = boss site），不可在此修改；**不再有只读 `Site` 字段**，也不写 site 辅助说明；
- 会话：最近一次重置时间 / 会话状态（可选展示）；`重置会话` 入口；
- 没有：删除按钮、新建第二个按钮、多实例列表、Agent 普通列表跳转。

### 4.2 运行配置

| 字段 | 必填 | 说明 |
|---|---|---|
| 名称 | 否 | 展示名；默认 `Old Humpy`；可编辑，refresh 用统一生成器换名；不改 role/id/site/审计 |
| Runtime | 是 | 只列就绪 runtime（DSH / Codex / Claude Code / Pi）；默认当前值；无可用 runtime 时禁用保存并给指引 |
| Model | 否 | 所选 runtime 下可用模型；默认「runtime 默认」 |
| Provider | 条件 | 仅当所选 runtime 提供 ≥2 个真实 Provider 选项时显示；默认继承，可覆盖；只有 `runtime 默认` 时不渲染该字段（原型当前不显示） |
| 执行节点 | 否 | 默认自动/本地；按 v1 M6 分布式执行能力可选在线节点；无节点/离线时提示 |

- 字段 label 统一用 `名称` / `Runtime` / `Model` / `System prompt` / `Skills`；无字段说明 hint；
- **切换 runtime**：仅当选择变化时在字段下显示一行内联警告 `切换 runtime 会重启并开启新 session；旧 session 不能跨 runtime 恢复。`；保存时确认（轻量确认）后执行重启 + 新 session；
- 修改 **model / provider / system prompt / skills**：保存后**下一次运行生效**（不打断当前正在进行的回复；不改变历史）；
- 修改执行节点：按 M6 规则重启生效（离线节点不可选）；
- 保存前若有未保存修改：顶部/底部提示 `有未保存的修改`；离开确认。

### 4.3 提示词

- 本 section 只编辑 `System prompt`（label 为 `System prompt`；多行文本；预填默认 secretary prompt）；**不在表单里逐层展示**平台介绍 / 通用职责 / hard rules，也不写「专属 prompt；平台介绍…仍在其外层」之类的 hint；
- 提示词分层顺序（实现口径）：平台介绍 → `role_secretary` 通用职责（在 06 提示词 编辑）→ Secretary 专属 system prompt（本 section）→ 选中的 Skills（默认含 `secretary-duty`）→ 平台 hard rules；平台介绍与 hard rules 产品固定，不在本页编辑；
- 不提供「角色模板」字段/「重新应用角色模板」；
- 保存后下一次运行生效，不改变历史；
- 默认 system prompt（可编辑，示例）：`你是 boss 的秘书：把 boss 的指令整理成给 leader 的 prompt；替 boss 追踪每个 leader 的状态；在会上控场、记录结论与未决项；用 secretary-duty 的方法工作。`
- 规则边界：删除 leader、审批/验收/归档等高风险动作的确认/流程约束由 prompt / `secretary-duty` / 平台 hard rules 承担，**Settings 不做额外权限开关或硬门槛**。

### 4.4 Skills

- 与 leader 相同的**统一 skill 仓库选择器**（名称、描述、创建者/更新时间；可勾选增删；`管理 skill 仓库` 跳 07 Skills 仓库）；
- **默认选中平台 skill `secretary-duty`**；可调整；不做推荐组合；
- skill 是建议不是硬规则；保存后只影响 secretary；与 leader/niuma 的 skills 互不继承；
- 若 `secretary-duty` 在仓库中被停用/删除：本区显示警告，不阻塞保存；下次启动不再注入（与全局 skill 规则一致）。

### 4.5 生命周期与操作

| 操作 | 控件 | 行为 |
|---|---|---|
| 启动 | 状态为 stopped 时显示 `启动秘书` | 启动秘书；状态变 `随行`/`工作中`；不改变 site |
| 停止 | 运行中显示 `停止秘书` | 停止秘书；状态 `已停止`；不删除 session/知识；老板房输入禁用（见 secretary.md）；不改变 site |
| 重启 | 运行中显示 `重启` | 重启 runtime 进程，resume 原 session（不切换 runtime 时）；状态回到运行态 |
| 重置会话 | `重置会话` → `再点一次确认重置`（quiet） | 确认后开启新 session，清空对话上下文；**不清个人长期知识/项目知识/配置/skills**；不改 site；不删除秘书 |
| 保存配置 | 页面底部 solid 主操作 `保存配置` | 校验 → 保存并审计；model/prompt/skills 下一次运行生效；runtime 切换则重启+新 session |

- `重置会话`：点击一次进入确认态（按钮文案 `再点一次确认重置`），下方只显示后果 `重置会清空对话上下文；长期知识文档保留。`；再点确认（或弹层 `重置会话` / `取消`）；不写长段解释；
- `停止`：单击直接执行（无确认弹层）；成功提示 `秘书已停止。`；历史对话保留，可随时启动；
- 保存反馈：`已保存。`；切换 runtime 时 `已保存；runtime 已切换，将开启新 session。`；启停 / 重置反馈 `秘书已启动。` / `秘书已停止。` / `会话已重置。`；
- 无相关动作时不显示警告 / 提示；警告只在对应控件旁出现一行（contextual）；
- 运行状态以实时状态为准；操作中 loading 且防重复；失败显示行内错误 + 重试，状态不错乱；
- 不能删除；如要清空，用「重置会话」；没有「新建秘书」/「多实例」入口；**仅当实例尚未创建秘书（升级数据）时**显示一次性 `创建秘书`（走与 onboarding 06 相同表单，见 [secretary.md](secretary.md) §6）。

### 4.6 状态矩阵（Secretary）

| 状态 | 触发 | 界面 | 可用操作 |
|---|---|---|---|
| 未创建（升级实例） | 无 secretary | `还没有秘书。` + `创建秘书`（一次性） | 创建（同一 06 流程，无跳过） |
| 正常 | 已创建 | 概览 + 字段回填 | 修改/保存/停止/重启/重置 |
| 工作中 | busy | 状态 `工作中` | 停止/重启/重置/修改（下一次生效） |
| 随行（idle） | idle | 状态 `随行` | 同上 |
| 休眠 | sleep | 状态 `休眠`；消息/@/会议可唤醒 | 同上 |
| 已停止 | stopped | 状态 `已停止` + `启动` | 启动/修改/重置 |
| 无响应 | stalled | 状态 `无响应` + 提示 | 重启/停止/查看日志指引 |
| 运行中改配置 | 修改字段 | 有未保存提示；保存后下一次运行生效 | 保存/重置 |
| 切换 runtime | 选择不同 runtime | 内联警告：重启 + 新 session | 保存/取消 |
| 保存中 | 提交 | 按钮 loading | — |
| 保存失败 | 接口失败 | 行内错误 + 重试；字段保留 | 重试/取消 |
| 重置确认 | 点重置会话 | 行内 `再点一次确认重置` + 一行后果提示 | 确认/取消 |
| 重置中 / 失败 | 提交 / 失败 | loading / 行内错误 + 重试 | — |
| 状态操作失败 | 启停/重启失败 | 行内错误 + 重试；状态仍为实际状态 | 重试 |
| 无可用 runtime | runtime 全不可用 | 保存禁用 + 指引（去 02/05） | 重新检测/取消 |

## 5. Agents section（仅 leader / niuma）

- 列所有 **leader / niuma** 的：头像名字、角色（leader / niuma · 角色）、状态、runtime、执行节点、数据目录；
- **不列出 secretary**（它在 03 Secretary，由专属 section 管理）；不提供 secretary 的新建/配置入口；
- 空态：`还没有 leader 或 niuma。`（引导去 Leader 页创建）；
- 行不可在此处编辑配置（只读总览；leader 配置走 Leader 配置页，niuma 走 Leader 配置 → 团队）；
- 数据目录只读展示：`~/.agent-groups/agents/<id>`（示例）。

## 6. 提示词 section

| 层 | 内容 | 编辑 |
|---|---|---|
| 平台介绍 | 产品固定介绍 | 只读 |
| leader 通用职责 | 全局 leader 角色通用职责 | 可编辑 |
| **secretary 通用职责（`role_secretary`）** | 全局 secretary 角色通用职责 | 可编辑（新增） |
| niuma 通用职责 | 全局 niuma 角色通用职责 | 可编辑 |

- 专属 prompt 不在本 section 编辑：leader 在 Leader 配置 → 提示词；secretary 在 03 Secretary；niuma 在其配置；
- 提示词分层顺序（secretary）：平台介绍 → `role_secretary` 通用职责 → Secretary 专属 system prompt → 选中的 skills（默认含 `secretary-duty`）→ 平台 hard rules；
- 保存后下一次运行生效；不改变历史；
- 只读平台层不可改坏；不提供「角色模板」应用。

## 7. 数据 section 与知识目录

- 数据目录只读展示；平台托管 git（可选）；
- **知识 / 记忆无 DB 表、无记忆管理 UI**：不新增「记忆条目」「boss 偏好条目」「open items」之类列表或表单；
- 知识是自由目录 + 纯文档（markdown 等），由 agent 通过 knowledge 工具读写；boss 在**项目页 → 知识库文件树**浏览项目知识；
- 目录说明（只读展示，帮助定位）：

  | 目录 | 内容 | 权限（文档） |
  |---|---|---|
  | `data/knowledge/agents/<agentId>/` | 各 agent 个人长期知识（secretary 也用它，如 open items / leader briefs） | owner 读写；boss 可读；其他 agent 默认不可读 |
  | `data/knowledge/boss/` | boss 偏好记忆（自由文档） | secretary 写；boss + 所有 leader 读；其他 agent 不写 |
  | `data/projects/<projectId>/knowledge/` | 项目长期知识 | 沿用项目成员权限 |
  | `data/projects/<projectId>/requirements/<requirementId>/board/` | 需求白板页（markdown 页；从 `data/boards/` 迁移的目标路径，白板按需求归属项目） | 沿用需求/项目权限 |

- 不存在 `data/knowledge/secretary/`；secretary 复用 `knowledge/agents/<secretaryId>/`；
- 不提供记忆条目的 CRUD UI；如需查看自由文档，走数据目录/只读文件浏览；项目知识文件走项目页文件树（见 [project-requirement.md](project-requirement.md)）；
- 聊天上下文仍归 runtime session；「重置会话」不清知识文件。

## 8. 其他分区（沿用）

- 访问：token 复制/刷新；刷新二次确认。
- Agent 运行时：依赖检测 / 版本 / 重新检测；未安装给指引，不自动安装。
- 执行节点：节点列表、添加、重命名、撤销（[nodes.md](nodes.md)）。
- Skills 仓库：统一列表 + 搜索 + 编辑弹窗；新增/编辑/停用/删除；删除后 agent 下次启动不再包含。
- 外观 / 语言、通知、关于：同原设置；关于里「重新查看引导」→ 8 步 onboarding（06 显示已创建只读）。

## 9. 状态矩阵（其他分区沿用）

| 区域 | 状态 | 表现 |
|---|---|---|
| 访问 | 正常 | 链接 + 按钮 |
| 访问 | token 刷新中 | 按钮 loading；旧链接立即失效 |
| runtime | 可用 | 绿色状态 + 版本 |
| runtime | 未安装/版本不支持 | 黄色/红色 + 指引 |
| runtime | 启动失败 | 错误详情 + 用户自行处理 |
| 外观 | 跟随系统/暗/亮 | 单选 |

## 10. 交互要求

### 10.1 入口 / 退出

- 顶栏设置图标 → 默认 01 访问；一级/关于等跳转按锚点；`#/settings/<section>` 深链直达（如 `#/settings/secretary`）；
- 从秘书 tab/老板房/无秘书创建入口 → 03 Secretary；
- 切分区走目录/分段（不刷新整页）；离开有未保存修改时确认；
- 退出/切页不改变任何 site；修改设置不改变 site。

### 10.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 保存 Secretary 配置（主） | 底部 `保存配置`（≥40px） | 校验、保存、审计；model/prompt/skills 下次生效；runtime 切换则重启+新 session |
| 启动 / 停止 / 重启 | `启动秘书` / `停止秘书` 等状态操作按钮 | 立即执行；重置为轻量确认；状态实时更新 |
| 重置会话 | `重置会话` → `再点一次确认重置`（或确认弹层） | 新 session；不清知识/配置/site |
| 修改 skills | 勾选列表项（整行可点） | 更新选中集；保存后生效 |
| 编辑 system prompt | 多行 textarea | 草稿保留在页内；保存后生效 |
| 切换 runtime | 下拉/单选 | 显示警告；保存时确认后重启 |
| 创建秘书（仅未创建） | `创建秘书` | 一次性创建流程 |
| 复制访问链接 / 刷新 token | 01 访问区按钮 | 复制；刷新需确认 |
| 添加/撤销节点 | 05 执行节点 | 见 [nodes.md](nodes.md) |
| 编辑通用职责 | 06 提示词 textarea + 保存 | 下次运行生效 |
| 打开知识目录说明 | 10 数据区只读列表 | 只读，不提供 CRUD |

- 没有「删除秘书」「新建秘书（已有秘书时）」「第二个秘书」入口；Agents 列表无 secretary 行；没有「记忆管理」入口。

### 10.3 菜单与快捷键

- `⌘K`：全局搜索（不搜索设置字段；与秘书入口无关）；
- 无设置专属快捷键；`Esc` 关闭确认弹层（不保存）；不提供「一键重置全部」快捷键；
- 表单 Enter 不意外提交（多行 textarea Enter 换行；保存用按钮/`⌘S` 可选）。

### 10.4 键盘与焦点

- 目录项可 Tab 聚焦 + Enter 切换；当前分区 `aria-current`；
- 表单字段 Tab 顺序与视觉一致；校验错误行内 + `aria-describedby`；保存失败 `role=alert`；
- 确认弹层：焦点移入、初始焦点在 `取消`（安全），Esc 取消，确认后焦点回触发按钮；
- 分区切换后焦点/滚动到该分区标题（深链直达）；操作 loading 用 `aria-busy`；
- 状态点/危险操作有明确文本，不仅靠颜色。

### 10.5 状态矩阵

见 §4.6（Secretary）与 §9（其他分区）。

### 10.6 过渡与自动跳转

- 分区切换即时，无整页刷新；深链滚动到分区；
- Secretary 保存成功 → 行内反馈 `已保存。`；切换 runtime 保存 → `已保存；runtime 已切换，将开启新 session。`，先提示、保存后重启 + 新 session，状态就地更新；
- 启动/停止/重启/重置成功 → 状态就地更新，不跳转；反馈 `秘书已启动。` / `秘书已停止。` / `会话已重置。`；
- 从未创建状态的 `创建秘书` 成功 → 可跳到 `#/secretary` 老板房（创建完成态后 `进入老板房`）或留在 Secretary；失败留原页；
- 设置页不触发会议自动跳转。

### 10.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 左侧目录（编号 + 标题）+ 右侧分区内容；Secretary 表单两列（短字段）/ 单列（prompt、skills） |
| 平板 721–1199 | 左目录可收窄；内容单列；skill 列表可滚动 |
| 手机 ≤720 | 顶部横向分段/下拉切换分区；单列表单；底部保存按钮固定；确认弹层底部化；深链定位到分区 |

- 手机与桌面功能一致：编辑/保存 Secretary、启停/重启/重置、修改通用职责、创建（未创建时）。

### 10.8 site 变化

- 打开设置、切分区、修改配置、重置会话、启停、重启：**不改变任何 site**；
- Secretary 的 site 只展示一次（身份行 `site: <label>`，= boss site），只读；无独立 Site 字段，不可在此手工改 site；
- 从未创建秘书的 `创建秘书` 成功：创建 boss room 并加入已有 leader room；boss 原 site 不变（打开创建流程不切）；secretary 跟随 boss；
- 聊天中在房间发消息才切 site（不在设置页发生）。

### 10.9 角色差异

- 仅 boss 有设置 UI；secretary 能力与 boss 同级（可经工具修改设置），审计 actor=secretary / delegatedBy=boss；UI 中不出现「以秘书身份」的入口；
- `提示词` 中四层（平台/leader/secretary/niuma）对应不同角色；修改通用职责只影响对应角色下一步运行；
- 无「只读给 leader/niuma」的登录界面（单一 boss UI）。

### 10.10 失败与重试

- 保存失败：行内错误 + 重试，保留字段与草稿；不部分生效；
- runtime 切换失败：停在原 runtime，错误提示 + 重试；旧 session 不丢；
- 启停/重启失败：错误 + 重试；显示实际状态；
- 重置会话失败：错误 + 重试；session 不清；
- 创建秘书失败：留原页，错误 + 重试；不产生半成品；
- runtime/skill 列表加载失败：区内错误 + 重试；不阻塞其他分区；
- 断网：顶部离线条；保存禁用/失败可重试；重连后重新拉取状态。

## 11. 文案

> 逐词 UI 文案以 [prototype-ui-spec.md](../ui-design/prototype-ui-spec.md) 与原型为准；这里只列本页必须保持的文案意图。

- section 标题：`Secretary`（title case；只传 `num` + `title`，不传 description；不写副标）。
- 身份行：`<name>` + 一个状态 Tag（`工作中` / `随行` / `已停止` 等）+ `site: <label>` 只读 chip；不写非状态 badge、角色 Tag、身份段落或 site 辅助说明。
- 字段：`名称` / `Runtime` / `Model` / `System prompt` / `Skills`；无可用 runtime 时 `没有可用 runtime，无法保存配置。`
- 条件提示（只在相关控件旁出现一行）：
  - 切换 runtime：`切换 runtime 会重启并开启新 session；旧 session 不能跨 runtime 恢复。`
  - 保存后：`保存后下一次运行生效。`
  - 重置确认：`重置会清空对话上下文；长期知识文档保留。`
- 操作：`保存配置` / `启动秘书` / `停止秘书` / `重置会话` → `再点一次确认重置`。
- 反馈：`已保存。` / `已保存；runtime 已切换，将开启新 session。` / `秘书已启动。` / `秘书已停止。` / `会话已重置。`
- 未创建：`还没有秘书。` / `创建秘书`
- 未保存离开：`有未保存的修改，离开将丢失。`
- 提示词：`平台介绍` / `leader 通用职责` / `secretary 通用职责` / `niuma 通用职责`
- 数据：`知识以文档形式保存在数据目录中，不提供记忆条目管理。`
- 通用失败：`保存失败，请重试。`

## 12. 验收标准

- 设置目录新增并排在 02 运行时之后、Agents 之前的 `Secretary` section；可深链 `#/settings/secretary`。
- 各 section 只有 `num` + 标题，不传 SectionHeader description，不写复述标题 / 字段的说明段；Secretary 身份行只有 name + 状态 + site chip，无额外 badge、身份段落、重复角色 Tag。
- Secretary 可配置 runtime / model / system prompt / skills（默认选中 `secretary-duty`，同一 skill picker）；Provider 仅在有 ≥2 个真实选项时显示，无只读 Site 字段；可启停/重启/重置会话；展示状态与 site；无新建/多实例/删除入口。
- Agents 列表只含 leader / niuma，不含 secretary。
- 提示词有 `secretary 通用职责`（role_secretary）；保存后下一次运行生效；切换 runtime 时只在字段旁显示「新 session」警告。
- 修改配置/重置会话/启停不改变 site、不清长期知识；重置会话只清对话上下文。
- 数据区说明知识目录，无 DB 记忆 UI；项目知识仍通过项目页知识库文件树浏览。
- 未创建秘书的升级实例可在 Secretary（与秘书 tab）走一次性创建。
- 手机与桌面一致；失败可重试，状态不错乱。
