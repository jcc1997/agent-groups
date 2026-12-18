# 自举工作模式案例（2026-12-18）

> **用途**：后续自举时，用这个真实案例审查 Agent Groups 的 Hub / 项目指引有没有**正确引导 leader / niuma 按这套工作模式工作**，并把引导不到或工作台撑不住的地方登记成平台缺陷、走同一个流程修复。
>
> 这是一份工程基准（case / oracle），不是运行时 prompt。初稿快照 2026-12-18 15:50；**16:50 状态见 §3.2/§4/§7，19:30 首轮自举结果见 §3.2 末条与 [leader-work-evaluation.md](leader-work-evaluation.md) §8**。在途 PR / 任务以各自 Handback 和主分支为准。内容不包含 token / 密钥 / 生产凭据。

## 0. 一句话

**先定 Frame，再设计 Swarm，把每个可独立交付的切片写成有验收标准的 Brief，交给独占 worktree/分支的 subagent；收 Handback 后按 Brief 核对 PR、自测与测试报告，安排独立复核，由负责人审计证据和整合；只有获授权的动作才合并/部署；所有对外汇报通过 Boss，以结论先行的 Rollup 呈现。**

这套模式的价值在于：我把任务交出去以后，不是等别人交代码再由我补测试、补 E2E、查根因；**done 的标准在 Brief 里就写清楚，作者自证，独立复核，负责人只做审计与整合决策。**

## 1. 本轮角色与边界

| 角色 | 在本案例中是谁 | 负责 | 不负责 |
|---|---|---|---|
| Boss | 用户 | 产品取舍、目标/授权、发布与数据操作批准、最终验收；外部意见的唯一转达通道 | 盯实现过程 |
| 项目负责人 / Lead（我） | 外部架构师转为项目负责人 | Frame、拆分 Swarm、写 Brief、审计 Handback/证据、整合合并、向 Boss Rollup；紧急基础问题由我协调 | 替作者写实现、事后补作业、绕过独立复核直接吞 PR |
| 作者 / 执行人 | 实现/验证 subagent（对应 Hub 里的 leader/niuma/worker） | 在自己 worktree 内实现、写测试、推分支、开 PR、交 Handback + 测试报告 | 合并、部署、改生产数据、越界改共享文件 |
| 独立复核人 | 与作者分开的 reviewer subagent（对应另一个不被写作用域占用的 leader/niuma） | 对准确 SHA 做只读审查：diff、安全边界、测试证据真伪、可复现风险，给 APPROVE / ISSUES / BLOCKED | 帮作者改代码、自己批准自己的 PR |
| 运维/发布人 | 获得 Boss 授权的负责人 | 基线/发布检查、版本与环境切换、回滚、上线取证 | 在未授权时推正式标签或部署 |

> Hub 后续要检查：一个刚进入项目的 leader 是否能从 Hub 的项目级指引知道这些角色/边界，而不是靠 lead 在聊天里口述。

## 2. 标准工作模式（后续 review Hub 的“期望行为”）

### 2.1 Frame（先框定，不先动手）

在拆任务或写代码之前，用 5–8 句固定：

- 结果是什么、给谁用；
- “完成”的验收动作与预期；
- 本轮排除什么（非目标）；
- 已知风险/反例/未知；
- 谁负责整合/验收。

本案例的 Frame 示例（node-local tool output）：

> 大工具/知识结果必须从 Hub 传到执行该 agent 的 Node，由 Node 写入该 agent 的本地 tmp；工具结果 envelope 告诉 agent node-local 路径 + preview/hint（不额外提醒）；显式分页仍可内联窗口；离线/旧节点明确失败且不给 Hub-local 假路径；小文件内联。

**Quality bar**：若 Brief 里没有 Acceptance / Evidence / Non-goals，不算可开工的 Frame。

### 2.2 Swarm（设计并行，不是多开几个人）

