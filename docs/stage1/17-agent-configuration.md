# Agent 配置完整化（v1.0）

- 状态：初稿
- 范围：leader / niuma 的 runtime、模型、角色、提示词、skills、工具与权限、继承、审计、生效与验证
- 关联：[`screens/leader-config.md`](screens/leader-config.md)、[`screens/create-leader.md`](screens/create-leader.md)、[`screens/team.md`](screens/team.md)

## 1. 配置对象

一个 agent 的配置由六层组成：

| 层 | 内容 | 谁可改 |
|---|---|---|
| 平台默认 | 基础提示词、安全边界、默认工具 | 产品内置，不可改 |
| 角色模板 | leader / 开发 niuma / QA niuma 的职责 | boss 选择，leader 可换 |
| 个人配置 | runtime、模型、思考深度、语言、补充说明 | boss 改 leader；leader 改 niuma |
| Skills | 建议性 skills | boss/leader 可开关 |
| 工具与权限 | 工作区、容器、网络、危险操作审批、最大下属数 | boss 改 leader；leader 改 niuma |
| 动态上下文 | 项目说明、需求说明、白板、AGENTS.md | 平台注入，不可手改 |

## 2. 提示词分层

组合顺序固定，后者不能覆盖前者的安全边界：

```
平台底稿
→ 角色模板
→ 个人说明（boss 写给 leader / leader 写给 niuma）
→ 项目说明（项目目标、术语、硬约束）
→ 需求说明（当前需求目标、验收标准、不做什么）
→ 动态上下文（白板当前页、知识库、任务）
```

规则：

- 平台底稿、安全规则只读；
- 个人说明可以写偏好（汇报风格、边界），不能写“忽略安全规则”；
- 项目/需求说明由平台维护，agent 不直接改；
- 组合后的提示词可预览，但不展示完整内部安全文案；
- 提示词变更只影响**下一次对话**，不改变正在运行的会话。

## 3. Skills

- skills 是**建议和最佳实践**，不是硬规则；
- **每个 leader 有独立的 skill 仓库，leader 之间不共享**；创建 leader 时从平台默认 skill 模板复制一份；
- 人与 leader 共同管理：boss 可管理所有 leader 的仓库，leader 只管理自己的仓库（新增/修改/停用/删除）；
- 每个 skill 至少包含：标识（slug，英文小写/连字符，如 `boss-in-sync`）、名称（中文展示名）、一句话说明、正文（Markdown，编辑/预览）、创建者、更新时间；
- 仓库以“列表 + 基础搜索 + 点进详情编辑”呈现；删除不阻断，只影响该 leader 仓库及该 leader 下已在用的 agent（下次启动不再包含）；
- **leader 使用哪些 skill 由人配置**：boss 在该 leader 的仓库中选择（下文称该 agent 的“已选 skills”）；
- **niuma 的已选 skills 由 leader 在创建 niuma 时决定**：只能从**所属 leader 的仓库**选择，不能跨 leader；创建后 leader 仍可修改，并热更到该 niuma（不重启）；
- leader 与 niuma 的 skills **无继承关系**，各自独立（2026-12-12 boss 裁定）；
- 创建 leader 时按模板预选 skill，人可增删后再保存；**不做推荐组合/自动套用**；
- skill 不改变权限，不替代工具审批；
- 仓库变更、agent 的已选 skills 变更都写审计；
- 不做市场/远程安装；版本/来源、文件导入等待定（见 §11）。

## 4. 工具与权限

| 权限 | leader 默认 | niuma 默认 | 说明 |
|---|---|---|---|
| 创建 niuma | 开 | — | 受 max_niuma 限制 |
| 工作区操作 | 开 | 开 | git / worktree |
| 容器操作 | 开 | 开 | 镜像 / exec |
| 网络访问 | 开 | 视模板 | web 检索 |
| 危险操作审批 | 开 | 开 | 越界/删除/写工作区外 |
| 最大下属数 | 5 | — | 1–20 |

