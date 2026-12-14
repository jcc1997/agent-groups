# Skills 与提示词需求方案

- 状态：Skills v2 已实现（2026-12-12）；提示词 4 层 + skills hybrid 已实现（2026-12-14；DSH 原生，Claude/Codex/Pi 暂 fallback）；剩余非阻塞项见 §5
- 日期：2026-12-12
- 依据：[`17-agent-configuration.md`](17-agent-configuration.md)、[`../stage4/remediation/prompt-skill-refactor.md`](../stage4/remediation/prompt-skill-refactor.md)、[`screens/leader-config.md`](screens/leader-config.md)、[`screens/team.md`](screens/team.md)、[`screens/create-leader.md`](screens/create-leader.md)、[`screens/settings.md`](screens/settings.md)、[`21-open-decisions.md`](21-open-decisions.md)、[`20-validation-plan.md`](20-validation-plan.md)、[`13-prototype.md`](13-prototype.md)
- boss 已确认（2026-12-12）：**统一 skill 仓库**；leader 之间独立的是“已选 skills”，不是仓库；人与 leader 共同管理；leader 的已选 skills 由人配置；niuma 的已选 skills 由 leader 创建时决定、之后可改并热更；无继承；无推荐组合；创建 leader 默认选中、由人调整；仓库列表 + 搜索 + 详情编辑；leader 只改自己创建的、boss 改所有；允许删除，启动时缺失即不再包含

## 1. 需求口径

### 1.1 统一的 skill 仓库

- 平台有**一个统一的 skill 仓库**，条目全局共享；
- 人和 leader 共同管理：boss 可管理所有条目，leader 只能管理自己创建的条目；
- 条目字段：标识（slug，如 `boss-in-sync`）、名称（中文展示名）、描述（description）、正文（被选中时注入提示词）、创建者、更新时间、状态（启用/停用）、是否默认选中；
- 管理界面（boss）：**列表 + 基础搜索 + 点进详情编辑**；可新增、编辑、停用、删除；
- 权限：**leader 只能编辑/删除自己创建的 skill；boss 可编辑/删除所有**；
- 删除：**允许直接删除**；已选该 skill 的 agent 不阻断删除，下次启动时发现它不存在就不再包含；停用只是不再被新选择，语义与删除不同；
- 所有仓库变更写审计；仓库不做市场/远程安装，版本/来源、文件导入仍待定（B2/B3）。

### 1.2 已选 skills 的归属

- **leader 的已选 skills 由人配置**：创建 leader 时默认选中一组、人可增删；之后在 Leader 配置里人可改；
- **niuma 的已选 skills 由 leader 决定**：leader 创建 niuma 时从统一仓库选择；创建后 leader 仍可修改，并**热更**到该 niuma（下一次对话生效，不重启）；
- leader 与 niuma 的 skills **无继承关系**，各自独立；
- **不做推荐组合**；角色通用职责/专属 prompt 不影响 skills；
- 创建 leader 的默认选中项来自 skill 条目的“默认选中”标记，人可调整；不按角色或 prompt 生成。

### 1.3 提示词注入（hybrid）

- 稳定顺序（2026-12-14 确认）：**平台介绍 → 角色通用职责 → Agent 专属 prompt → Skills → 固定硬规则**；
- **不再有角色模板层**；
- Skills 采用 hybrid：
  - runtime 有原生 skill 发现能力时，把该 agent 已选且启用的条目物化到 runtime skill 目录，由 runtime 自己发现；不把正文折进 prompt；
  - runtime 无原生能力时，才把已选且启用的 skill 正文折进 prompt（开头写“建议性最佳实践，不是硬规则”）；
  - 同一 agent 同一轮只能 native 或 fallback 二选一，禁止重复注入；
- 当前确认 DSH 原生可用；Claude/Codex/Pi 待逐个验证，未验证前使用 fallback；
- leader 与 niuma 各自注入自己的已选 skills，互不拼接；
- 仓库编辑、agent 的已选 skills 变更：下一次 start 生效；运行中会话不重启；
- niuma 的已选 skills 变更走 Stop→Start 热更，不重启该 niuma；
- skill 不改变权限/工具 allowlist；
- 项目/需求/动态上下文不注入系统提示词；leader 进入项目时自行查询。

## 2. 原型处理

原型已按本需求更新，可在 `ui-design/prototype-vue` 验收：