- 先问能否拆成**独立、可分别验收、写作用域不重叠**的切片；耦合紧、Frame 未清时先不 Swarm。
- 每片只有一个 owner、一个 worktree/分支/PR；共享文件由一人整合。
- 明确依赖与合并顺序、整合人、每片证据；并发有上限，不为并行牺牲审查。
- 本案例的切法：
  - 基础阻塞：`sqlite-busy-fix`（SQLite 517 / 08 间歇失败）；`node-local-output`（Node 本地 tmp 架构）；
  - 测试架构：`g2-architecture-tests`、`w1-vitest`、`e1-e2e-isolation`、`a1-acceptance-contract`、`r1-runtime-conformance`、`n1-delivery-windows`；
  - 每个 PR 之后才按依赖接 G1 CI / G3 verify；不在上游未定就串下游门禁。
  - `e2e-contract-fix` 在架构纠偏后主动 **HOLD**（不提交、不更新 E6、不 PR），等新 Frame，说明暂停/退回也是合格交付。

### 2.3 Brief（每个切片开工前必须有的合同）

最少包含：

```text
Brief ID / 标题
- Workspace：worktree、分支、基线 SHA（当前 main）
- Frame / 用户场景：结果是什么、给谁、为什么
- 写入边界：独占文件/目录；明确不碰的目录（其他 worktree、SQLite/delivery、web、生产等）
- 前置依赖/协调
- 验收标准：
  * 功能行为（含边界/反例）
  * 回归：受影响单测、既有行为不退化
  * E2E / 集成（如 UI/流程/跨节点）
  * 明确不做（non-goals）
- 交付物：commit、push 分支、GitHub PR、PR 正文（Frame/文件/证据/风险/lead 检查清单）
- 自测与报告：确切命令 + 结果（通过/失败/跳过）；反例先失败后通过；不得弱化断言换绿
- 风险/兼容/回滚；Blocked 时立即报告
```

本案例的 Brief 示例：`node-local-output`（见 PR #1 正文）、`w1-vitest`（PR #2 正文）；`sqlite-busy-fix` / G2 / E1 / A1 / R1 / N1 的 Brief 按上述字段下发。

**有效性证据**：W1 作者自证 `pnpm test:unit` 两次、反转载断言 1 failed、再恢复、typecheck、`make check`；node-local 作者自证 `make check`、目标 Go 测试、E2E 06、完整 E2E 38/38，并列出旧 Node/4MiB/清理等限制。

### 2.4 Handback（作者回到负责人）

作者必须交回：

```text
结论（DONE / DONE WITH GAPS / BLOCKED）
PR URL / 分支 / commit SHA
改动文件
验证：命令 + 通过/失败/跳过数（按确切 SHA）
已知限制、未验证范围、风险
需要 lead/Boss 裁决或审计的事项
```

本案例中的真实 Handback：

- **node-local-output**：PR #1 / `960de02`；`make check` 通过；Go 测试通过；E6 断言 node 本地 tmp；完整 E2E 38/38（2.3m，独立端口）；限制：清理/保留未变、旧节点不支持新帧、4MiB 上限、真实 Mac 权限待现场验收。
- **w1-vitest**：PR #2 / `d82d96c`；8 文件；`pnpm test:unit` 两次 16/16、反转失败 1/16、`make check`/typecheck/build 通过；限制：`test:unit` 未接入 `make check`、测试未进默认 typecheck、jsdom 不替代 E2E、3 个精确固定新版本。
- **e2e-contract-fix**：BLOCKED/HOLD：worktree 干净回基线，E6 未改；提供 08 的 `SQLITE_BUSY_SNAPSHOT(517)` 证据与 standalone/full 差异，等待新 Frame——**诚实阻塞并带证据，比硬交一个过时实现更有价值**。

### 2.5 独立复核（不同人，不是作者自审）

- 复核人使用只读 worktree/branch，检查：`git diff`、安全/边界、测试是否真的覆盖 Frame、证据与结论是否一致、是否越界或隐藏失败；给 `APPROVE / APPROVE WITH FOLLOW-UPS / ISSUES / BLOCKED`，列 file:line、反例和未覆盖项。
- 无法使用不同模型家族时明确说明，并靠独立证据/抽样降低风险；不让作者自批。
- 本案例动作：`tool-output-review` 初版发现 3 个问题（长单行 17s、`truncated` 误报、root 预算溢出）并加 fix `1c8518f`；`node-local-output` 与 `w1-vitest` 已各自建只读 review worktree，复核中。

