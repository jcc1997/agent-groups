# 对象模型与生命周期（v1.0）

- 状态：初稿，补齐 PRD 的基础对象定义
- 目的：统一 Project / Requirement / Task / Room / Message / Agent / Notification / Evidence / Whiteboard 的创建、状态、归档、删除、权限和关联
- 原则：boss 看到的是少而稳定的对象；leader/niuma 在内部处理细节；所有对象可追溯，不物理删除

## 0. 总原则

1. **软归档优先**：项目、需求、agent、room 不做物理删除，只归档；数据保留，可导出。
2. **父子级联**：项目归档 → 需求只读；需求关闭 → 白板只读；leader 归档 → 房间只读。
3. **状态单向为主**：除明确允许的重开外，不做任意状态跳转。
4. **boss 只操作少量对象**：Project、Requirement（有限决策）、Leader、Approval、Acceptance；Task 不直接暴露给 boss。
5. **agent 不直接改状态机**：leader/niuma 通过平台工具申请/推进，平台校验。
6. **所有对象有 `created_at` / `updated_at` / `created_by`**；更新有版本号供冲突检测。

## 1. Project

| 项 | 定义 |
|---|---|
| 归属 | 无父对象 |
| 字段 | id、name、description、color、status、created_at、updated_at |
| 创建 | boss 在 UI 创建，或 CLI 初始化 |
| 编辑 | boss 可改 name/description/color |
| 状态 | `active` → `archived` |
| 归档条件 | 无进行中需求；无运行中 leader/niuma；用户确认 |
| 归档后 | 只读；不出现在默认项目列表；可从归档恢复（后续） |
| 删除 | 不提供；数据保留 |
| 关联 | requirements、knowledge、whiteboards（通过 requirement） |

**状态转换**

```
active --归档--> archived
archived --恢复--> active（后续）
```

## 2. Requirement

| 项 | 定义 |
|---|---|
| 归属 | 一个 Project |
| 字段 | id、project_id、title、goal、criteria、constraints、status、acceptance_round、created_at、updated_at |
| 创建 | leader 创建（草稿）；boss 可见 |
| 编辑 | leader 可改；boss 不直接编辑内容 |
| 状态 | `draft` → `open` → `accepting` → `accepted` / `rejected` → `closed`；可 `cancelled` |
| boss 决策 | 接收验收（通过/打回）、取消需求、重开已关闭需求（需明确确认） |
| 关闭 | 验收通过 → `accepted` → `closed` |
| 取消 | boss 可取消；leader 可申请取消 |
| 归档 | 随项目归档；不单独物理删除 |
| 关联 | tasks、whiteboard、acceptance、evidence |

**状态转换**

```
draft --leader 提交--> open
open --leader 提交验收--> accepting
accepting --boss 通过--> accepted --> closed
accepting --boss 打回--> open
open/draft --boss 取消--> cancelled
closed --boss 重开--> open（明确确认，保留历史验收）
```

**规则**

- `accepting` 时 leader 不能改验收标准；boss 打回后退回 `open`。
- 同一需求只有一块白板；需求关闭 → 白板只读。
- 验收多轮：`acceptance_round` 递增，历史轮次保留。
- 取消需求不删除白板/证据，只读保留。

## 3. Task

| 项 | 定义 |
|---|---|
| 归属 | 一个 Requirement；由 leader 派给 niuma |
| 字段 | id、requirement_id、title、status、owner_agent_id、depends_on、created_at、updated_at |
| 创建/编辑 | leader/niuma 通过平台工具；boss UI 不直接创建 |
| 状态 | `backlog` → `in_progress` → `blocked` → `done`；可 `cancelled` |
| boss 可见 | **可以查看**：项目/需求详情里展示任务列表与状态，只读 |
| 归档 | 需求关闭后随需求只读 |
| 删除 | 不物理删除；取消保留 |

**规则**

- 一个任务最多一个 owner（niuma）。
- `blocked` 必须有原因和下一步。
- 任务完成不等于验收通过；验收由 leader 汇总后提交 boss。

## 4. Room

| 项 | 定义 |
|---|---|
| 类型 | direct（直聊）、meeting（会议）、acceptance（验收） |
| 归属 | leader；meeting/acceptance 可关联 requirement |
| 字段 | id、type、leader_id、requirement_id、status、members、created_at、closed_at |
| 创建 | direct 随 leader；meeting/acceptance 由 leader 发起 |
| 状态 | `open` → `closed` / `cancelled` |
| 关闭 | leader 结束；验收通过/打回后关闭 |
| boss 操作 | 发言、审批、验收、验收卡操作；会议结束由 leader/agent 触发，当前 boss UI 不暴露结束入口 |
| 归档 | 随 leader/需求归档；历史消息保留 |
| 删除 | 不提供 |

**规则**

- 房间是交互载体；会议/验收不是表单。
- 房间关闭后只读；可在归档中查看。
- direct 房间常驻，不因会议结束关闭。

## 5. Message

| 项 | 定义 |
|---|---|
| 归属 | 一个 Room |
| 类型 | boss / leader / niuma / system / card（审批、结论、证据） |
| 字段 | id、room_id、sender、type、text、attachments、created_at、status |
| 状态 | `sending` → `sent` → `failed`；失败可重试 |
| 编辑/删除 | 不提供编辑；不提供删除历史；敏感信息靠 token/数据目录保护 |
| 附件 | 文件/图片/链接；大小和类型限制 |
| 关联 | 可引用白板块 `[[白板#page#^id]]` |

