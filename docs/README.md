# 文档索引

这个仓库既是产品，也是一个用 Hub 开发 Hub 的项目。先看你要什么，再找文档。

## 从这里开始

人和 Agent 都从 [AGENTS.md](../AGENTS.md) 开始，照里面列出的 skill 做。当前阶段的目标见 [当前目标](project/strategy.md)，产品设计见 [restart 设计](project/prd.md)，本仓库自己的协作约定见 [Playbook](project/playbook.md)。本仓库的 skill 在 [.agents/skills/](../.agents/skills/)（`bootstrap`、`ship-change`、`feature-acceptance`、`ui`）。

## 我们这个项目

| 文档 | 看什么 |
|---|---|
| [当前目标](project/strategy.md) | 这个阶段要交出什么，先做什么 |
| [Agent 也是用户](project/agent-as-user.md) | 产品共识：Boss 和 Agent 都是平台用户；程序化正确性 + Agent 用户合理性两条验证路径，真实试跑是首批用户测试 |
| [Agent 用户静态 review 记录](project/static-reviews/) | 从试跑问题扩散，按 Hub 产品层 / AG 项目自身层记录静态检查发现与处理 |
| [Restart 全局静态 review（2026-12-27）](project/static-reviews/2026-12-27-global-review.md) | 产品需求、UI、后端代码、Runtime/Node、性能安全可靠性、Agent 用户、项目工程 7 层并行审查汇总（114 条发现与发布阻断清单） |
| [Restart 架构静态 review（2026-12-28）](project/static-reviews/2026-12-28-architecture.md) | 按 improve-codebase-architecture 方法对 Go 核心、Runtime/Node、Web 前端的模块深度/seam/locality 审查（19 个候选与 Top recommendation） |
| [restart 设计](project/prd.md) | 产品 restart 的需求和设计，设计已定，正在按 issue 实施 |
| [Playbook](project/playbook.md) | 我们的六个词具体是什么 |
| [验证入口](engineering/ci.md) | 各项检查覆盖什么、不同改动要加跑什么 |
| [前端测试分层与去重（#68 T3）](engineering/frontend-test-strategy.md) | jsdom vs 浏览器边界；15 组 Vitest↔Playwright 重叠候选的决定与文件级迁移清单 |
| [发布、回退和事故](engineering/release.md) | 合并之后怎么上线，出问题怎么办；发布检查表与真实 runtime 证据检查点 |
| [运维 runbook](engineering/runbook.md) | 干净主机安装、凭据注入、Caddy/TLS、备份恢复、升级回滚、节点升级、卸载与数据保留 |

## 我要理解系统

除术语外，这些文档描述**代码现在的行为**，与代码在同一个 PR 里更新。

| 文档 | 看什么 |
|---|---|
| [术语](glossary.md) | 每个术语是什么、谁会看到。意思由 Hub 定，具体写什么由项目的 Playbook 定 |
| [架构](architecture.md) | Hub 与 Node、数据、权限、MCP 工具 |
| [协作指引](collaboration.md) | 提示词分层、Persona、内置 skill、权限 |
| [角色手册（CoS / Leader / Niuma）](project/agent-as-user/role-handbook.md) | 三个角色的职责边界、System Prompt 5 层、默认 skill、工具权限边界与停止前检查 |
| [Runtime](runtime.md)、[接入标准](runtime-integration-standard.md) | 各 Runtime 的现状和准入要求 |
| [架构边界测试](../test/architecture/README.md)、[Runtime 契约](../internal/runtime/testdata/conformance/README.md)、[Web 单测](../web/test/README.md) | 三组专项测试 |

## 方法论与背景

| 文档 | 看什么 |
|---|---|
| [方法论](concepts.md) | 怎么组织人、怎么推进事，Hub 提供什么，第一次怎么用 |
| [创始人来信](../FOUNDERS-LETTER.md) | 为什么做它 |
| [历史资料](history.md) | 已移出工作树的文档与阶段记录（git 历史可查） |
| [安全说明](../SECURITY.md) | 安全边界与报告方式 |