### 2.6 负责人审计、整合与发布门禁

- 负责人先审 Handback/PR/测试报告是否满足 Brief，再安排独立复核；无 PR/无报告/弱化测试的交付退回，不由负责人代补。
- 默认**审计已有证据**，不重复跑作者已完整覆盖的确定性测试；高风险/矛盾/发布验收时抽查或补跑。
- 合并前按依赖 rebase/merge 最新 main，在合并 SHA 跑 `make check` 与受影响追加检查；合并/发布是不同权限，由获授权者操作；生产改动前取得 Boss 授权与回滚边界。
- 本轮顺序：基础修复 PR（node-local/SQLite）与测试底座 PR 各自复核 → 合并 → 在集成 SHA 跑完整 E2E → 发布 `v1.0.1-m14fix7`（待授权）→ Mac 节点更新/真机验证。

### 2.7 Rollup（只向 Boss 汇报）

- 只写：结论、已验证结果（PR/SHA/测试数）、风险/未验证、待 Boss 裁决的选项与推荐、下一步 owner/时间；不贴流水日志、不代替 Handback。
- 外部评审意见先交 Boss，由 Boss 转给 leaders；不直接对 agent 发指令或操作节点（紧急运维由获授权角色执行并留证）。
- 本案例的 Rollup 均按此格式交付；先前的“时间线/活动日志式汇报”被 Boss 指正为反例。

## 3. 本轮轨迹（2026-12-18；3.1 为 15:50 初稿，3.2 为 16:50 最新）

### 3.1 15:50 初稿状态（保留作过程证据）

1. **反例**：负责人先自己修超时/重启/环境、再让 subagent 改小问题；Brief 只有目标无验收/PR/测试报告；合并后才发现 E2E 06 旧契约、08 SQLite 517、Mac Git 身份/睡眠等问题。被 Boss 指正后重建工作模式。
2. **纠偏**：明确 Frame/负责人/复核角色；每个 subagent 一片、独立 worktree；暂停错误方向的 E6 改写；把新发现拆成清晰 Brief；要求 PR + 自测 + 报告；复核前不合并。
3. **当前快照**（15:50）：
   - 已合并本地 main `a053594`：delivery auto-drain（`3ebd796`）、remote-readable tool output 初版（`9fe950d`+`1c8518f`）、node keep-awake（`cd7725c`）；**仅本地、未 push/未部署**；生产仍 `v1.0.1-m14fix6`。
   - 待 audit/merge：PR #1 `node-local-output`（`960de02`）、PR #2 `w1-vitest`（`d82d96c`）。
   - 在途：`sqlite-busy-fix`、`review-node-local-output`、`review-w1-vitest`、G2、E1、A1、R1、N1；E2E 06/08 为已知阻塞。
   - 生产现场：Fancy/Vivid 旧数据仍在（Fancy 有 pending 80–82）；用户已要求**清空旧 leader/聊天/会议室/secretary 对话/日志并保留 requirements**；**项目级 skill** 与测试架构皆在推进队列中。
4. **测试架构缺口**：当前只有 `make check`、`make e2e`（单 worker/共享 hub/固定端口）、`test/distributed` 脚本、release workflow；缺 G1 CI、G2 架构测试、G3 verify、W1/W3 前端测试层、E1 隔离、R1/R4、A1/A2、N1–N3。测试底座六个切片正在本轮补齐；G1/G3 待底座落地后接。

### 3.2 16:50 最新快照（覆盖初稿状态）

