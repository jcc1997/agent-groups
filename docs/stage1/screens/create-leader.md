# 创建 leader

- 页面 ID：`create-leader`
- 版本：v2.1（2026-12-15，CR-003：新 leader room 自动含 secretary；交互要求补齐）
- 状态：初稿
- 关联：[CR-003](../../changes/CR-003-secretary-role.md)、[onboarding.md](onboarding.md) §7（07）、[leaders.md](leaders.md)、[leader-config.md](leader-config.md)、[team.md](team.md)

## 1. 目标

boss 创建一个新的 AI 管理者，并完成必要的运行配置；不是只填名字和 runtime。

> 首次 setup（onboarding 07）使用最小版：仅名称（可 refresh 自动生成）、专属 prompt、runtime；skills/权限等使用默认，且可跳过。详见 [`onboarding.md`](onboarding.md) §7。

> 创建 leader 前，onboarding 06 必须已经创建好秘书（全局唯一）。新建 leader 的 **Leader 房间（leader room）自动包含 boss + 新 leader + secretary**；secretary 也会自动被加入既有 leader room（创建秘书时处理）。

## 2. 入口

- Leader 页右上角「＋ 创建 leader」；
- 首次引导 07（基础字段，可跳过）；
- 设置/项目页的相关入口（后续）。

## 3. 表单字段

| 字段 | 必填 | 类型 | 说明 |
|---|---|---|---|
| 名字 | 否 | 文本 | 打开时自动生成展示名（如 `Brave Alice`；词库=形容词+人名，见 [28](../28-agent-naming.md)）；右侧 refresh 重新生成；也可手动改；留空由系统兜底生成 |
| slug / id | 自动 | 文本 | 系统生成的唯一标识（如 `brave-alice`），不可改；用于 URL/API/目录 |
| 执行节点 | 是 | 选择 | 先选 Node；只有一个在线 Node 时默认选中 |
| runtime | 是 | 选择 | 只能是所选 Node 上可用的 runtime |
| 模型 | 否 | 选择 | 该 runtime 下可用模型；默认「runtime 默认」 |
| 专属 prompt | 否 | 文本 | 写给该 leader 的偏好/汇报方式；创建时预填默认提示，可编辑 |
| 默认项目 | 否 | 选择 | 该 leader 的首个项目；可空 |
| Skills | 否 | 多选 | 从统一 skill 仓库选择；默认选中平台默认项，人可增删；不做推荐组合（`secretary-duty` 默认只在 SECRETARY 选中，不默认给 leader） |
| 最多下属数 | 否 | 数字 | 默认 5；平台软限制 |
| 工作语言 | 否 | 选择 | 中文 / English；影响汇报语言 |
| 允许创建 niuma | 否 | 开关 | 默认开 |
| 越界操作需审批 | 否 | 开关 | 默认开 |
| 头像颜色 | 否 | 选择 | 视觉标识 |

- 不在此表单配置：site（由 room 规则决定）、secretary、node 的加入/撤销；
- 成员关系提示（创建前只读展示）：`创建后自动建立 Leader 房间：你 · Secretary · <新 leader>；填写默认项目后，创建项目时回填 defaultProjectId`。

## 4. 布局

```
创建 leader
├─ 基本信息：名字、执行节点、runtime、模型
├─ 工作方式：默认项目、最多下属数、工作语言
├─ Skills：默认选中项 + 可增删（来自统一仓库）
├─ 权限：创建 niuma、越界审批
├─ 外观：头像颜色
├─ 补充说明：创建后 leader 房间成员 = 你 · Secretary · 新 leader
└─ [取消] [创建]
```

## 5. 状态矩阵

| 状态 | 触发 | 界面 |
|---|---|---|
| 默认 | 打开 | 空表单，名字可留空由系统生成；runtime 默认首个可用 |
| runtime 不可用 | 选中缺失 runtime | 字段禁用 + 提示 |
| 无可用 runtime | 全不可用 | 创建按钮禁用 + 指引（去设置/节点） |
| 校验失败 | 名字过长/非法字符/下属数非法 | 行内错误 |
| 提交中 | 创建请求 | 按钮 loading、防重复 |
| 成功 | 创建完成 | 关闭并进入新 leader 的 Leader 房间（或列表选中新 leader）；新 leader 默认 site = 其 leader room |
| 失败 | 错误 | 行内错误 + 重试；不产生半成品 |

## 6. 交互要求

### 6.1 入口 / 退出

- **进入**：Leader 页右上角 `＋ 创建 leader`（弹层/对话框）；onboarding 07 的最简表单；未来设置/项目页入口；
- **退出**：`取消` / Esc / 点遮罩（有输入时轻量确认 `放弃创建？`）；创建成功后关闭；手机为全屏页/底部弹层；
- 打开、取消、创建过程均**不改变 site**（不召回任何 leader）；创建成功也不改变 boss site；
- 关闭后回到 Leader 页；创建成功 → 新 leader 出现在列表、Leader 房间含 secretary。

