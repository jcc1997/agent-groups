# 执行节点（Nodes）

- 页面 ID：`settings/nodes`
- 路由：`#/settings/nodes`
- 版本：v2.1（2026-12-15，CR-003：秘书节点选择 / 无节点与 onboarding 06 的关系 / 交互要求补齐）
- 状态：已确认方向，待原型
- 关联：[25-distributed-execution.md](../25-distributed-execution.md)、[CR-003](../../changes/CR-003-secretary-role.md)、[settings.md](settings.md)、[onboarding.md](onboarding.md)

## 1. 目标

boss 能查看和接入执行机器，知道每台机器是否在线、能跑哪些 runtime，以及如何添加/撤销。**secretary 与 leader/niuma 一样运行在执行节点上**，其节点在 Settings → SECRETARY 选择（默认自动/本地；M6 后可选在线节点）。

## 2. 入口

- 设置 → 执行节点（`#/settings/nodes`）；
- 首次 onboarding 05「接入当前设备为执行节点」；
- 创建 leader / niuma / 配置 SECRETARY 的 Node 选择器旁「管理节点」链接。

## 3. 结构

```
设置
├─ 执行节点
│  ├─ 节点列表
│  │  ├─ 名称 / online · recently lost · offline · revoked
│  │  ├─ 平台 / arch / daemon 版本
│  │  ├─ runtime + 版本
│  │  ├─ workspace root
│  │  ├─ idle 超时
│  │  └─ 当前 agent 数（含 secretary）/ 最近心跳
│  ├─ [＋ 添加节点] [重命名] [撤销]
│  └─ 空状态：添加节点命令
```

## 4. 添加节点

点击「添加节点」打开对话框：

- 节点名称（默认 hostname）；
- 一次性 join token；
- 命令：
  ```
  ag node join --hub https://... --token <token> --name mac-laptop
  ```
- 复制按钮；
- 状态：等待连接 / 已连接；
- token 过期/一次性语义；
- 手机/桌面均可查看与复制（添加流程按原样）。

## 5. 节点行

- 名称可改；
- 状态点 + 文案（online / recently lost / offline / revoked）；
- runtime 能力（只列可用）；
- 最近心跳；
- 当前 agent 数（含 secretary，若在该节点）；
- 操作：重命名、撤销。

## 6. 撤销

二次确认：

> 撤销后该节点上的运行中 agent 会停止；未投递消息保留在 Hub，不会自动迁移到其他节点。

- 若 secretary 在该节点上：撤销后 secretary 停止；可在 Settings → SECRETARY 改选其他节点（或自动/本地）后启动；未投递消息保留，不会自动迁移；
- leader/niuma 同理；不会自动迁移。

## 7. 无节点 / 节点不可用

- 空态：引导运行 `ag node join ...`；也可从 onboarding 05 接入或添加节点；
- **不允许创建/启动任何 agent（含 secretary）**，当没有任何就绪 runtime 时；
- onboarding 05 可跳过，但 **06 创建秘书是必选**：若没有就绪 runtime/节点，06 阻塞并提示 `没有可用 runtime，无法创建秘书。`，提供 `返回 05 接入节点` / `重新检测`；**不能跳过 06**；
- 已有节点但 offline/recently_lost：不可新建/启动；secretary 若在其上则显示不可用，需恢复或改节点。

## 8. 状态矩阵

| 状态 | 界面 | 可用操作 |
|---|---|---|
| online | 绿点，可创建/启动 agent | 添加/重命名/撤销 |
| recently_lost | 黄点，暂时不可新建，等待恢复 | 查看/重命名/撤销 |
| offline | 灰点，agent 显示 offline，消息排队 | 查看/重命名/撤销 |
| revoked | 红色/禁用，不可重连 | 查看 |
| 载入 | 节点骨架 | 等待 |
| 加载失败 | 错误块 + 重试 | 重试 |
| 空 | 无节点 | 添加节点（命令/join token）；onboarding 05 接入 |
| 添加中 | 打开添加对话框 | 生成 token/命令、复制、等待连接 |
| token 过期 | 等待超时/过期 | 重新生成 |
| 撤销确认 | 点撤销 | 确认弹层；确认后节点 revoked，运行中 agent 停止 |
| 重命名失败 / 撤销失败 | 接口失败 | 行内错误 + 重试；状态不假变 |

## 9. 交互要求

### 9.1 入口 / 退出

- **进入**：设置 → 执行节点；`#/settings/nodes`；onboarding 05；创建 leader/niuma 的 Node 选择器旁 `管理节点`；Settings → SECRETARY 的节点选择旁 `管理节点`；
- **退出**：切设置分区/返回设置；手机返回；
- 打开/关闭节点页、添加/重命名/撤销节点：**不改变任何 site**（节点是运行位置，不是 site/room）；
- 撤销/离线可能使 agent 停止，但不改变 site 值；恢复后仍按持久化的 site。