- **代码与远端**：`origin/main` 已含代码合并 **`0f3a14c`** 与本案例文档更新（当前 HEAD 以 `git log` 为准）；PR **#1–#9 全部 merged/closed**：W1、A1、G2、E1、N1、R1、SQLite 517 修复、node-local tool output、PR #3 案例文档。
- **已合入的底座与修复**：delivery auto-drain（`3ebd796`）、node 内置 keep-awake（`cd7725c`）、node-local tool output + 保留策略 + OpenCode `ask` 守卫（PR #1 / `315e9d3`）、SQLite 517 修复（`5fd88a0` + 测试确定性 `2b3b11f`）、W1 Vitest 16 tests、A1 验收契约、G2 架构边界测试、E1 E2E 隔离（套件现 40 tests）、N1 投递窗口基线/文档、R1 五 runtime conformance 基线、案例文档。
- **生产已清空并复核**（16:01，备份与计数见 §6）：旧 leaders/聊天/会议室/secretary 会话/节点 agent 状态/日志/obs/tmp/audit 已清；保留 requirements 28、projects 2、knowledge 30 文件、skills 8、persona_templates 5、nodes 3、tasks 3、task_notes 3、acceptances 2；生产仍 `v1.0.1-m14fix6`，未部署新版本；当前为干净实例（无旧 leader/room，secretary session cleared）。
- **发布后事故（17:00，已修复并记录为流程缺陷）**：登录出现“老板房尚未准备好，请稍后重试”。根因是 16:01 清理把 `rooms` 全部删除，连 secretary 创建时建的唯一 boss room（`kind=boss`）也删了，`useBossRoom.resolveBossRoomId()` 找不回房间。已从清理前备份核对旧 boss room 结构，重新创建空老板房（`kind=boss`、`title=老板房`、`open`）+ boss/secretary 成员 + `agent_sites` + cursor（**不恢复旧消息**），并用 Playwright 登录点击 Old Humpy 验证 `/secretary` 正常渲染 `boss-room`、无错误。**后续修复**：数据清理必须保留/重建 boss room（以及 boss/secretary 的 site/member/cursor）；Hub 应补“secretary 存在但 boss room 缺失”的自愈与回归测试（此前无此保护）。
- **合并后门禁（已跑）**：在最新合并代码 `0f3a14c` 上运行 `make check` → **PR gate OK**（Go 全包通过，含 W1/A1/G2/R1/SQLite 等；typecheck OK）；完整 `make e2e` → **40 passed (2.5m)**（E1 隔离/并发用例、E6 node-local 新契约、08 SQLite 回归均通过）。测试前主检出 `web/node_modules` 曾因 worktree 链接失效导致 typecheck 找不到 vue-tsc，已用 `CI=true pnpm install --frozen-lockfile` 重建（ignored 依赖，不入库）。
- **首轮自举结果（19:30）**：Smart Peter（sunny-hana）+ niuma Swift Iris（honest-victor）完成 `req_20261218T111413_04f71dd5` → **accepted**（round 1）；交付 `38152a3`（26 单测、typecheck、完整 e2e 40/40），**PR #10 merged → `c872298`**（19:29:36Z）；**未部署**（生产仍 `v1.0.1-m14fix7`）。过程暴露并登记：niuma Handback 不通知 Leader 致 42 分钟静默（`req_20261218T113304_f38e3aaa`）、owner 不可改+旧 owner 残留（`req_20261218T111413_7e6bf7c6`）、验收 room 入口缺失/独立 room 过度设计（`req_20261218T112733_60c7cbb4` + `req_20261218T041835_41a46421`）、Leader 提交验收前漏 PR（Boss 指出后补 #10）、`make check` 的 `TestKnowledgeDocsAgentRootLifecycleAndAutogit` 间歇失败（lead 当前 main `-count=3` 通过，待定位）。**首轮总评：部分符合（已验收，非 clean pass）**，逐维评价与修复清单见 [leader-work-evaluation.md](leader-work-evaluation.md) §8。
- **仍待**：① 发布 `v1.0.1-m14fix7` 与 Mac 节点更新/真机验收（内置 keep-awake、OpenCode ask→reply→ReadTool 实机、旧节点/离线/4MiB 失败、retention）；② G1 CI/G3 verify、W3/A2/R2/R3/W2/N2/N3/R4；③ **项目级 skill**（`self-hosting`、Playbook/开发-测试流程）仍未实现——`self-hosting` 仍在 Hub 全局 skills，Playbook 仍在 repo docs/项目知识；④ 各复核 follow-ups 见 §7。