| 页面 | 原型行为 |
|---|---|
| 设置 → 提示词 | 平台介绍只读；leader / niuma 通用职责可编辑；专属 prompt 不在此页 |
| 设置 → Skills 仓库 | 平铺列表 + 搜索（名称/说明/创建者）；点行打开编辑弹窗；新增/编辑/停用/删除；显示创建者、更新时间、被选 agent 数；默认选中开关 |
| Skill 编辑 | 文档式：大标题（中文名）、slug（如 `boss-in-sync`）、描述卡片、Markdown 正文（编辑/预览）；保存为深色主按钮 |
| 创建 leader | 显示默认选中的 skills，可增删；无推荐组合；不再显示角色模板 |
| Leader 配置 → Skills | 从仓库勾选 leader 的已选 skills；入口“管理 skill 仓库”；不显示继承/推荐组合 |
| 团队 → 创建 niuma | 填写名字、专属 prompt（必填）+ 该 niuma 的 skills |
| 团队 → 配置 niuma | 修改专属 prompt / skills 后保存并热更，提示“下一次对话生效，不重启该 niuma” |

原型是内存 mock：刷新会回到初始数据，不接真实 API/审计。

## 3. 方案细节（建议）

### 3.1 仓库条目

仓库归属：全平台共用一套；leader A 新建的条目，leader B 也能在仓库里看到/选择，但不会自动进入 B 的已选 skills。

| 字段 | 必填 | 说明 |
|---|---|---|
| slug | 是 | 唯一标识，如 `boss-in-sync`；与中文名同时展示；可修改，保存后同步更新引用它的 agent 配置 |
| 名称 | 是 | 仓库内不重名（建议） |
| 描述（description） | 是 | 列表/选择器展示 |
| 正文 | 是 | Markdown；被选中时进入提示词；编辑器支持编辑/预览 |
| 创建者 | 是 | 平台/boss/leader；用于权限与展示 |
| 更新时间 | 是 | 最近一次修改 |
| 状态 | 是 | 启用/停用；停用不可被新选择，可被移除 |
| 默认选中 | 否 | 创建 leader 时是否预选 |

### 3.2 编辑与删除

- boss 可编辑所有条目；leader 通过工具只能管理自己创建的条目（工具形态待 D3）；
- 删除作用于统一仓库；所有已选它的 agent 在下次启动时自然缺失；
- 停用用于“先不让人选，但保留条目”；已选它的 agent 是否继续注入需要定（建议停用后不再注入）；
- 审计记录 who/when/before/after；删除也记一条。

### 3.3 默认选中

- 用条目上的“默认选中”开关；创建 leader 时预选这些条目；
- 不做 prompt/角色推荐、不做自动套用；
- 创建 niuma 时当前**不预选**（leader 从空开始选择）；是否改为预选默认项留待后续决定。

### 3.4 热更

- leader 修改 niuma 的已选 skills → 保存后标记该 niuma 的提示词失效 → 下一次对话使用新 skills；
- 平台内部对该 niuma 执行 Stop→Start（保留 session），**不需要 boss/leader 手动重启**；会中断进行中的回合；
- 删除/停用被引用的 skill 也按同一条路径处理：下一次 start 不再包含；
- leader 自己的已选 skills 由人修改，同样下一次对话生效（不重启）。

## 4. Stage 4 实现状态

- DB v4 统一 `skills` 仓库 + 8 个平台 seed（中文 name、原 slug id、默认选中 5 个）；
- boss HTTP `/api/v1/skills` CRUD；leader MCP `skill_list/get/create/update/delete`（工具面 61）；
- leader/niuma 的已选 skills 独立；niuma 由 `worker_spawn`/`worker_config` 选择，运行中热更为 Stop→Start（保留 session）；
- 删除/停用条目在 hydration 时跳过；前端 Settings/Leader/Team 与 E2E `16-skills` 已落地；
- 2026-12-14 新方向：提示词层由“平台底稿/角色模板/个人说明/skills/角色工作方式/硬规则”收敛为 4 层 + 硬规则；角色模板删除；skills 改 hybrid（DSH 原生优先，其他 runtime 待验证/fallback）。已实现，DSH 物化到 `<dshHome>/skills`，其他 runtime 暂走 fallback；详见 `stage4/remediation/prompt-skill-refactor.md`；
- 详见 review `domains/24` §11、`flows/38`、D2/D3/D4/D6 as-built。

## 5. 剩余非阻塞待定

以下不影响已实现主体，可后续决定：

1. 创建 niuma 时是否预选 `default_selected` skills（当前不预选）；
2. 项目/需求/动态上下文是否按轮注入（当前沿用 D2/D3 现有行为）；
3. skill 版本/来源（B2）与文件导入（B3）：当前维持“1.0 不做/只支持文本”；
4. 热更是否改为进程内 prompt patch（当前为 Stop→Start 重建会话，保留 session id）；
5. Claude/Codex/Pi 原生 skill 能力验证（hybrid 的原生分支范围）。
