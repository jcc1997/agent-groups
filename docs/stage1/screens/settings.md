# 设置页

- 页面 ID：`settings`（分区 `#/settings/<section>`）
- 版本：v2.0（2026-12-15，CR-003：新增 Secretary section、提示词增加 secretary 通用职责、知识目录说明、section 排序调整）
- 状态：初稿
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[secretary.md](secretary.md)、[leader-config.md](leader-config.md)、[nodes.md](nodes.md)、[project-requirement.md](project-requirement.md)

## 1. 目标

完成访问、runtime、**SECRETARY**、Agents 总览、提示词、Skills 仓库、外观等少量必要设置；不变成复杂后台。

## 2. 分区顺序（index）

左侧目录 / 手机分段（编号为目录序号）：

| # | 分区 | 说明 |
|---|---|---|
| 01 | 访问 | 访问链接、刷新 token |
| 02 | Agent 运行时 | DSH / Codex / Claude Code / Pi 状态与重新检测 |
| **03** | **SECRETARY** | **全局唯一秘书的 runtime / model / provider / prompt / skills / 状态 / site（新增）** |
| 04 | Agents | 所有 **leader / niuma**（不含 secretary）的状态、runtime、角色、执行节点、数据目录 |
| 05 | 执行节点 | 节点列表、添加/重命名/撤销（见 [nodes.md](nodes.md)） |
| 06 | 提示词 | 平台介绍（只读）、leader 通用职责、**secretary 通用职责**、niuma 通用职责 |
| 07 | Skills 仓库 | 统一仓库、新增/编辑/停用/删除 |
| 08 | 外观 / 语言 | 暗色、语言、PWA |
| 09 | 通知 | 浏览器通知权限 |
| 10 | 数据 | 数据目录、知识目录说明、平台托管 git |
| 11 | 关于 | 版本 / License / 仓库 / 重新查看引导 |