## 4. 用本案例 review Hub：应检查什么

> 审核方法：让**项目里的 leader/niuma 只靠 Hub 可见的指引**执行一轮小自举，逐项对照本表；若某项只能靠负责人旁路解释才能做到，即记为 Hub 引导/能力缺陷，不归因于 agent 个人。**下表“缺口”列为 15:50 初稿；16:50 最新状态见 §3.2，已修复项不重复计入缺口。**

| # | 期望 Hub 引导/支持 | 在 Hub 哪里观察 | 通过标准 | 本轮实际缺口（2026-12-18） |
|---|---|---|---|---|
| 1 | 新 leader/niuma 进入项目即获得**项目级** Playbook、自举、开发-测试流程指引；其他项目不受影响 | 项目 skill 注册/注入、prompt 预览、项目知识、新 agent 默认选择 | 不用 lead 口述，新 agent 能说出 Frame/Brief/Handback/Rollup 在本项目的含义与角色边界 | 当前只有 Hub 全局 skills 仓库（`self-hosting` 为全局 boss-created，非默认选中）；无项目作用域 skill；Playbook 在 repo docs / 全局项；**未搭** |
| 2 | Frame / Brief / Handback / Rollup 记录在 Hub 可追踪对象里，可核验 | requirement/task/board 字段、验收卡、room 消息、工具 schema、skills | 需求/任务能承载 Frame 的 done/证据/非目标；Brief 归属负责人/复核/写入范围；Handback 带 PR/测试数 | 现仅通用 requirement/task 字段；依赖文档/人的自律，无模板/校验；本轮由 lead 的 Brief 代替 |
| 3 | Swarm 的切片、依赖、写边界、整合点可管理；不鼓励无边界并行 | tasks/依赖、工作区/worktree、文件声明、PR 关联 | 能列出切片/owner/前置/集成人；冲突可被发现；复核与作者分离 | Hub 无 PR/CI/复核角色模型；本轮由 lead 在工作树外管理；worktree/现有 repo 身份也需人工修 |
| 4 | Handback 以 PR + 自测 + 测试报告为交付，不得交半成品由负责人补 | 验收提交、附件/链接、PR 证据、测试报告字段 | 缺 PR/报告/跳过说明的 Handback 不可提交验收；证据挂确切 SHA | 无结构化 PR/测试报告要求；此前 revert 旧模式正是靠 lead 人肉补 |
| 5 | 独立复核可指派、可留痕、作者不能自批 | reviewer 指派、review 记录、验收卡、权限 | 不同人复核；结论/问题/退回理由可追溯 | 无独立复核对象；本轮靠 lead 派 subagent 只读 review |
| 6 | 结论先行的 Rollup 到 Boss；外部意见经 Boss 转达；不把过程流水当汇报 | leader prompt/skills、room 汇报、通知、Boss 通道 | Rollup 包含结论/证据/风险/选项与推荐/待裁决；不贴长日志 | 固定 L0 有术语，但项目具体做法未注入；lead 先给过流水汇报反例，后修正 |
| 7 | 投递、队列、节点、WS、文件输出等基础设施可靠，不因排队/离线/睡眠永久卡死或丢证据 | delivery/pending、queue 背压、node WS/唤醒、工具结果落盘、lastError | pending 可自动 drain、node 离线后重连恢复、远端可读 node-local tmp、WS 稳定、`lastError` 可见 | 修复均已合入 main（delivery auto-drain、keep-awake、node-local tool output relay、SQLite 517），**尚未部署到生产**；待真机复验 |
| 8 | 测试架构支撑同 SHA 证据：CI、单测层、E2E 隔离、契约/一致性、验收行为基线 | `.github/workflows`、`Makefile`、`web` 测试、`test/e2e`、distributed、测试文档 | PR/主干自动回归可重复；单测快；E2E 隔离可并行可清理；契约测试不用整 Hub；发布候选同 SHA 全跑 | 已有 W1/A1/G2/E1/N1/R1/SQLite 回归/node-local 测试基线；仍缺 **G1 CI、G3 verify、W3 房间单测、A2/R2/R3/W2/N2/N3/R4**；集成 E2E 40/40 待重跑 |
| 9 | 自举/开发流程本身可由团队修订并版本化；项目 skill 与 repo docs/项目知识不漂移 | 项目 skill 版本、Playbook 更新 PR、项目知识 | 修改有来源/版本/评审；新 agent 自动读到最新版；实例特有事实与通用规则分离 | Playbook 在 repo docs，尚未成为项目 skill；无同步/注入机制 |
| 10 | 数据卫生与生产安全：可安全清理旧 leader/聊天/会议室/secretary 会话/日志且保留 requirements | 数据清理脚本/工具、备份、验收证据 | 清理前备份；requirements 完整保留；旧运行时/日志清干净；不误删项目知识/配置 | **已按 Boss 授权人工/脚本执行并核对**（备份 §6；requirements 28 保留）；Hub 仍无一键/受支持清理流程 |

