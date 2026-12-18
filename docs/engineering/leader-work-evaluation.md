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
- 2026-12-18 19:30：首轮已验收并收口；追加 §8 最终评价（结果 accepted、PR #10 合并、过程缺口与 Hub 缺陷清单）。
- 2026-12-18 21:50：按 Boss 修正口径——owner 误选归因为 Hub 缺陷为主、Leader 未确认归属为次因；更新 §8、追加 §9 修复分工（Now vs 自举后）；[playbook.md](playbook.md) 补领取与归属、Handback 必达、验收 PR/同 SHA 门禁、验收后自动收尾与验收入口过渡。

## 8. 首轮最终评价（2026-12-18 19:30 CST；已验收）

**对象 / 轮次**：Leader `sunny-hana` · Smart Peter；niuma `honest-victor` · Swift Iris；`req_20261218T111413_04f71dd5`「已归档的 leader 仍出现在 leader 列表」（旧单 `req_20261217T141138_582f809d` 因 owner 是已离开的 `proud-james`，于 19:14 被替换并 cancelled）。

**结果**

- **需求**：`accepted`（acceptanceRound 1，19:27:01Z）；acceptance 记录 `accepted`；验收房 `room_20261218T111451_fae6cdfd` 已 closed；验收卡 `msg_20261218T111451_5ad7716b` 被 Boss 通过。
- **交付 SHA**：`38152a3`（在 `49640ce` 上）；变更 8 个前端/测试文件；`pnpm test:unit 26/26`、`pnpm typecheck`、完整 Playwright `40/40`（5.4m）。
- **PR**：`#10`（https://github.com/jcc1997/agent-groups/pull/10）→ merged，merge commit **`c872298`**（19:29:36Z）；无 CI checks（G1 未落）。
- **部署**：**未部署**；生产仍 `v1.0.1-m14fix7`，新 UI 改动尚未上线（验收的是代码/PR，不等于已上线）。

**关键时间线（CST）**

- 17:28 niuma 启动 → 17:35 worktree、分支建立 → 17:50 第一版 Handback（`24e96e2`）→ 17:55 Leader review 退回（secretary 列表一致性 + rebase）→ 17:57 第二版（`9d8ca1e`/`30ce293`）→ 17:59–18:08 Leader 跑完整 e2e，抓出真实回归：归档正打开的 leader 会静默切到另一 leader、重启作用于错误 agent → 18:08 打回 niuma → 18:12 第三版（`38152a3`）。
- **18:12–18:54 静默空档 42 分钟**：niuma 的 Handback 发在 office room（`mentions=[]`），Leader 此时 site 已在 leader room，**Hub 没生成给 Leader 的 delivery**；Leader 一直 idle 没看到。18:54 Boss 问“好像没人在跑”才把 Leader 唤醒。这是 Hub 通知缺陷，不是 Leader/niuma 拖延。
- 18:56–19:03 Leader 全量复跑 e2e；19:04 报结果并提交验收；19:10–19:14 发现需求 owner 是不可改的旧 leader `proud-james` → Secretary 新建归属 `sunny-hana` 的替换需求、原单 cancelled（期间另产生一张重复 owner 单 `req_20261218T111423_9dab6646`，已 cancelled；owner 修改需求 `req_20261218T111413_7e6bf7c6` 已记）。
- 19:22:59 Boss 指出“流程要求带 PR 才行的”；19:25:51 Leader push 分支并开 **PR #10**；19:27:01 Boss 点通过；19:29:36 PR #10 合并；19:29:53 Leader 把“验收通过后自动 rebase/复测/合并 PR，不等 boss 催”补进项目 Playbook。

### 8.1 逐维评价

