# Skills 与提示词需求方案（待确认）

- 状态：需求方案，待 boss 确认；本方案只定义产品行为，不涉及开发/实现
- 日期：2026-12-12
- 依据：[`17-agent-configuration.md`](17-agent-configuration.md)、[`screens/leader-config.md`](screens/leader-config.md)、[`screens/team.md`](screens/team.md)、[`screens/create-leader.md`](screens/create-leader.md)、[`21-open-decisions.md`](21-open-decisions.md)、[`20-validation-plan.md`](20-validation-plan.md)、[`13-prototype.md`](13-prototype.md)
- 说明：实现现状只作对照，不在本方案范围内
- boss 已确认（2026-12-12）：通用 skill 仓库、人与 leader 共同管理；leader 组合由人配置；niuma 组合由 leader 创建时决定；无继承；无推荐组合；创建 leader 默认选中、由人调整

## 1. 需求现状

### 1.1 17 §3 当前口径（已按 boss 裁定更新）

- skills 是**建议和最佳实践**，不是硬规则；
- 平台维护一个**通用 skill 仓库**：条目统一存放，人和 leader 共同管理（新增/修改/停用/删除）；
- 每个 skill 至少包含：名称、一句话说明、正文（建议内容）、创建者、更新时间；
- **leader 的 skill 组合由人配置**：boss 在 Leader 配置中从仓库选择；
- **niuma 的 skill 组合由 leader 在创建 niuma 时决定**：leader 从同一仓库选择；
- leader 与 niuma 的 skills **无继承关系**，各自独立；
- 创建 leader 时预选平台默认 skill，人可增删后再保存；**不做推荐组合/自动套用**；
- skill 不改变权限，不替代工具审批；仓库变更、组合变更写审计。

§6：niuma 只继承 leader 的 runtime/模型/权限；skills 不继承。§7：skills 不做继承/集合合并；leader 组合由人配置，niuma 组合由 leader 配置。

### 1.2 页面规格（已按本方案同步更新）

| 页面 | 旧写法 | 本次已更新为 |
|---|---|---|
| `screens/leader-config.md` §3 | 内置 skills、来源、自定义 skill、推荐组合 | 从通用仓库选择；删推荐组合；加“管理仓库”入口 |
| `screens/team.md` | skills 独立配置 | 补“leader 创建 niuma 时选择 skills” |
| `screens/create-leader.md` | 角色模板“影响 skill 建议” | 不影响 skill 选择；加“默认选中 skills，可调整” |
| `screens/settings.md` | 无 Skills 仓库 | 新增“Skills 仓库”管理区 |

> 上面 4 个页面规格已同步更新；`leader-config` 的旧“自定义 skill/推荐组合”文案已被替换。

### 1.3 待定决策（21）

| # | 决策 | 状态 |
|---|---|---|
| B2 | Skills 版本/来源 | 仍按推荐待确认（推荐 1.0 不做） |
| B3 | skill 仓库导入文件 | 仍按推荐待确认（推荐只支持文本） |
| B7 | 通用 skill 仓库 | 已确认：存在，人与 leader 共同管理 |
| B8 | 组合权 | 已确认：leader 由人配置，niuma 由 leader 创建时决定 |
| B9 | 推荐组合 | 已确认：不做；创建 leader 有默认选中，由人调整 |

## 2. 原型实际怎么处理的

原型 `ui-design/prototype-vue/src/components/LeaderConfig.vue`：

| 项 | 原型行为 |
|---|---|
| Skills 列表 | 硬编码 8 个中文名，只有开关外观，**开关无点击处理** |
| 每个 skill 的信息 | 没有一句话说明、没有来源、没有正文、没有仓库入口 |
| 组合 | 没有“人配置/leader 配置”的区分，没有 niuma 侧选择 |
| 推荐组合 | 无（与最新“不做推荐组合”一致） |
| 创建 leader | 没有 skills 字段/默认选中 |
| 团队/niuma | 静态列表，没有创建 niuma 时选 skills |
| 提示词 | 只有一个“个人说明”textarea，没有分层/预览 |

结论：原型只表达布局与视觉，不是行为基线；仓库、组合权、默认选中、niuma 选择都没有原型依据。

## 3. 推荐需求方案

### 3.1 通用 skill 仓库

**Skill 条目（建议字段）**

| 字段 | 必填 | 说明 |
|---|---|---|
| id | 是 | 稳定标识；创建后不变 |
| 名称 | 是 | 展示名；仓库内不重名（建议） |
| 一句话说明 | 是 | 列表/选择器展示，不注入或仅作摘要 |
| 正文 | 是 | 建议内容；被选中时注入提示词 |
| 状态 | 是 | 启用 / 停用；停用不可被新组合选择 |
| 默认选中 | 否 | 创建 leader 时是否预选；见 §3.4 |
| 创建者/更新时间 | 是 | 审计与展示 |

- 仓库是**全局唯一**的，不按 leader/项目隔离；
- skill 正文变更对所有引用它的 agent 生效（下一次对话）；
- 不做市场/远程安装；文件导入、版本/来源仍按 B2/B3 待定。

### 3.2 组合权

