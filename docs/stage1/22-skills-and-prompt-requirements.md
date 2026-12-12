# Skills 与提示词需求方案（待确认）

- 状态：需求方案，待 boss 确认；本方案只定义产品行为，不涉及开发/实现
- 日期：2026-12-12
- 依据：[`17-agent-configuration.md`](17-agent-configuration.md)、[`screens/leader-config.md`](screens/leader-config.md)、[`screens/team.md`](screens/team.md)、[`screens/create-leader.md`](screens/create-leader.md)、[`screens/settings.md`](screens/settings.md)、[`21-open-decisions.md`](21-open-decisions.md)、[`20-validation-plan.md`](20-validation-plan.md)、[`13-prototype.md`](13-prototype.md)
- boss 已确认（2026-12-12）：**每个 leader 一套独立 skill 仓库，leader 之间不共享**（创建时复制平台默认模板）；人与 leader 共同管理；leader 的已选 skills 由人配置；niuma 的已选 skills 由 leader 创建时决定、之后可改并热更；无继承；无推荐组合；创建 leader 默认选中、由人调整；仓库列表 + 搜索 + 详情编辑；leader 只改自己创建的、boss 改所有；允许删除，启动时缺失即不再包含

## 1. 需求口径

### 1.1 leader 独立的 skill 仓库

- **每个 leader 有独立的 skill 仓库**，leader 之间不共享；创建 leader 时从平台默认 skill 模板复制一份（含默认选中标记）；
- 人和 leader 共同管理：boss 可切换/管理所有 leader 的仓库；leader 只管理自己的仓库；
- 条目字段：标识（slug，如 `boss-in-sync`）、名称（中文展示名）、一句话说明、正文（被选中时注入提示词）、创建者、更新时间、状态（启用/停用）、是否默认选中；
- 管理界面（boss）：先选 leader，再**列表 + 基础搜索 + 点进详情编辑**；可新增、编辑、停用、删除；
- 权限：**leader 只能编辑/删除自己创建的 skill；boss 可编辑/删除所有**；
- 删除：**允许直接删除**；已选该 skill 的 agent 不阻断删除，下次启动时发现它不存在就不再包含；停用只是不再被新选择，语义与删除不同；
- 所有仓库变更写审计；仓库不做市场/远程安装，版本/来源、文件导入仍待定（B2/B3）。

### 1.2 已选 skills 的归属

- **leader 的已选 skills 由人配置**：创建 leader 时默认选中一组、人可增删；之后在 Leader 配置里人可改；
- **niuma 的已选 skills 由 leader 决定**：leader 创建 niuma 时从**所属 leader 的仓库**选择，不能跨 leader；创建后 leader 仍可修改，并**热更**到该 niuma（下一次对话生效，不重启）；
- leader 与 niuma 的 skills **无继承关系**，各自独立；
- **不做推荐组合**；角色模板不影响 skills；
- 创建 leader 的默认选中项来自 skill 条目的“默认选中”标记，人可调整；不是按角色模板生成。

### 1.3 提示词注入

- 稳定前缀：平台底稿 → 角色模板 → 个人说明 → **skills 块** → 角色工作方式 → 回复硬规则；
- skills 块只包含该 agent 当前已选且启用的 skill 正文；开头写“建议性最佳实践，不是硬规则”；
- leader 与 niuma 各自注入自己的已选 skills，互不拼接；
- 仓库编辑、agent 的已选 skills 变更：下一次对话生效；运行中会话不重启；
- niuma 的已选 skills 变更走热更，不重启该 niuma；
- skill 不改变权限/工具 allowlist；
- 项目/需求/动态上下文仍建议按轮注入（待确认项，见 §5）。

## 2. 原型处理

原型已按本需求更新，可在 `ui-design/prototype-vue` 验收：

