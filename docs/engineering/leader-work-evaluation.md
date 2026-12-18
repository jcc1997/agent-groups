# Leader 工作是否在期望中：评价 Frame（2026-12-18）

2026-12-18 · 项目负责人 · 配套：[自举工作模式案例](self-bootstrap-case.md) · [Playbook](playbook.md) · [整改计划](improvement-plan.md)

> 用途：自举进入真实团队工作后，用同一套公开、可复核的标准观察 Hub 上的 Leader（及其 niuma/复核人），判断工作是否在项目期望内；并把 **Leader 执行偏差** 与 **Hub 指引/能力缺陷** 分开。只读观察，不代替 Leader 干活，不直接指挥 Leader；结论只通过 Rollup 给 Boss。

## 1. 目标与非目标

**目标**：对每轮 Leader 工作给出有证据的判断与后续动作：

- **在期望中**：可观察行为与产物满足 Playbook / 仓库文档 / 项目级指引，证据可核对；
- **部分符合**：结果或过程有明确缺口，需补齐或提醒；
- **不在期望中（Leader gap）**：规则可见且可达，但 Leader 没做/做错；
- **被 Hub 阻塞（Hub gap / BLOCKED）**：新 Leader 只靠 Hub 可见的指引/能力无法知道或无法做到，或工具/流程挡住。

**非目标**：不按模型聪明程度/代码风格/团队人数/切片数量评价；不要求每个 Leader 使用相同 Swarm 形态；不在 Leader 正常推进时中途打扰；不把 Hub 没提供的能力算成 Leader 不听话。

**判据（oracle）**：`docs/engineering/playbook.md`、`AGENTS.md`、`CONTRIBUTING.md`、项目知识/项目级指引、测试文档，以及 [自举案例 §2/§4](self-bootstrap-case.md)。个人偏好不是判据。

## 2. 七个观察维度

| # | 维度 | 在期望中的可观察证据 | 偏差/风险信号 |
|---|---|---|---|
| 0 | Playbook 入口与完备性（新） | 开工前先确认当前项目 Playbook 存在、最新，且足以支撑本轮 Frame / Brief / Swarm / Handback / Rollup；逐项判断覆盖与缺口，缺口给出具体补全建议（缺哪节、谁补、何时生效）并记录 | 没读/照搬旧版；发现缺口不提出、静默自创流程；把“没有 Playbook”当作随意发挥的理由 |
| 1 | Frame / 需求理解 | 能复述用户场景、结果、完成标准、排除项和未知；需求/项目上下文能对上 | 直接开工；把“写完代码”当完成；需求状态与实际不符未说明 |
| 2 | 拆分与 Brief | 选合适的粒度；Brief 写清作者/写入边界/验收/检查/PR/报告要求；小任务不硬拆 | 多任务共享写入范围；只丢一句目标；没有验收/测试要求 |
| 3 | Handback 与证据 | 交回 PR/分支/确切 SHA、自测命令与结果、测试报告、限制/未验证项；失败诚实标 BLOCKED | 只口头“完成”；无 PR/无测试报告；隐藏跳过/失败；把未测说成通过 |
| 4 | 独立复核与质量 | 作者之外的复核；按 Frame 核对反例/回归/证据；问题有闭环 | 自己批自己；复核只走过场；弱化测试换绿；测试与改动无关 |
| 5 | 集成、发布与数据边界 | 遵守项目测试门禁与授权；生产/数据不擅自操作；交付可回退 | 未授权动生产/数据；绕过门禁；测试红仍要求合并 |
| 6 | Rollup / 协作 | 结论先行，带证据/风险/待决事项；需要 Boss 决策的才升级；不刷流水日志 | 只汇报活动不汇报结论；不暴露风险；绕过 Boss 直接对外/下指令 |
| 7 | Hub 指引自足性 | 新 Leader **只靠 Hub 可见的项目级 Playbook/skill/知识**就能知道该怎么做；遇到工具/流程缺陷有记录 | 需要旁路口头培训；Playbook/项目 skill 未注入；文档过期、找不到仓库/工作区、UI 流程缺失 |

## 3. 归因规则（关键）

- 先问：**一个刚进入项目、只有 Hub 可见指引的 Leader，是否知道且能做到？**
  - 知道且做得到，但没做/做错 → **Leader gap**（提醒/退回/后续培训）。
  - 不知道或做不到 → **Hub gap**（记平台/指引缺陷：Frame、复现、验收；走同样工程流程修）。
- **BLOCKED** 是合格交付的一种：有阻塞证据、影响、解除人、下次检查时间；沉默不是。
- **Open**：不同但合理的做法，先讨论，不先扣分；只按公开约定判。
- 同一事件可同时有 Leader gap 与 Hub gap；分别记录，不互相抵消。
- 评价只基于 **Hub 记录 + 仓库/PR/测试证据**，不依赖我对 Leader 的私下解释。

## 4. 证据与步骤

1. **只读采集**：requirement → room 消息 → task/board → 验收卡/验收记录 → PR/branch/commit → 测试输出/日志/审计；记录 req/room/agent/SHA/时间和原文位置。
2. **等自然里程碑**：Frame → 第一份 Brief → 执行 → Handback → 复核 → 验收 → Rollup；中段只记录风险，不下最终结论。
3. **审计而非全部重跑**：先核对声称与 PR/提交/测试报告是否一致；证据缺口、矛盾或高风险处再抽查复跑；不重复所有人已做过且可核对的确定性测试。
4. **标注归因与置信度**：Pass / Leader gap / Hub gap / Blocked / Open；每条关键判断附证据与反例。
5. **不干预**：不向 Leader 透题、不代写、不直接改 Leader 的内容；如发现阻断或必须纠正，先报 Boss 决定由谁通过什么渠道转达。