**规则**

- 聊天是过程，不自动写入白板；leader 明确沉淀才进白板。
- 失败消息保留在本地，可重试；不静默丢失。

## 6. Agent（leader / niuma）

| 项 | 定义 |
|---|---|
| 类型 | leader / niuma |
| 字段 | id（slug，如 `brave-otter`）、type、name（展示名 `Brave Otter`）、runtime、model、status、config、created_at、updated_at、archived_at |
| 创建 | leader 由 boss 创建；niuma 由 leader 创建（受 max_niuma 限制） |
| 状态 | `idle` / `busy` / `stalled` / `stopped` / `error` / `archived` |
| 启停 | boss 可停 leader；leader 可停 niuma；恢复需 runtime 可用 |
| 归档 | 无待办、无运行中任务；归档后房间只读 |
| 替换 | leader 替换：旧 leader 归档，新 leader 继承未完成需求/白板 |
| 删除 | 不提供物理删除 |
| 配置 | runtime、model、role template、prompt、skills、tools、permissions、max_niuma、language、project scope |
| 关联 | rooms、niuma、requirements、whiteboard edits |

**规则**

- 一个 leader 最多一个待 boss 处理的 pending item（MVP 约束，后续可评估）。
- 一个 leader 最多 N 个 niuma（配置项，默认 5）。
- niuma 故障不直接打扰 boss；leader 汇总后告知/审批。
- agent 配置变更写审计；下一次对话生效。

## 7. Notification

| 项 | 定义 |
|---|---|
| 类型 | meeting / acceptance / approval / notice / system |
| 字段 | id、type、leader_id、title、body、read_at、created_at、deep_link |
| 创建 | 平台事件产生 |
| 状态 | `unread` → `read` |
| 删除 | 不提供；可按时间归档 |
| 渠道 | Leader 列表未读点/红标签；直聊消息状态；无通知中心 |
| 规则 | 不做独立通知对象；未读从消息派生；审批/知会是直聊消息 |

## 8. Evidence / Artifact

| 项 | 定义 |
|---|---|
| 归属 | 验收轮次 / 需求 |
| 类型 | link / file / commit / screenshot / report |
| 字段 | id、requirement_id、acceptance_round、type、title、uri、size、created_at、status |
| 状态 | `draft` → `submitted` → `accepted` / `rejected`；过期 `expired` |
| 创建 | leader/niuma 提交验收时上传/引用 |
| boss 操作 | 查看、预览、作为通过/打回依据 |
| 删除 | 不物理删除；验收关闭后保留 |
| 规则 | 证据必须可定位（链接/文件/commit）；服务地址需标明有效期 |

## 9. Whiteboard / Page / Block

| 项 | 定义 |
|---|---|
| 归属 | 一个 Requirement；所有会议共享 |
| 字段 | board_id、requirement_id、page_id、block_id、title、order、content、updated_at |
| 创建 | 平台随需求创建 board；leader/niuma 创建页/块 |
| 页状态 | `active` / `archived`（需求关闭时只读） |
| 块状态 | `active` / deleted（软删除）/ referenced |
| boss 操作 | 切页、简单文本编辑、复制引用 |
| agent 操作 | 页 CRUD、块 CRUD、局部写 |
| 删除 | 页/块软删除；引用提示失效；需求关闭只读 |
| 规则 | 会议不锁定白板；远程更新自动同步；同块编辑冲突行内提示 |

## 10. 权限矩阵

| 对象/动作 | boss | leader | niuma | system |
|---|---|---|---|---|
| Project 创建/编辑/归档 | ✓ | — | — | — |
| Requirement 创建/编辑 | — | ✓ | — | — |
| Requirement 取消/重开 | ✓ | 申请 | — | — |
| Task 创建/推进 | 只读查看 | ✓ | ✓（被分配） | — |
| Room 创建/结束 | 结束会议/验收 | ✓ | — | — |
| Agent 创建 leader | ✓ | — | — | — |
| Agent 创建 niuma | — | ✓ | — | — |
| Agent 配置 | 可看/可改 leader | 可改 niuma | — | — |
| Whiteboard 页管理 | 切页 | ✓ | ✓ | — |
| Whiteboard 文本编辑 | 简单文本 | ✓ | ✓ | — |
| Notification | 读 | 产生 | 产生 | 产生 |
| Evidence | 查看/裁决 | 提交 | 提交 | — |

## 11. 级联与不变量

- Project 归档 → Requirement 只读 → Whiteboard 只读；Leader/Room 只读。
- Requirement 关闭 → Whiteboard 只读；Meeting 可继续但不能再改白板。
- Leader 归档 → 其 Room 只读；未完成需求需先转交/关闭。
- niuma 归档 → 其 Task 需转交/取消。
- 页删除 → 块引用失效提示；不静默丢引用。
- 任何对象不物理删除；归档保留可导出。
- 所有写操作带版本号；冲突不静默覆盖。

## 12. 待定

1. Requirement 是否允许 boss 直接创建（当前：leader 创建，boss 决策）。
2. 已关闭需求重开是否保留旧验收轮次（当前：保留）。
3. Agent 替换是否支持跨 runtime（当前：允许，新 leader 重新接管）。
4. ~~Task 是否需要在 boss UI 有只读进展视图~~：已确认需要，boss 可只读查看任务列表。
5. 通知模块不进入 1.0；未读只从消息派生。