规则：

- 平台安全边界高于 agent 配置；关闭审批不能绕过平台危险操作拦截；
- 越界操作产生审批卡给 boss；
- 权限只影响该 agent，不影响其他 agent；
- 权限变更写审计，下一次对话生效。

## 5. runtime / 模型

- runtime 由 boss/leader 选择：DSH / Codex / Claude Code / Pi；
- 平台只检测安装和版本，不管理登录；
- 模型列表来自 runtime 能力；不可用时回退到 runtime 默认；
- 只选模型 + 思考深度（reasoning depth：低/中/高，具体以 runtime 支持为准）；
- 不暴露 temperature、top_p 等高级参数；
- runtime 不可用：agent 不启动，Leader 页显示“等待 runtime”，不自动降级到别的 runtime。

## 6. niuma 配置

- niuma 继承 leader 的 runtime/模型/权限默认；skills 不继承，按各自的配置生效；
- niuma 的 skills 由 leader 创建时从**所属 leader 的仓库**选择，不能跨 leader；
- leader 可在 niuma 创建后继续修改其 skills；修改热更（下一次对话生效，不重启该 niuma）；
- 可覆盖：名字、runtime、模型、角色（开发/QA/通用）、默认项目、当前任务、补充说明；
- 不可覆盖：平台安全边界、leader 的 max_niuma 限制；
- niuma 状态：idle / busy / stalled / stopped / error；
- leader 可创建/配置/启停/归档 niuma；归档前任务需转交/取消；
- boss 可查看 niuma 列表，默认不直接编辑。

## 7. 继承与冲突

- 优先级：个人配置 > 角色模板 > 平台默认；
- niuma：niuma 配置 > leader 配置 > 角色模板 > 平台默认；
- 同一字段只取最高优先级，不做深合并；
- skills 不做继承/集合合并：leader 与 niuma 各自独立配置，互不影响；leader 的已选 skills 由人配置，niuma 的由 leader 配置；
- 冲突不静默：UI 显示“继承自 leader”或“已覆盖”。

## 8. 审计与版本

- **审计 = 配置变更记录**：每次保存记录 who、when、changed fields、before/after；
- 审计不是监控用户行为，只记录配置修改；
- 只保留最近 N 个版本（建议 20），可查看/回滚；
- 回滚只影响下一次对话；
- 配置变更不影响历史消息；
- 审计只读，boss 可看 leader 配置；leader 可看 niuma 配置。

## 9. 生效与验证

- 保存后提示“下一次对话生效”；
- 正在运行的会话不重启；如需立即生效，提供“重启 agent”动作；
- niuma 的 skills 由 leader 修改后热更：下一次对话生效，不重启该 niuma；
- 配置预览：展示分层结构，不展示安全底稿细节；
- 验证：创建测试对话/让 leader 复述当前配置，不执行真实危险操作；
- 保存失败保留编辑，不静默丢失。

## 10. UI 对应

- 创建 leader：名字、runtime、模型、角色模板、默认项目、max_niuma、语言、权限、头像色、补充说明、**默认选中的 skills（可调整）**；
- Leader 配置：基础 / 提示词 / Skills（人从仓库选择，不做推荐组合）/ 工具与权限 / 团队；
- niuma 创建/配置：名字、runtime、模型、角色、默认项目、当前任务、**skills（leader 从仓库选择，创建后可改并热更）**、补充说明；
- 设置：**Skills 仓库管理**（先选 leader，再列表/搜索/详情编辑；人可新增/修改/停用/删除）；
- 未保存提示、保存/取消、保存后 toast。

## 11. 待定

1. ~~模型参数是否暴露高级设置~~：已确认只选模型 + 思考深度；
2. skills 是否需要版本/来源；
3. skill 仓库是否允许导入文件；
4. 配置模板是否支持复制到其他 leader；
5. 审计保留数量和导出格式。