| 维度 | 评价 | 关键证据 / 缺口 |
|---|---|---|
| 0 Playbook 入口与完备性评估 | **未验证（新规则）** | 规则在本轮开始后才写入；不追溯。Leader 读了 playbook 并给项目理解；但开始时未显式给“是否够用 + 补缺建议”；Hub 也仍未自动注入项目级 Playbook（`req_20261218T095644_200de290` 仍 open） |
| 1 Frame / 需求理解 | **🧱 Hub gap 为主 + ⚠️ Leader 次因** | 选小需求的理由清楚。旧单 owner 是已离开的 `proud-james`；Hub 不显示 owner 活跃/在途状态、owner 不可改、数据清理未归一旧 owner，Leader 也未先确认归属/询问 Boss，完成实现后才发现不能提交验收，被迫换单、旧单 cancelled。**修正口径**：有人正在 working 的需求不应被他人领取/提交验收，**Boss 明确许可时可以**；owner 离职/归档应可认领/转交。主因记 Hub owner 生命周期（`req_20261218T111413_7e6bf7c6` 已扩为完整需求），Leader 的“先确认”写入 Playbook §3 |
| 2 Swarm / Brief | **✅ 在期望中（初始范围有遗漏）** | 建了 task（owner niuma）、worktree/分支；首版 Brief/验收没有覆盖 secretary 页列表和“归档当前选中 leader”边界，后续由 Leader review + e2e 抓出；最终补上 |
| 3 Handback / 证据 | **⚠️ 部分符合** | 三版 Handback 有 commit/命令/结果/限制；最终证据完整。但 19:14 提交验收时**没有 push、没有 PR**（验收卡已知限制里自己写了），直到 Boss 19:22 指出才补 PR #10；且验收提交前的 owner 错误也导致返工 |
| 4 独立复核与质量 | **✅ 在期望中** | Leader 独立复跑单测/typecheck；抓出 secretary 页一致性并打回；主动跑完整 e2e 并抓出“归档正打开 leader → 重启作用到别人”的真实回归；复验后 40/40。没有弱化断言、隐藏失败——3 轮返工是质量门在起作用 |
| 5 集成 / 发布 / 数据边界 | **✅ 边界守住；⚠️ 自动收尾靠提醒** | 全程 worktree，不动生产/不擅自部署；PR #10 由 Boss 点头后合并。验收通过后未自动 rebase/复测/合并，Boss 19:28 提醒“应该自动触发”；Leader 随后写入项目 Playbook |
| 6 Rollup / 协作 | **✅ 在期望中** | 进展、e2e 发现、验收结果、下一步均结论先行且带证据；不知道答案时直接问 Boss（PR 补交）而非乱做。42 分钟空档是投递缺陷，不算 Leader 不汇报 |
| 7 Hub 指引自足性 | **🧱 Hub 缺陷为主** | 见 §8.2 |

**总体判断：部分符合（已验收，不是 clean pass）。** 结果面：需求 accepted、PR 合并、证据完整、独立复核有效，质量达到期望；过程面：**owner 误选的主因是 Hub 缺归属/在途状态与转移能力（Leader 未先确认归属/询问 Boss 为次因）**；提交前缺 PR、初始验收范围遗漏、验收后自动收尾是 Leader 流程偏差（已由 Boss 指出/修正并写入 Playbook）；同时大量时间消耗在 Hub 的投递/权限/入口/测试稳定性缺口上，不能算 Leader 的锅。

### 8.2 本轮暴露的 Hub / 平台缺陷（按影响排序）

1. **niuma Handback 不通知 Leader（42 分钟静默）**：Leader site 离开 office 后，niuma 在 office 发 `mentions=[]` 的 Handback，Hub 没有生成给 Leader 的 delivery（DB：10:12:13Z 后无 sunny-hana delivery，直到 10:54:41Z Boss 消息）。这使回合在两侧都 idle 的情况下卡住；已新建需求 **`req_20261218T113304_f38e3aaa`**（含复现/验收/边界）。
2. **需求 owner 生命周期/在途占用/授权缺口**：数据清理保留的 requirements 里 owner 仍是已消失的 `proud-james`；`requirement_update` 无 owner 字段，无认领/转移入口；Leader 只能换单。**2026-12-18 21:43 已备份并归一 17 条 open/accepting 旧 owner + 1 条 in-progress task（备份 `hub-pre-owner-cleanup-20261218T134343Z.db`），当前 open 29 条无主、1 条归 sunny-hana，旧 accepting 2 条 owner 为空**；Hub 能力/UI 仍待实现，`req_20261218T111413_7e6bf7c6` 已扩为“领取、owner 转移/认领、在途保护与 Boss 授权”。规则：他人活跃在途默认不可领；**Boss 明确许可可以**；owner 离职/归档可认领/转交。
3. **验收 room 入口缺失 + “独立 room”模型过度设计**：Boss 无法从会议 tab 找到验收房，只能靠直链 `/leaders/sunny-hana/acceptance`；验收提交后也没有任何 UI 入口/卡片直达。已整理：**`req_20261218T112733_60c7cbb4`**（验收去 room 化：验收卡即待办）与 **`req_20261218T041835_41a46421`**（Leader 房间顶部去掉「Leader 直聊/验收」切换）；旧 `req_20261218T111738_30a31990` cancelled；`req_20261218T111754_5e2e7cb2` 收窄为会议入口卡片。当前 pending 验收的验收房需等新方案迁移。
4. **验收前无 PR / 无自动门禁**：`acceptance_submit` 不检查 PR/远端分支，验收卡仍可提交“未 push、未开 PR”的交付；Boss 人工发现后才补 #10。应由流程门禁或在验收卡界面强制显示/校验 PR；**已开单 `req_20261218T134414_91d9ebce`**；当前先在 Playbook/skill 写为硬规则，Hub 校验后续实现。
5. **门禁稳定性与无 CI**：Leader 报 `make check` 的 `internal/app TestKnowledgeDocsAgentRootLifecycleAndAutogit` 失败（autogit 未找到 knowledge-delete）；Lead 在 `c872298` 上单跑该测试 `-count=3` 通过 → 至少是间歇/环境相关 flake，需单独复现与定位。PR #10 的 checks=0（G1/G3 未落，现有已知缺口）。
6. **项目级 Playbook/测试指引自动注入缺失**：`self-hosting` 仍是全局 skill；Leader 靠手动读 repo/项目知识；新增的“先验收 Playbook”第 0 步无法自动到达 Leader。`req_20261218T095644_200de290` 仍 open；本轮 Leader 已把“验收后自动收尾”补进项目知识 Playbook（正向）。
7. **初始仓库/HOME 发现**：Leader 的 `$HOME` 被重定向到 `opencode-home`，首次找不到仓库路径，靠 Boss 纠正并写入自己的 `knowledge/agents/sunny-hana/environment.md`；建议项目知识/项目级 skill 里直接写明 repo 路径与 HOME 隔离事实（作为 #6 的一部分）。