- 排序变更：**SECRETARY 紧随「Agent 运行时」之后、Agents 之前**（它是全局单例，不是 Agents 普通列表的一员）；其余相对顺序不变。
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
│  ├─ 概览：Old Humpy · Secretary · 全局唯一 · 状态 · site
│  ├─ 运行：Runtime / 模型 / Provider / 执行节点
│  ├─ 提示词：平台介绍(只读) / secretary 通用职责(只读，去 06 编辑) / 专属 system prompt(可编辑)
│  ├─ Skills：与 leader 相同的统一列表；默认选中 secretary-duty
│  ├─ 生命周期：[启动/停止/重启] [重置会话]（不可删除）
│  └─ 保存
├─ 04 Agents（leader / niuma，不含 secretary）
├─ 05 执行节点
├─ 06 提示词（平台介绍 / leader / secretary / niuma 通用职责）
├─ 07 Skills 仓库
├─ 08 外观 / 语言
├─ 09 通知
├─ 10 数据（数据目录 / 知识目录 / 平台托管 git）
├─ 11 关于（版本 / License / 仓库 / 重新查看引导）
```

## 4. Secretary section

> 全局唯一、一等 agent（role=secretary）；不是 leader、不是 niuma；不进入 Agents 普通列表；**没有新建 / 多实例 / 删除入口**。

### 4.1 概览

- 标题：`SECRETARY`；展示名 **`<secretary.name>`（默认 `Old Humpy`）** + `Secretary` / 「秘书」角色 + `全局唯一` 标签；名称可编辑/refresh（见 [28](../28-agent-naming.md)）；
- 状态：`工作中`（running/busy）/ `随行`（idle）/ `休眠`（sleeping）/ `已停止`（stopped）/ `无响应`（error/stalled），带状态点；
- **site**：`site: <当前 label>`（实时 = boss site）；辅助文案 `秘书始终与 boss 同步 site；被派去其他房间办事不改变 site。`；
- 会话：最近一次重置时间 / 会话状态（可选展示）；`重置会话` 入口；
- 没有：删除按钮、新建第二个按钮、多实例列表、Agent 普通列表跳转。

### 4.2 运行配置

| 字段 | 必填 | 说明 |
|---|---|---|
| 名称 | 否 | 展示名；默认 `Old Humpy`；可编辑，refresh 用统一生成器换名；不改 role/id/site/审计 |
| Runtime | 是 | 只列就绪 runtime（DSH / Codex / Claude Code / Pi）；默认当前值；无可用 runtime 时禁用保存并给指引 |
| 模型 | 否 | 所选 runtime 下可用模型；默认「runtime 默认」 |
| Provider | 条件 | 仅当 runtime 需要显式配置时显示；默认继承，可覆盖 |
| 执行节点 | 否 | 默认自动/本地；按 v1 M6 分布式执行能力可选在线节点；无节点/离线时提示 |

- **切换 runtime**：内联警告 `切换 runtime 会重启秘书并开启新 session；旧 session 不能跨 runtime 恢复。`；保存时确认（轻量确认）后执行重启 + 新 session；
- 修改 **model / provider / system prompt / skills**：保存后**下一次运行生效**（不打断当前正在进行的回复；不改变历史）；
- 修改执行节点：按 M6 规则重启生效（离线节点不可选）；
- 保存前若有未保存修改：顶部/底部提示 `有未保存的修改`；离开确认。

### 4.3 提示词（分层展示）

| 层 | 来源 | 可编辑 | 说明 |
|---|---|---|---|
| 平台介绍 | 产品固定 | 否 | 只读展示 |
| secretary 通用职责（`role_secretary`） | 全局配置 | 全局 | 只读展示；`去 提示词 编辑` → 设置 → 06 提示词 |
| 专属 system prompt | boss 配置（本 section） | 是 | 多行文本；预填默认 secretary prompt；字数提示 |
| 选中的 Skills | Skills 仓库 | 本 section 勾选 | 默认含 `secretary-duty`；注入由 runtime 决定 |
| 平台 hard rules | 产品固定 | 否 | 只读（不在本页编辑） |

- 不提供「角色模板」字段/「重新应用角色模板」；
- 保存前提示影响：下一次对话/start 生效，不改变历史；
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
| 启动 | 状态为 stopped 时显示 `启动` | 启动秘书；状态变 `随行`/`工作中`；不改变 site |
| 停止 | 运行中显示 `停止` | 停止秘书；状态 `已停止`；不删除 session/知识；老板房输入禁用（见 secretary.md）；不改变 site |
| 重启 | 运行中显示 `重启` | 重启 runtime 进程，resume 原 session（不切换 runtime 时）；状态回到运行态 |
| 重置会话 | `重置会话` | 确认后开启新 session，清空对话上下文；**不清个人长期知识/项目知识/配置/skills**；不改 site；不删除秘书 |
| 保存配置 | 页面底部 `保存` | 校验 → 保存并审计；model/prompt/skills 下一次运行生效；runtime 切换则重启+新 session |

- `重置会话` 确认文案：`重置后会开启新 session，当前对话上下文清空；个人长期知识、项目知识与配置保持不变。` → 确认按钮 `重置会话` / `取消`；
- `停止` 确认文案：`停止后秘书不再响应；历史对话保留，可随时启动。`（可轻量确认；不强制）；
- 运行状态以实时状态为准；操作中 loading 且防重复；失败显示行内错误 + 重试，状态不错乱；
- 不能删除；如要清空，用「重置会话」；没有「新建秘书」/「多实例」入口；**仅当实例尚未创建秘书（升级数据）时**显示一次性 `创建秘书`（走与 onboarding 06 相同表单，见 [secretary.md](secretary.md) §6）。

### 4.6 状态矩阵（SECRETARY）

| 状态 | 触发 | 界面 | 可用操作 |
|---|---|---|---|
| 未创建（升级实例） | 无 secretary | `尚未创建秘书` + `创建秘书`（一次性） | 创建（同一 06 流程，无跳过） |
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
| 重置确认 | 点重置会话 | 确认弹层 | 确认/取消 |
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
- 提示词分层顺序（secretary）：平台介绍 → `role_secretary` 通用职责 → SECRETARY 专属 system prompt → 选中的 skills（默认含 `secretary-duty`）→ 平台 hard rules；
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
| 保存 SECRETARY 配置（主） | 底部 `保存`（≥40px） | 校验、保存、审计；model/prompt/skills 下次生效；runtime 切换则重启+新 session |
| 启动 / 停止 / 重启 | 状态操作按钮 | 立即执行（停止/重置有轻量确认）；状态实时更新 |
| 重置会话 | `重置会话` → 确认弹层 | 新 session；不清知识/配置/site |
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

见 §4.6（SECRETARY）与 §9（其他分区）。

### 10.6 过渡与自动跳转

- 分区切换即时，无整页刷新；深链滚动到分区；
- SECRETARY 保存成功 → toast `已保存，下一次运行生效。`；切换 runtime 保存 → 先提示、保存后重启 + 新 session，状态就地更新；
- 启动/停止/重启/重置成功 → 状态就地更新，不跳转；
- 从未创建状态的 `创建秘书` 成功 → 可跳到 `#/secretary` 老板房（创建完成态后 `进入老板房`）或留在 SECRETARY；失败留原页；
- 设置页不触发会议自动跳转。

