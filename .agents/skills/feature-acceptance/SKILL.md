---
name: feature-acceptance
description: Hand a complete result to Boss for acceptance, and report progress. Use only after integration testing (P0 first round, full second round).
---

# 交给 Boss 验收

> **读者**：Leader——向 Boss 交验收和报进度时用。Boss 看的是验收说明（[submit.md](references/submit.md)），不是这份 skill；Niuma 不读这份。

**Boss 只验收完整的结果。** 基础模块（地基、页面框架、沟通、Runtime、项目管理等单个模块）不送 Boss 验收，合并后在进度里报一声。fake runtime 是我们自己跑自动用例和演示用的工具，不是给 Boss 验收的东西。

按「Agent 也是用户」的共识（原 `docs/project/agent-as-user.md` 已于 2026-12-30 过期删除，历史见 Hub 项目知识库 git 历史），验收和报进度同时看两条：平台作为普通软件的质量（自动检查的真实结果）+ Agent 作为用户的合理性（静态检查与真实试跑观察到的摩擦点：误解、报错、重试、绕路、空转、token/耗时等）；真实试跑是首批用户测试，不把平台缺陷算成模型问题，也不写没验证过的结论。

两轮验收（原 PRD 7.6，PRD 已过期删除）：

- **第一轮**：集成测试跑通 P0（F1–F4）之后。
- **第二轮**：P1（F5–F22）和真 Agent 试跑（T1–T5）之后。

## 当前请求/裁决流程

- 单个 task 由 Niuma 在团队房间用 `room_say` 的 `request` part（`kind: "handback"`）交给 Leader 审核；Leader 完成后在 Leader 房间发 `kind: "final_rollup"` 请求（`issueIds` 列出要验收关闭的 issue，`body` 写结果与证据，可选 `url`），请 CoS/Boss 验收。值得新增的 issue 发 `kind: "proposal"` 请求。
- 裁决由请求接收方或 Boss 做出：批准或拒绝；拒绝须在同一条消息带文字理由。同一请求只接受第一次裁决（重复返回 `CONFLICT` 并带 `details.actual`），请求可撤回。批准 `final_rollup` 后对应 issue 置 `accepted` 并关闭。
- CoS 用 `work_overview` 查看所有等待裁决的 `final_rollup`/`proposal`；请求状态变化通过消息投影和通知到达，Boss 在页面的 Request/Decision 卡上裁决（同一 HTTP 消息入口写 `decision` content part）。旧的验收卡、独立验收页面和旧验收工具已移除；证据来自当前 request/decision、通知与 `work_overview` 用例。

写法见 [references/submit.md](references/submit.md)：说清**在验收环境你会看到什么**、**这次请你验收什么**，对照 Frame 的「怎样算完成」逐条。不贴原始日志和完整 diff。

## 平时报进度

按任务状态（task-by-task）：一行一个在途模块或 task——名字、状态、变了什么/下一步；只列卡住的和要 Boss 拍板的。没变化的不写，细节放链接。带上每个 task 的耗时和 tokens。

## 打回和通过

- **打回**：在原 issue 上修，重新提交新的 Final Rollup 请求（不新建重复 issue）；新增范围另开 issue 或发 Proposal。
- **通过**：rebase 最新分支、重跑受影响的检查、合并、汇报合并 SHA；要上线的按[发布流程](../../../docs/engineering/release.md)取得授权。
