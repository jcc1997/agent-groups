# 文档索引

这个仓库既是产品，也是一个用 Hub 开发 Hub 的项目。先看你要什么，再找文档。

## 我要用 Agent Groups

| 文档 | 看什么 |
|---|---|
| [方法论](concepts.md) | 怎么组织人、怎么推进事，Hub 提供什么，第一次怎么用 |
| [使用手册](guide/boss-usage.md) | 每个界面怎么用 |
| [运维手册](guide/operator.md) | 安装、数据目录、token、配置、升级、日志 |
| [常见故障](guide/troubleshooting.md) | 出问题时先看这里 |
| [分布式节点](guide/distributed-node.md) | 把 Agent 放到其他机器上 |
| [macOS 防休眠](guide/node-keep-awake.md) | 节点怎样避免因休眠停下 |
| [部署指南](guide/deploy.md) | 公网部署、TLS、备份与回滚 |

## 我们这个项目

人和 Agent 都从 [AGENTS.md](../AGENTS.md) 开始，照里面列出的 skill 做。想看一个项目接入 Hub 后怎么写自己的 Playbook，`project/` 就是例子。

| 文档 | 看什么 |
|---|---|
| [当前目标](project/strategy.md) | 这个阶段要交出什么，先做什么 |
| [restart 设计](project/prd.md) | 产品 restart 的需求和设计，设计已定，正在按 issue 实施 |
| [Playbook](project/playbook.md) | 我们的六个词具体是什么 |
| [验证入口](engineering/ci.md) | 各项检查覆盖什么、不同改动要加跑什么 |
| [发布、回退和事故](engineering/release.md) | 合并之后怎么上线，出问题怎么办 |
| [质量待办](engineering/improvement-plan.md) | 还没完成的工程质量事项 |
| [线上同步](guide/live-sync.md) | 合并后怎样同步 Playbook 和内置 skill |

## 我要理解系统

除术语外，这些文档描述**代码现在的行为**，与代码在同一个 PR 里更新。

| 文档 | 看什么 |
|---|---|
| [术语](glossary.md) | 每个术语是什么、谁会看到。意思由 Hub 定，具体写什么由项目的 Playbook 定 |
| [架构](architecture.md) | Hub 与 Node、数据、权限、MCP 工具 |
| [协作指引](collaboration.md) | 提示词分层、Persona、内置 skill、权限 |
| [Runtime](runtime.md)、[接入标准](runtime-integration-standard.md) | 各 Runtime 的现状和准入要求 |
| [issue 归属](engineering/issue-ownership.md) | issue 归哪位 Leader，怎样转移，在途保护 |
| [投递语义](engineering/delivery-semantics.md) | 消息投递保证什么。[死锁调查](engineering/delivery-deadlock-investigation.md)、[恢复方案](engineering/delivery-recovery-plan-A.md)、[Hub 与 Node 双向通信](engineering/hub-node-dual-channel-design.md) |
| [E2E 隔离](engineering/e2e-isolation.md) | 浏览器测试的隔离边界 |
| [架构边界测试](../test/architecture/README.md)、[Runtime 契约](../internal/runtime/testdata/conformance/README.md)、[Web 单测](../web/test/README.md) | 三组专项测试 |

## 背景

- [创始人来信](../FOUNDERS-LETTER.md)：为什么做它
- [自举案例](engineering/self-bootstrap-case.md)：我们用自己建设自己的经验
- [延后能力](future/README.md)、[历史资料](history.md)、[CHANGELOG](../CHANGELOG.md)、[安全说明](../SECURITY.md)
