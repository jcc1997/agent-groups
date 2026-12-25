---
name: feature-acceptance
description: Hand a complete result to Boss for acceptance, and report progress. Use only after integration testing (P0 first round, full second round).
---

# 交给 Boss 验收

> **读者**：Leader——向 Boss 交验收和报进度时用。Boss 看的是验收卡（[submit.md](references/submit.md)），不是这份 skill；Niuma 不读这份。

**Boss 只验收完整的结果。** 基础模块（地基、页面框架、沟通、Runtime、项目管理等单个模块）不送 Boss 验收，合并后在进度里报一声。fake runtime 是我们自己跑自动用例和演示用的工具，不是给 Boss 验收的东西。

两轮验收（[PRD](../../../docs/project/prd.md) 7.6）：

- **第一轮**：集成测试跑通 P0（F1–F4）之后。
- **第二轮**：P1（F5–F22）和真 Agent 试跑（T1–T5）之后。

写法见 [references/submit.md](references/submit.md)：说清**在验收环境你会看到什么**、**这次请你验收什么**，对照 Frame 的「怎样算完成」逐条。不贴原始日志和完整 diff。

## 平时报进度

按任务状态（task-by-task）：一行一个在途模块或 task——名字、状态、变了什么/下一步；只列卡住的和要 Boss 拍板的。没变化的不写，细节放链接。带上每个 task 的耗时和 tokens。

## 打回和通过

- **打回**：在原 issue 上修，重新提交更新同一张卡；新增范围另开 issue。
- **通过**：rebase 最新分支、重跑受影响的检查、合并、汇报合并 SHA；要上线的按[发布流程](../../../docs/engineering/release.md)取得授权。
