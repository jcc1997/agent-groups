# 记忆设计：项目 profile / boss memory / curator

- 状态：v0 实现 · 2026-11-27
- 目标：让 boss 意图与项目核心口径**自动出现在 leader 的上下文里**，而不是等 agent 想起来调工具。

## 1. 分层

| 层 | 内容 | 存放 | 谁写 | 谁读 |
|---|---|---|---|---|
| 项目 profile | 目标、硬约束、术语、当前口径、关键决策摘要 | 知识库 `<project>/profile.md`（单文件，git 版本） | curator（覆盖写） | leader / niuma 通过读取与注入 |
| boss memory | 关于 boss 的语义记忆：目标、确认、偏好、否决、术语、待确认 | `boss_memories` 表 | curator / leader | 只有 leader |
| 决策/经验记忆 | 需求变更、验收结论、经验教训 | 知识库 memory 文件 | leader（平台验收自动记忆为唯一来源） | leader / niuma / QA |
| agent 自身计划 | todo/笔记 | DSH/agent 自身 | agent 自己 | 平台不提供、不管 |

## 2. boss memory 生命周期

字段：`status`（active/superseded）、`supersedes_id`、`evidence`、`importance`、`updated_by`。

- 新信息变化 → `supersede`：旧条目置 `superseded`，新条目指向旧 id，历史保留；
- `read` 默认只返回 active，并给出同类冲突提示；
- 已失效条目不能再次 supersede；
- 证据 `evidence` 存消息/验收 id，便于追溯。

## 3. Curator（一次性 LLM 任务）

不是常驻 agent，不挂会话和 memory：

```
事件 → hub 组装上下文 → 一次模型调用 → 结构化输出 → hub 校验/应用 → audit
```

- 依赖：`@earendil-works/pi-ai`（原生 OpenCode Go provider，自动处理 provider 细节）；
- 模型：默认 `opencode-go/deepseek-v4.1-flash`；
- 输入：最近 boss/leader 直聊（游标之后）、active boss memory、项目 profile、需求/验收摘要；
- 输出：`{profile?, operations:[add/update/supersede/noop]}`，每条带 evidence；
- 应用：profile 覆盖写，boss memory 写/更新/失效；写 audit 和 trace；
- 任务表 `curator_jobs`：游标、状态、输出、错误、重试次数；
- 失败不阻塞主流程，下一次事件按冷却重试。

## 4. 触发

- 手动：`POST /api/curator/run { projectId?, trigger?, force? }`；
- 自动（v0）：直聊静默 30 秒后，若有新消息，watcher 为对应项目跑一次；
- 验收裁决后：API 裁决完成后异步触发（trigger=acceptance:accepted/rejected，force 重跑）；
- 需求关闭后：accepted 且 workflow 关闭需求时触发（trigger=requirement-close）；
- 预留：新需求开始前。

## 4.1 v0 验证记录（2026-11-27）

- 真实模型跑通：26 秒完成一次 curator，产出一条 profile 与 2 条 boss memory 操作；
- 第二次 smoke：直聊 30 秒后触发，profile + 已确认口径/偏好/否决写入成功；
- boss 下一条直聊的投递信封里已带上 profile、boss memory、最近决策，leader 不需要额外调用；
- 已知问题：模型会给出缺字段的 `update` 操作，解析器按 warning 跳过；语义重复（同一信息换个说法）仍可能新增，需要后续 consolidation 收紧。

## 5. 注入（让 agent 真的用）

- boss 直聊投递时附带 `buildMemoryBrief`：项目 profile + boss memory + 最近决策（≤1600 B）；
- `requirement_read` / `task_read` 返回 `memoryBrief`；
- `boss_memory_read` 返回摘要与冲突；
- `memory_capture` / `boss_memory_add` 返回相似旧条目（后续实现）；
- 不依赖 agent 主动调用，也不需要为频繁更新的 profile 重启 agent。

## 6. 权限与边界

- curator 只在 hub 进程内运行，无房间、无对话、无 MCP 工具；
- 只读写 profile / boss memory / knowledge 索引；不能改代码、任务、需求；
- 变更全部带 `actor=curator` 和 source，可审计；
- Mastra/xsai 等 agent 框架暂不引入；curator 固定为一次性任务。

## 7. 未完成

- 验收/关闭/新需求触发；
- `memory_capture` 写前查重与自动 consolidation；
- boss memory 冲突检测的 UI 展示；
- 语义检索（条目变多后考虑 sqlite-vec）。