### 9.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 添加节点（主） | `＋ 添加节点` | 打开对话框，生成 join token + 命令 |
| 复制命令 / token | 复制按钮 | 复制并提示已复制 |
| 重命名 | 节点行 `重命名` | 行内/弹层编辑；保存 |
| 撤销（危险） | 节点行 `撤销` → 确认弹层 `确认撤销` | 节点 revoked；运行中 agent 停止 |
| 重新生成 token | 添加对话框 `重新生成` | 旧 token 失效，新 token/命令替换 |
| 重试 | 错误块 `重试` | 重新加载 |

- 节点行整行可展开看详情；重命名/撤销按钮 ≥32px；危险操作用危险色；
- 无「迁移 agent」按钮；无「批量撤销」；无删除节点历史。

### 9.3 菜单与快捷键

- `⌘K` 全局搜索（不搜节点；与秘书入口无关）；
- 无节点专属快捷键；`Esc` 关闭添加/确认弹层；Enter 在名称输入提交重命名；
- 不设删除/撤销快捷键。

### 9.4 键盘与焦点

- 节点列表可 Tab 聚焦；操作按钮可 Tab 到达；焦点环明显；
- 添加对话框：focus trap、自动聚焦名称或复制按钮；token 一次性展示；Esc 关闭；复制成功 `role=status`；
- 撤销确认：初始焦点 `取消`（安全默认）、Esc 取消、确认后焦点回节点行；
- 错误 `role=alert`；状态点附文字；loading `aria-busy`。

### 9.5 状态矩阵

见 §8。

### 9.6 过渡与自动跳转

- 添加节点：等待连接 → 已连接（心跳到达）自动更新为 online，不要求刷新；不自动关闭对话框（让用户看到成功并可关闭）；
- 撤销成功 → 节点行就地变 revoked + 该节点 agent 状态更新；不跳转；
- onboarding 05 接入成功 → 主按钮变 `继续`（不自动跳）；
- 节点离线/恢复 → 行内状态与 agent 状态实时更新；
- 无自动跳转；若在 SECRETARY 配置时选到不可用节点，保存前提示。

### 9.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 设置左目录 + 右侧节点列表（每节点一块/行）；添加对话框居中 |
| 平板 721–1199 | 节点列表单列；对话框自适应 |
| 手机 ≤720 | 设置分段；节点卡片式；命令可横向滚动 + 复制按钮；添加为全屏/底部弹层；撤销确认底部化 |

### 9.8 site 变化

- 节点相关操作（添加/重命名/撤销/心跳/离线）**不改变 site**；
- site 是 room（currentRoomId），节点是运行机器，两者无关；
- 撤销导致 agent 停止不会清 site；恢复后继续原 site；
- 新建 agent 默认 site 由 room 规则决定（leader→其 leader room，niuma→office room，secretary 跟随 boss）。

### 9.9 角色差异

- 仅 boss 有节点管理 UI；secretary 能力与 boss 同级（可经工具管理节点，审计 actor=secretary/delegatedBy=boss）；
- secretary 节点：Settings → SECRETARY 的「执行节点」字段（默认自动/本地，M6 后可选择在线节点）；切换节点按 M6 规则重启；无独立节点池；
- leader/niuma：创建时选 Node，之后只读；可在 Settings 看到其节点。
- 不在节点页单独为 secretary 建入口；节点页只显示「当前 agent 数（含 secretary）」。

### 9.10 失败与重试

- 加载失败：错误块 + 重试；
- 添加 token 过期/等待连接超时：明确提示 + 重新生成；
- 复制失败：保留 token 文本可手动复制；
- 重命名/撤销失败：行内错误 + 重试；状态不假变（撤销失败则仍 online）；
- 节点离线：显示 offline，agent 消息排队，不丢；恢复后投递；
- 无节点/无可用 runtime：禁用创建，给「添加节点 / 返回 onboarding 05」路径，不阻塞页面其他部分。

## 10. 文案

- 空：`还没有执行节点。` + 添加节点命令
- 撤销确认：`撤销后该节点上的运行中 agent 会停止；未投递消息保留在 Hub，不会自动迁移到其他节点。`
- token：`一次性 join token；仅显示一次，过期后重新生成。`
- 无节点：`没有可用执行节点，暂时不能创建或启动 agent。`
- 状态：`在线`、`最近失联`、`离线`、`已撤销`
- 错误：`节点加载失败，请重试。`、`撤销失败，请重试。`、`重命名失败，请重试。`

## 11. 验收

- 能生成 join token 并在目标机器接入；能看清节点能力（含当前 agent 数、secretary 是否在节点上）；能重命名/撤销节点；没有节点时有明确指引。
- 无节点/无就绪 runtime 时 onboarding 06 不能创建秘书也不能跳过，可回 05；已有秘书可在 Settings 选节点。
- 节点操作不改变 site；撤销不自动迁移 agent；secretary 节点可在 Settings → SECRETARY 配置。
- 手机与桌面功能一致；错误可重试。