| 页面 | 原型行为 |
|---|---|
| 设置 → Skills 仓库 | **先选 leader**；列表 + 搜索（名称/说明/创建者）+ 点进详情编辑；新增/编辑/停用/删除；显示创建者、更新时间、本 leader 下被选 agent 数；默认选中开关 |
| Skill 编辑 | 文档式：大标题（中文名）、slug（如 `boss-in-sync`）、描述卡片、Markdown 正文（编辑/预览）；保存为深色主按钮 |
| 创建 leader | 显示默认选中的 skills，可增删；无推荐组合 |
| Leader 配置 → Skills | 从仓库勾选 leader 的已选 skills；入口“管理 skill 仓库”；不显示继承/推荐组合 |
| 团队 → 创建 niuma | 选择名字 + 该 niuma 的 skills |
| 团队 → 配置 niuma | 修改 skills 后保存并热更，提示“下一次对话生效，不重启该 niuma” |

原型是内存 mock：刷新会回到初始数据，不接真实 API/审计。

## 3. 方案细节（建议）

### 3.1 仓库条目

仓库归属：每个 leader 一套，创建 leader 时从平台模板克隆；leader A 的条目不会出现在 leader B 的仓库/选择器。

| 字段 | 必填 | 说明 |
|---|---|---|
| slug | 是 | 稳定标识，如 `boss-in-sync`；与中文名同时展示，创建后不变 |
| 名称 | 是 | 仓库内不重名（建议） |
| 一句话说明 | 是 | 列表/选择器展示 |
| 正文 | 是 | Markdown；被选中时进入提示词；编辑器支持编辑/预览 |
| 创建者 | 是 | 平台/boss/leader；用于权限与展示 |
| 更新时间 | 是 | 最近一次修改 |
| 状态 | 是 | 启用/停用；停用不可被新选择，可被移除 |
| 默认选中 | 否 | 创建 leader 时是否预选 |

### 3.2 编辑与删除

- boss 可切换任一 leader 的仓库并编辑；leader 通过工具只能管理自己仓库中自己创建的条目（工具形态待 D3）；
- 删除只作用于当前 leader 的仓库；已选它的该 leader 下 agent 在下次启动时自然缺失；
- 停用用于“先不让人选，但保留条目”；已选它的 agent 是否继续注入需要定（建议停用后不再注入）；
- 审计记录 who/when/before/after；删除也记一条。

### 3.3 默认选中

- 平台模板中用条目上的“默认选中”开关；创建 leader 时复制模板并预选这些条目；
- 不做角色模板推荐、不做自动套用；
- 创建 niuma 时是否也预选默认项：建议预选，leader 可改（待确认）。

### 3.4 热更

- leader 修改 niuma 的已选 skills → 保存后标记该 niuma 的提示词失效 → 下一次对话使用新 skills；
- 不重启 niuma、不打断进行中的回合；
- 删除/停用被引用的 skill 也按同一条路径处理：下一次对话不再包含；
- leader 自己的已选 skills 由人修改，同样下一次对话生效（不重启）。

## 4. 对现有实现的影响（仅登记，不开发）

- 没有按 leader 隔离的仓库/仓库管理 UI 或工具；当前是 8 个内置 embed + 每 agent 自定义 name/description（全局模板，不区分 leader）；
- 仍有 `ROLE_SKILL_PRESETS` 推荐组合，与“不做推荐组合”冲突；
- `EffectiveNiuma` 仍把 leader 的 skills 并集进 niuma，与“无继承”冲突；
- 没有 niuma skills 热更链路；删除/停用语义也未实现；
- 以上不在本次需求修改中处理，待后续实现任务。

## 5. 需要 boss 拍板

1. 仓库条目字段：**名称 + 说明 + 正文（推荐）** / 只要名称 + 说明？
2. 创建 niuma 时是否预选“默认选中”的 skills：**预选、leader 可改（推荐）** / 不预选？
3. 停用被引用的 skill：**停用后 agent 下次对话不再注入（推荐）** / 已选的继续注入？
4. 项目/需求/动态上下文：**按轮注入（推荐）** / 固化进系统提示词？
5. skill 版本/来源（B2）与文件导入（B3）：维持“1.0 不做/只支持文本”，还是这次一起定？

确认后本方案转为 v1 需求；17/页面规格/原型已按已确认项更新，未确认项不改。