### 6.2 主 / 次操作与命中区

| 操作 | 控件 / 命中区 | 行为 |
|---|---|---|
| 创建（主） | 底部 `创建`（≥44px） | 校验 → 提交；成功关闭并选中新 leader |
| 取消（次） | `取消` / Esc / 遮罩 | 关闭；有输入时确认放弃 |
| 重新生成名字 | 名字旁 refresh 按钮（≥32px，aria-label `重新生成名字`） | 同时刷新 name+slug；不覆盖用户手动改的名字（除非主动点击） |
| 展开高级项 | `更多配置` | 展开 skills/权限/工作语言等；默认折叠 |
| 选择 Node / runtime | 下拉/单选 | 联动刷新 runtime/model 选项 |
| 编辑 prompt | 多行 textarea | 预填默认 prompt，可改 |
| 选择默认项目 | 下拉 | 可空；创建后回填 |

- 没有「创建 secretary」入口；本表单不会出现 secretary/第二个秘书选项。

### 6.3 菜单与快捷键

- 无专属快捷键；`Esc` 关闭对话框（有输入时确认）；Enter 在单行输入中提交（textarea 中换行）；
- `⌘K` 搜索不在创建对话框内打开（会按全局规则覆盖/关闭对话框；建议在有未保存输入时先确认）。

### 6.4 键盘与焦点

- 打开对话框：焦点移入第一个可编辑字段（或标题）；focus trap；关闭后焦点回触发按钮（`＋ 创建 leader`）；
- Tab 顺序与视觉一致；校验错误 `aria-describedby`，提交失败 `role=alert` 并聚焦错误摘要；
- loading 时按钮 `aria-busy` 且禁点防重复；
- refresh 按钮 Enter/Space 触发，完成后焦点留在原按钮。

### 6.5 状态矩阵

见 §5。

### 6.6 过渡与自动跳转

- 成功 → 关闭表单 → 新 leader 出现在列表并选中；进入其 Leader 房间（`#/leaders/<id>/direct`）；不自动发消息、不切 site；
- 创建时自动建立 Leader 房间（boss + 新 leader + secretary）并初始化新 leader 默认 site = 该 leader room；**不改变 boss/secretary 的 site**；
- 失败不关闭/不跳转，保留字段 + 重试；
- 通过 onboarding 07 创建 → 回引导完成态并进入 08（与独立创建入口不同，见 onboarding.md）。

### 6.7 响应式

| 断点 | 布局 |
|---|---|
| 桌面 ≥1200 | 居中/侧边对话框，宽 ~640；字段两列（短字段）或单列 |
| 平板 721–1199 | 对话框单列 |
| 手机 ≤720 | 全屏创建页/底部弹层；单列；底部固定 `取消`/`创建`；textarea 自适应 |

### 6.8 site 变化

- 打开/取消/创建 leader：**不改变 boss / secretary / 其他 leader 的 site**；
- 新 leader 初始 site = 其 leader room（`<名> leader room`）；
- 新 leader 的 leader room 自动含 secretary（room 成员，不代表 secretary site 改变）。

### 6.9 角色差异

- 仅 boss 可创建 leader；
- secretary 不能被创建为 leader（全局唯一，onboarding 06 / 一次性创建入口）；本表单不涉及；
- 新 leader 是 leader 角色（不是 niuma），无秘书职责；其 room 成员为 boss + leader + secretary。

### 6.10 失败与重试

- 校验失败：行内错误，聚焦第一个错误字段；
- 创建失败：行内错误 `创建 leader 失败，请重试。` + 重试；字段保留；不产生半成品 leader/room 成员；
- 重试幂等（不会重复创建 leader 或重复加入 secretary）；
- Node/runtime 列表加载失败：错误 + 重试；加载中禁用选择与创建；
- 断网：顶部离线条；失败可重试。

## 7. 文案

- 标题：`创建 leader`
- 高级项：`更多配置`
- 成功：`leader 已创建`
- 成员提示：`创建后自动建立 Leader 房间：你 · Secretary · <新 leader>。`
- runtime 不可用：`这个 runtime 当前不可用，请换一个或去设置检查。`
- 无 runtime：`没有可用 runtime。请先去设置检查运行时或接入节点。`
- 失败：`创建 leader 失败，请重试。`
- 放弃确认：`放弃创建？已填写的内容不会保存。`

## 8. 验收标准

- 能配置执行节点 / runtime / 模型 / 专属 prompt / 权限 / skills；不可用 runtime 不可选；创建后出现在 leader 列表。
- 创建成功后自动建立 Leader 房间，成员为 boss + 新 leader + secretary；不改变 boss/secretary site；新 leader 初始 site = 该 leader room。
- 创建失败有行内错误 + 重试，不产生半成品；手机可用。
- 不提供创建 secretary 或第二个秘书的入口。
- 交互要求中的入口/退出、键盘、状态、响应式覆盖完整。