### 10.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 左侧目录（编号 + 标题）+ 右侧分区内容；SECRETARY 表单两列（短字段）/ 单列（prompt、skills） |
| 平板 721–1199 | 左目录可收窄；内容单列；skill 列表可滚动 |
| 手机 ≤720 | 顶部横向分段/下拉切换分区；单列表单；底部保存按钮固定；确认弹层底部化；深链定位到分区 |

- 手机与桌面功能一致：编辑/保存 SECRETARY、启停/重启/重置、修改通用职责、创建（未创建时）。

### 10.8 site 变化

- 打开设置、切分区、修改配置、重置会话、启停、重启：**不改变任何 site**；
- SECRETARY 的 site 是展示值（= boss site），只读；不可在此手工改 site；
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

- SECRETARY 标题：`SECRETARY`，副标 `Old Humpy · 全局唯一 · BOSS 的幕僚长`；名称可编辑/refresh
- site：`site: <label>`、`秘书始终与 boss 同步 site；被派去其他房间办事不改变 site。`
- 保存：`已保存，下一次运行生效。`；未保存：`有未保存的修改，离开将丢失。`
- 切换 runtime：`切换 runtime 会重启秘书并开启新 session；旧 session 不能跨 runtime 恢复。`
- 重置会话：`重置后会开启新 session，当前对话上下文清空；个人长期知识、项目知识与配置保持不变。`
- 停止：`停止后秘书不再响应；历史对话保留，可随时启动。`
- 未创建：`尚未创建秘书` / `创建秘书`
- 无 runtime：`没有可用 runtime，无法保存配置。`
- 提示词：`平台介绍` / `leader 通用职责` / `secretary 通用职责` / `niuma 通用职责`
- 数据：`知识以文档形式保存在数据目录中，不提供记忆条目管理。`
- 通用：`配置已保存`、`保存失败，请重试。`

## 12. 验收标准

- 设置目录新增并排在 02 运行时之后、Agents 之前的 `Secretary` section；可深链 `#/settings/secretary`。
- SECRETARY 可配置 runtime / model / provider / system prompt / skills（默认选中 `secretary-duty`，同一 skill picker）；可启停/重启/重置会话；展示状态与 site；无新建/多实例/删除入口。
- Agents 列表只含 leader / niuma，不含 secretary。
- 提示词有 `secretary 通用职责`（role_secretary）；分层与「下次运行生效」提示清楚；切换 runtime 有「新 session」警告。
- 修改配置/重置会话/启停不改变 site、不清长期知识；重置会话只清对话上下文。
- 数据区说明知识目录，无 DB 记忆 UI；项目知识仍通过项目页知识库文件树浏览。
- 未创建秘书的升级实例可在 SECRETARY（与秘书 tab）走一次性创建。
- 手机与桌面一致；失败可重试，状态不错乱。