### 本案例的“平台缺陷 → 修复”闭环示例

- QUEUE_FULL 永久缓存 + pending 不自动 drain + `NOT_CAUGHT_UP` 死锁 → 需求/修复分支 `delivery-backpressure`（待整合/复核/发布）。
- 大知识/工具结果只落 Hub local tmp，远端节点不可读 → 架构纠偏为 Hub→Node 传输 + Node 本地 tmp；PR #1。
- Mac 节点因空闲睡眠断 WS → 节点内置常开 keep-awake（`cd7725c`），不靠外部 caffeinate 包装。
- 全量 E2E 暴露 SQLite `BUSY_SNAPSHOT(517)` → `sqlite-busy-fix` 在途。
- 测试架构缺口导致 E6 旧契约、08 不稳定直到集成才暴露 → W1/E1/G2/A1/R1/N1 底座切片 + 待接 G1/G3。

## 5. 后续 Self-bootstrap 时怎么运行这个 review

> 配套：[Leader 工作评价 Frame](leader-work-evaluation.md)（七维标准、归因规则、证据方法、首轮观察记录）。

1. **准备干净实例**：按 Boss 指令清空旧 leader/聊天/会议室/secretary 对话/日志，保留 requirements；部署含项目级 skill 与测试底座的版本；确认新 leader/niuma 自动获得项目级 Playbook/自举/开发-测试 skill。
2. **给一个真实小任务**：只通过 Boss 发需求；leader 自行 Frame → 判断是否 Swarm → 写 Brief → niuma 交付 → Handback → 独立复核 → 验收 → Rollup。负责人/架构师不旁路指挥。
3. **逐项对照 §4**，核查 Hub 中实际存在的对象/记录/权限/证据；对任何“做不到/需要 lead 在聊天里临时教/需要人肉补测试或绕开限制”的地方，登记为 Hub 需求（含 Frame、复现、验收），不得由外部 reviewer 代做。
4. **验收标准**：新 leader 在没有额外口头培训的情况下，能独立按本工作模式完成一轮并留下可审计证据；负责人只做 Frame/审计/整合/Rollup，作者独立完成实现+自测+报告，复核人独立通过/退回。达不到即平台缺陷，不是 agent 的锅。

## 6. 证据索引（16:50 更新）