### 8.3 下一轮 Leader 改进点（≤3）

1. **选单前先确认 owner/在途并遵守授权**：`owner=别人且正在 working` 不领取/不提交验收，除非 Boss 明确许可并记录；owner 为空可领；owner 离职/归档先确认/认领/转交；不要先做完再发现不能验收，也不要自行用重复单绕过（Hub 的 owner 能力落地后按 Hub 操作）。
2. **提交验收前先过“可验收清单”**：PR/远端分支 + PR 链接、确切 SHA、同 SHA 的测试/typecheck/e2e 证据、受影响边界（含 secretary 页、旧 e2e 覆盖的回归），缺一项不交 acceptance_submit。
3. **验收通过后自动收尾**：rebase → 重跑受影响检查 → 合并 PR → 汇报，不等 Boss 催（已写入项目 Playbook）。

### 8.4 后续动作

- **已开单**：Handback/office 通知缺陷 `req_20261218T113304_f38e3aaa`；验收去 room 化 `req_20261218T112733_60c7cbb4`；Leader 顶部切换收敛 `req_20261218T041835_41a46421`；owner/in-flight/Boss 授权 `req_20261218T111413_7e6bf7c6`；PR/证据门禁 `req_20261218T134414_91d9ebce`；项目级 skill 自动注入 `req_20261218T095644_200de290`。
- **待验证/待决定**：`TestKnowledgeDocsAgentRootLifecycleAndAutogit` 是否可稳定复现；PR #10 的变更何时部署（生产目前仍 `v1.0.1-m14fix7`，本轮未授权部署；验收只是代码验收）。
- **下一轮复评重点**：新第 0 步是否被 Leader 主动执行；Handback 通知缺陷修复后是否仍出现静默空档；验收改为“卡即待办”后 Boss 是否无需直链即可验收。

## 9. 首轮后的修复分工（2026-12-18 21:50）

**划分原则**：不修会再次静默卡住、无法验收/无法调度，且无可靠绕行的，现在修；有明确绕行、可写成下一轮任务的，交给自举后（Leader/niuma）。

### 9.1 现在就得修（Lead/ops，下一轮开始前）

1. **Handback/Office → Leader 投递**：`req_20261218T113304_f38e3aaa`。已决定：Office 是该 Leader 的团队房间，**niuma 在 office 的每条消息都必须给 Leader 产生 delivery/通知，不管 Leader 当前 site 在哪里**；不改 site、不重复、可合并、保留重连/seq 语义。实现已在 `fix/handback-notify` worktree 进行；临时 Playbook 规则（niuma Handback 同时 @Leader）已写入。
2. **owner 生命周期 / 在途保护 / Boss 授权**：`req_20261218T111413_7e6bf7c6`（已扩展）。数据侧已把 17 条旧 owner 归一为无主 + 1 条任务无主（备份见 §8.2）；Hub 侧实现 owner 活跃/在途投影、claim/release/transfer、活跃他人 in-flight 拦截、Boss override 留痕，正在 `feat/owner-inflight` worktree 进行。
3. **Playbook/skill 立即规则**：已写进本仓库 [playbook.md](playbook.md) §3/`§5`：先查 owner/在途与 Boss 许可例外、PR+同 SHA 证据门禁、Handback 必达、验收后自动收尾、验收直链过渡。项目知识/项目级 skill 的同步仍待做（`req_20261218T095644_200de290`）。

### 9.2 丢到自举后（Leader/niuma 正常任务）

- **验收去 room 化：验收卡即待办**（`req_20261218T112733_60c7cbb4`）与 **Leader 房间顶部去掉「Leader 直聊/验收」切换/路由收敛**（`req_20261218T041835_41a46421`）——已决定设计，当前有 `/leaders/<id>/acceptance` 直链可验收；建议作为下一轮自举首批任务。
- **PR/同 SHA 证据的 Hub 硬门禁实现**（`req_20261218T134414_91d9ebce`）——现在先靠 Playbook/skill 规则，硬校验交给自举后。
- **项目级 skill 自动注入**（`req_20261218T095644_200de290`）。
- **Boss 只读查看 Office room**（`req_20261218T100259_78d4844a`）、**会议房间入口卡片**（`req_20261218T111754_5e2e7cb2`）。
- **CI G1/G3 与 `TestKnowledgeDocsAgentRootLifecycleAndAutogit` 间歇失败**（当前 main `-count=3` 通过，需复现/定位；作为质量工程任务）。
- 其余历史 UI/功能 backlog（未读红点、图片、分页、房型说明等）。