| 谁 | 能做什么 |
|---|---|
| 人（boss） | 在“创建 leader”与“Leader 配置”中决定 leader 的 skills；管理仓库；查看所有 agent 的组合 |
| leader | 创建 niuma 时从仓库选择该 niuma 的 skills；可管理仓库（权限见 §3.3）；**不能改自己的 skills** |
| niuma | 不能自己改；由 leader 决定 |

- leader 与 niuma 的 skills 完全独立，无继承、无覆盖、无三态；
- 不做推荐组合；角色模板不参与 skills 选择；
- 创建 niuma 后是否允许 leader 再改该 niuma 的 skills：建议允许（见 §5）。

### 3.3 仓库管理权限（建议）

- 人：可新增/编辑/停用/删除所有 skill；
- leader：可新增；可编辑/停用**自己创建的** skill；不能编辑/删除他人创建的（避免互改）；
- 删除策略：被任一 agent 引用时不允许硬删除，只能停用；停用后不再注入，但历史组合里保留 id 以便恢复；
- 所有仓库变更写审计（who/when/before/after）；leader 的变更在 UI 可追溯；
- 若 boss 希望“完全共同管理”（leader 可改所有），只需放开第二条，不影响其它需求。

### 3.4 默认选中

- 建议由 skill 条目的 `默认选中` 标记决定：创建 leader 时预选所有标记项，人可增删；
- 不再按角色模板生成推荐组合；
- 创建 niuma 时是否同样预选默认项：建议预选，但由 leader 最终决定；
- 默认选中的 skill 被停用后，创建页不再预选。

### 3.5 提示词注入

- 稳定前缀：平台底稿 → 角色模板 → 个人说明 → **skills 块** → 角色工作方式 → 回复硬规则；
- skills 块只包含该 agent 当前组合中**启用**的 skill 正文；开头写“建议性最佳实践，不是硬规则”；
- leader 与 niuma 各自注入自己的组合；互不拼接；
- 仓库编辑/组合变更只影响下一次对话；运行中会话不重启，提供“重启 agent”；
- skill 不改变权限/工具 allowlist；
- 项目/需求/动态上下文仍建议按轮注入（见 §5 待确认项）。

### 3.6 UI

- **设置 → Skills 仓库**：列表（名称/说明/创建者/更新时间/被引用数/状态）、新增、编辑、停用、删除（受引用保护）、默认选中开关；leader 创建的条目有标记；
- **创建 leader**：默认选中的 skills 勾选，可增删；无推荐组合按钮；
- **Leader 配置 → Skills**：从仓库勾选（人操作）；“管理 skill 仓库”入口；无推荐组合；
- **团队 → 创建 niuma**：leader 选择该 niuma 的 skills（默认项预选、可改）；
- **niuma 配置**：显示/调整 skills（若允许后续修改）；
- 提示词预览：展示当前组合的 skill 名称/说明，不展示平台安全文案。

### 3.7 验收标准

1. 人在仓库新增 skill → 创建 leader / Leader 配置 / 创建 niuma 都能选到；
2. 创建 leader 时默认选中项可增删，保存后 leader 的组合与勾选一致；
3. leader 创建 niuma 时选择的 skills 只属于该 niuma，与 leader 无关；
4. 角色模板变化不改变 skills；页面没有“推荐组合”入口；
5. leader 修改自己创建的 skill 正文 → 下一次对话生效；不能改/删他人创建的（若采纳 §3.3）；
6. 被引用的 skill 不能硬删除，只能停用；停用后不再注入；
7. 所有仓库变更与组合变更写审计；
8. skill 不改变权限/工具；运行中会话不重启；保存失败保留编辑。

### 3.8 非目标

- skill 市场/远程安装、版本/来源管理（B2 待定）、文件导入（B3 待定）；
- 原生 skill 发现（扫描 runtime 的 skill 目录）；
- skill 级权限、skill 使用统计；
- 按角色模板自动推荐/自动套用。

## 4. 对现有实现的影响（仅登记，不开发）

当前实现与本需求的差异（review 文档已标注）：

- 没有“通用 skill 仓库”与 CRUD；skills 是 8 个内置 embed + 每 agent 自定义 name/description；
- `LeaderConfigPanel` 仍有“推荐组合”按钮；
- `EffectiveNiuma` 仍会把 leader 的 skills 并集进 niuma；
- 没有仓库管理 UI / 工具，没有 `默认选中`、创建 niuma 选 skills 的完整链路；
- 以上不在本次需求修改中处理，待后续实现任务。

## 5. 需要 boss 拍板

1. Skill 条目字段：**名称 + 说明 + 正文（推荐）** / 只要名称 + 说明？
2. 仓库管理权限：**leader 只能改自己创建的，boss 可改所有（推荐）** / leader 可改所有（完全共同管理）？
3. 被引用 skill：**禁止硬删除、只能停用（推荐）** / 允许删除并从组合中移除？
4. 创建 niuma 后：**允许 leader 继续改该 niuma 的 skills（推荐）** / 只能创建时定，之后不可改？
5. “默认选中”：**skill 条目上的开关（推荐）** / 平台固定一组 id？
6. 项目/需求/动态上下文：**按轮注入（推荐）** / 固化进系统提示词？

确认后本方案转为 v1 需求；17/页面规格已按已确认项更新，未确认项不改。