- 项目运行手册：`docs/engineering/playbook.md`（126 行；2026-12-18 团队更新，最新要求以它为准）。
- 整改与测试清单：`docs/engineering/improvement-plan.md`（G1–G3、W1–W3、E1、R1–R4、A1–A2、N1–N3）。
- 主分支：`origin/main` 现含首轮交付合并 **`c872298`**（PR #10；`38152a3`）与更早代码合并 `0f3a14c`、案例更新；PR #1–#10 全部 merged/closed；集成门禁：`make check` PR gate OK + `make e2e` **40 passed (2.5m)**（见 §3.2）；首轮评价见 [leader-work-evaluation.md](leader-work-evaluation.md) §8。
- 测试/复核文档：`docs/engineering/e2e-isolation.md`（E1）、`docs/engineering/delivery-semantics.md`（N1）、`test/architecture/README.md`（G2）、`internal/runtime/testdata/conformance/README.md`（R1）、`docs/guide/node-keep-awake.md`。
- 生产数据清理备份：VM `/var/backups/agent-groups/pre-m14-cleanup-20261218T080027Z.tgz`（~500 MB，含 agent-groups + agent-groups-node）；Mac `~/.agent-groups-backups/mac-node-pre-cleanup-20261218T075957Z.tgz`。清理后核对计数：requirements 28、projects 2、knowledge 30 文件、skills 8、acceptances 2、tasks 3、task_notes 3、nodes 3；rooms/messages/deliveries/rooms_members/cursors/meetings/agent_sites/audit_log 均为 0；agents=1（secretary，session_id 空）；生产版本 `v1.0.1-m14fix6`。
- 阻塞与复核证据：`e2e-contract-fix` 的 08 `SQLITE_BUSY_SNAPSHOT(517)` 记录/原始日志；`/tmp/sqlite-busy-fix-evidence/`（pre/post 回归压测、两次 post-fix E2E 日志）；PR #1/#2/#4/#5/#6/#7/#8/#9 正文、Handback、独立复核意见；R1 `CONFORMANCE ROW` 15 行输出。
- 待办（16:50）：发布/部署 `v1.0.1-m14fix7`、Mac 节点更新与真机验收；G1 CI/G3 verify 与测试剩余任务；项目级 skill（自举 + Playbook/开发-测试流程）；§7 follow-ups。合并后 `make check` + 完整 E2E 40/40 已在 `0f3a14c` 上完成（见 §3.2）。

## 7. 复核 follow-ups 与负责人裁决（16:50）

> 所有 PR 均已由独立 reviewer 复核；verdict 为 `APPROVE` 或 `APPROVE WITH FOLLOW-UPS`。负责人决定把基线合入 main，把 follow-ups 留作后续加固，**不把带 follow-up 的基线宣称为“完全严格达标”**。

