# Stage Extra：延后能力

- 状态：规划中，**不属于 v1 / Stage1–5**
- 日期：2026-12-15
- 入口：[CR-002](../changes/CR-002-container-deferred.md)

这里存放**本期明确不实现**、但未来可能独立上线的能力规划。Stage Extra 不是 Stage5 的一部分，也不阻塞 v1 发布。

## 规则

1. 不进入 Stage1–5 的产品范围、设计合同、实现里程碑和发布门禁；
2. 每项能力先验证真实使用场景，再决定是否启动；
3. 能独立上线就独立发布，不拖 v1；
4. 若能力需要扩展机制，优先评估 AG 级 plugin/capability 系统，而不是继续往核心堆工具；
5. 启动前重新走一遍 Stage1/2 的需求与 ADR，不直接拿本目录当实现合同。

## 目录

| 能力 | 文档 | 状态 |
|---|---|---|
| 容器 / 镜像交付（Hub 镜像源 + Node/外部部署） | [container-delivery.md](container-delivery.md) | 延后，未排期；需要先验证场景 |
| AG 能力插件系统（capability plugin） | [plugin-system.md](plugin-system.md) | 研究项，未决策 |

## 为什么移出 v1

容器/镜像/exec 是 **agent 能力增强**，不是“一个人管理一支 AI 团队”的核心闭环：

- 真实使用场景和收益尚未验证；
- 可以完全独立于 v1 发布；
- 本质上可能属于更大的插件/外挂能力体系，不应先硬编码进核心；
- v1 已有 runtime 原生 shell/工具，可以先满足基础执行与交付。