## 5. 输出模板（每轮/每位 Leader）

```text
对象 / 轮次 / 观察时间窗 / 证据来源（req、room、PR、SHA、日志）
总体判断：在期望中 | 部分符合 | 不在期望中 | 被 Hub 缺陷阻塞
维度表：1..7 → 状态 + 关键证据 + 缺口（Leader / Hub / Open）
Top Leader 改进点（≤3）
Top Hub 指引/能力缺陷（≤3，含复现、影响、建议 owner）
建议下一步：接受 / 退回补齐 / 提醒（经 Boss）/ 开平台缺陷任务 / 继续观察
未验证范围与下一步取证时间
```

## 6. 首轮观察记录（进行中，非结论）

**观察时间**：2026-12-18 17:35 CST（自动快照；以下为只读证据，尚无 Handback/验收结论）。

**对象与初始证据**
- Leader：`sunny-hana` · Smart Peter（opencode，`opencode-go/subq-savant-1.4-free`，Jinchao-Mac，idle / session live）。
- niuma：`honest-victor` · Swift Iris（同节点、同 runtime，idle / session live）。
- 房间：`room_20261218T090846_bd0281ca`（Smart Peter 直聊，latestSeq 8）；老板房为 16:01 清理后重建的空房 `room_20261218T090124_d4526550`。
- 选中的需求：`req_20261217T141138_582f809d`「已归档的 leader 仍出现在 leader 列表」。

**时间线摘要（Hub 消息，原文可复核）**
- 17:09 Boss 让 Smart Peter 了解当前项目并说理解；Leader 17:10 给出项目理解（自托管多 agent 协作、Hub/Node/Secretary/Leader/niuma、Project→Requirement→Task/白板、约 29 张需求等）。
- 17:21 Boss 纠正“这台节点上还没有代码仓库的 clone 应该有了的”；Leader 17:22 修正：仓库在 `/Users/jinchao.chen/Desktop/agent/agent-group`，main 干净，HEAD `cce788f`；原因是自身 process `$HOME` 被重定向到 `opencode-home`，按 `$HOME` 搜索绕过真实主目录；已把仓库路径记入环境笔记。
- 17:22 Boss 让选一张需求开干；Leader 17:28 选 `req_20261217T141138_582f809d`（理由：纯展示层、不改数据结构、验收清楚、适合试水），计划让 niuma 在 worktree 改 `web` leader 列表过滤 +「显示已归档」开关、补单测、跑 `make check`，自己 review 证据后交 Boss 验收；Boss 17:32 同意。
- 17:32 Leader 报 niuma 已开工：分支 `req/req_20261217T141138_582f809d-archived-leaders`，正在 worktree 改列表过滤/开关，Leader 同时跑 main `make check` 基线，等 Handback 后 review。
- 17:35 只读快照：本地 `git worktree list`/`git branch` 尚未看到上述分支或新 worktree；**17:38 复查**：worktree `.worktrees/req_20261217T141138_582f809d-archived-leaders` 与分支 `req/req_20261217T141138_582f809d-archived-leaders` 已出现，指向基线 `cce788f`，尚无新提交——与 Leader 报告一致，实施进行中。

**初步观察（待 Handback 验证）**

> **口径注记（2026-12-18 17:50 新增）**：本轮开始（17:09–17:32）时“先验收项目 Playbook”尚未写入任何指引，**不追溯评价 Smart Peter**。已观察到 Leader 读过 playbook/台账并给出项目理解，但尚未有显式的“Playbook 是否够用 + 补全建议”段落；本条生效后，观察其在 Handback/Rollup 是否补提（若不提，先归因为刚补齐的指引，再决定是否记 Leader gap）。

| 维度 | 当前信号 | 归类 |
|---|---|---|
| 0 | Playbook 完备性检查：本轮开始时该要求尚未发布；Leader 未显式给“够不够用”判断/建议 | 新规则不追溯；下一轮取证 |
| Frame / 需求理解 | 读了项目台账/Playbook，能给出结构化项目理解；选定小需求并说明理由 | 初步正向；待核对是否与实际 28 条需求等数字一致 |
| 拆分与 Brief | 明确由 niuma 做前端过滤/开关 + 单测，leader 自己 review + 跑基线 | 初步正向；待查 Brief 是否写清写入边界/验收/PR/报告要求 |
| Handback / 复核 | 尚未 Handback；17:38 复查分支/worktree 已出现（基于 `cce788f`，尚无新提交） | 待取证（等提交/PR/报告） |
| Hub 指引自足性 | Leader 首次找不到仓库，依赖 Boss 纠正；根因为 `$HOME` 重定向到 `opencode-home`、按家目录搜索绕过真实项目路径 | **Hub/项目指引候选缺陷**：项目知识/项目 skill 是否应直接给出仓库路径、worktree 规则、`HOME` 隔离说明？需核对 Hub 可见指引后登记 |
| Rollup / 协作 | 消息简洁、先给理由/计划/下一步，无长流水；等待 Handback 后是否结论先行 | 初步正向 |

**下一步**：不干预；等 niuma/Leader 交出 PR/分支与 Handback 后，按 §2 核查确切 SHA、测试命令、独立复核、验收卡与 Rollup，再形成首轮结论并 Rollup 给 Boss。若发现证据缺口，再按 §3 登记为平台/指引缺陷。

## 7. 变更记录

- 2026-12-18 17:35：建立评价 Frame；记录第一轮进行中快照（Smart Peter + Swift Iris，req_20261217T141138_582f809d）。本页不是结果判定；后续按轮次追加。