- **W1 Vitest（APPROVE WITH FOLLOW-UPS；已合并）**：真实 store + 组件交互、16 tests、两次运行一致、反转载断言失败、typecheck/build/make check 通过；follow-up：`test:unit` 尚未接 `make check`/CI、默认 typecheck 未含 test/config（留给 G3）、未来扩充覆盖。
- **G2 架构测试（APPROVE WITH FOLLOW-UPS；已合并）**：39 包、6 规则、7 允许项、5 组 fixtures 均验证；Medium 假阴性：F10 dial 目标未绑定 `nodeWSURL(cfg.HubURL)`、execution-plane 是黑名单未覆盖 `platform/{token,events,...}` 等；Low：非字面量 `Type*` 跳过、domain 未禁 stdlib `os/exec`、部分规则分支无 fixture、空 `GOMODCACHE` 依赖预热。**在当严格门禁前须加固**。
- **A1 验收契约（APPROVE WITH FOLLOW-UPS；已合并）**：仅新增 1657 行测试；84 PASS×3、race/8 次重复、事务回滚/零残留验证；follow-ups：**F1 产品决策**——ownerless requirement 提交验收不认领 owner、第二 leader 可再提交 round 2（当前行为被 pin 住，不是背书；如改为认领须另开任务并更新契约）；O1 空 evidence 编码、O2 仅 2 事件；minor mentions/niuma 检查/时间戳 pin；R1 偶发 app flake 未复现。
- **E1 E2E 隔离（APPROVE WITH FOLLOW-UPS；已合并）**：14 文件，01/09/11 隔离、并发/失败/SIGKILL 清理验证；author full E2E 40 tests 39 passed/仅 E6 旧契约，08 通过；follow-ups：teardown/exit signal 路径用 `verifyOwnership:false` 可误杀 stale PID；pre-spawn 失败 temp dir 泄漏与 cleanup-failure 重试声明过度；09 仍写 shared secretary token；minor 文档/端口/POSIX 范围。
- **N1 投递窗口（APPROVE WITH FOLLOW-UPS；已合并）**：3 新文件；W1/W2/W3 矩阵与 distributed script 独立复跑 pass；**负责人裁决 O1**：接受当前 at-least-once wire + Node 持久化 Seq/`lastAppliedSeq` 去重语义，不宣称“落盘后绝不重发 wire”；严格 no-wire-resend 另立决策。O2（persistState 失败仍成功 ACK）、O3（`state.json.tmp` 并发写）为后续可靠性项；Low 文档措辞待修。
- **R1 Runtime conformance（APPROVE WITH FOLLOW-UPS；已合并）**：五 runtime×8 阶段 15 行 PASS（simulated_process×4 + DSH protocol_fixture），negative controls/无 fake/测试 seams 安全/race pass；follow-ups：stage PASS 日志无条件（应以 `t.Failed()` 门控）；steer 窗口止于首个 `turn.finished`、pi idle-steer 可能静默通过；steer/followup payload 未从 fake record 断言；导出可变测试 seams/定时窗口敏感；MCP probe 0 请求仅 config injection。
- **SQLite 517（最终 APPROVE；已合并）**：根因 modernc v1.34.4 cancel-query 泄漏 open WAL snapshot；升级 v1.46.1（bundled SQLite 3.51.2），独立验证旧版失败/新版 pass；follow-up regression 测试 cleanup flake 由 `SetMaxOpenConns(16)` 修复（913 次独立运行 0 失败）；残余风险：传递依赖升版、既有 app `-race` timing flakes、无分支 CI、测试注释措辞。
- **node-local-output（初始 ISSUES → 返修后 APPROVE WITH FOLLOW-UPS；已合并）**：
  - 初始复核 High：OpenCode rule-layer own-tmp `allow` 词法匹配可被 symlink 绕过，Go guard 只在 `permission.asked` 运行；Medium：tmp 无清理上限、4MiB 上限文档不足；Low：`lines` 恒为 1、无 relay 日志、malformed ack/disconnect 测试缺口。
  - 返修 `315e9d3`：own-tmp 规则改 `ask` 强制 guard、补相对 `.agent-groups*` deny、`permissionDecision` 所有模式（含 danger-full-access）校验 symlink/realpath；真实 OpenCode v2.6.0 规则层测试 pass；node 写入时按 7d/200MiB/512 dirs（可 env 覆盖）只清理本 agent tmp；`lines` 改真实行数/结构化日志/异常 ack & disconnect 测试；docs 更准确说明上游基线限制。
  - 最终复核：High/Medium/Low 全部有代码/测试/文档落地；follow-ups：真实 OpenCode `permission.asked→reply→ReadTool` 端到端与实机读 tmp/symlink 拒绝未在 Mac 真机跑；danger-full-access 对大小写路径的 guard 边界（rule 大小写不敏感 vs Go 大小写敏感）仅文档/低风险；不可读 tmp 子目录可能跳过 retention 统计；prune 仅写触发；>4MiB 明确失败；旧 Node 需升级。生产部署后必须做真机验收。
- **测试架构仍未完整**：本轮补齐 W1/A1/G2/E1/N1/R1 + SQLite/node-local 回归；**G1 CI workflow、G3 `make verify` 串联、W3、A2/R2/R3/W2/N2/N3/R4 仍是后续**（G1/G3 属负责人/发布门禁）。
- **项目级 skill 仍未落地**：`self-hosting` 现仍在 Hub 全局 skills（非默认选中），Playbook 在 `docs/engineering/playbook.md`/项目知识；**尚未实现项目作用域 skill 与自动注入**，这是接下来自举前必须补的 Hub 能力。
- **合并后集成门禁已过**：`0f3a14c` 上 `make check` PR gate OK；完整 `make e2e` **40 passed (2.5m)**，覆盖 E1 新增 2 条隔离用例、E6 node-local 新契约、08 SQLite 回归。测试环境修复（主检出 ignored `web/node_modules` 链接失效 → 重新 `pnpm install --frozen-lockfile`）不涉及代码改动。
- **数据清理与自举关系**：本轮已按 Boss 指示清空旧数据并保留 requirements；清理后没有旧 leader/rooms/pending，新的自举轮次应在干净实例上使用项目级 skill/测试底座重新开始，并用本案例 §4 复核 Hub。
