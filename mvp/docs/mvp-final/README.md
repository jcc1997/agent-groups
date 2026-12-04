# MVP 收口（Stage 0）

- 状态：**已冻结**（2026-11-27）
- 结论：MVP 目标已达成，仅作为**验证原型**；代码不再演进，不作为真实产品的基础。
- 真实产品从产品定义重新开始，工程实现另起仓库。

## 文档索引

1. [MVP 报告](conclusions.md)：从零了解项目、MVP 做了什么/验证了什么/后续方向（MVP 阶段唯一参考文档）。
2. [v2 输入](v2-inputs.md)：产品/技术/工程决策清单与下一阶段入口条件。
3. [证据索引](evidence.md)：运行记录、指标、测试与关键报告的位置。
4. [v2 路线图](../../../docs/roadmap-v2.md)：Stage 0–5 的推进计划与决策日志。

## 图表

- 产品/运行架构：`docs/diagrams/mvp-product-architecture.png`
- 模块架构：`docs/diagrams/mvp-module-architecture.png`
- 核心流程：`docs/diagrams/mvp-core-flow.png`
- 记忆流程：`docs/diagrams/mvp-memory-flow.png`

## 一句话结论

> MVP 验证了「boss → leader → niuma → 房间/交付/验收 → 关闭」这条链路和角色模型；同时暴露了真实产品必须重新解决的工程问题：可观测性、记忆注入、agent 生命周期、成本与安装分发。

## 仓库状态

- 当前目录没有 git 历史，MVP 以目录快照形式保留；
- v2 另起独立 git 仓库，只继承 `docs/mvp-final/` 与明确列出的内容资产（skills/prompts/流程/数据）。

## 冻结规则

- 不再接受功能改动；
- 只接受结论性勘误与文档修正；
- 任何真实产品工作在新仓库进行，本仓库只作为历史证据与认知资产。
