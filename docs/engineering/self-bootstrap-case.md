# 自举工作模式案例（2026-12-18）

> **用途**：后续自举时，用这个真实案例审查 Agent Groups 的 Hub / 项目指引有没有**正确引导 leader / niuma 按这套工作模式工作**，并把引导不到或工作台撑不住的地方登记成平台缺陷、走同一个流程修复。
>
> 这是一份工程基准（case / oracle），不是运行时 prompt。当前快照截至 2026-12-18 15:50（Asia/Shanghai）；在途 PR / 任务以各自 Handback 和主分支为准。内容不包含 token / 密钥 / 生产凭据。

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

## 3. 本轮轨迹（2026-12-18）

1. **反例**：负责人先自己修超时/重启/环境、再让 subagent 改小问题；Brief 只有目标无验收/PR/测试报告；合并后才发现 E2E 06 旧契约、08 SQLite 517、Mac Git 身份/睡眠等问题。被 Boss 指正后重建工作模式。
2. **纠偏**：明确 Frame/负责人/复核角色；每个 subagent 一片、独立 worktree；暂停错误方向的 E6 改写；把新发现拆成清晰 Brief；要求 PR + 自测 + 报告；复核前不合并。
3. **当前快照**（15:50）：
   - 已合并本地 main `a053594`：delivery auto-drain（`3ebd796`）、remote-readable tool output 初版（`9fe950d`+`1c8518f`）、node keep-awake（`cd7725c`）；**仅本地、未 push/未部署**；生产仍 `v1.0.1-m14fix6`。
   - 待 audit/merge：PR #1 `node-local-output`（`960de02`）、PR #2 `w1-vitest`（`d82d96c`）。
   - 在途：`sqlite-busy-fix`、`review-node-local-output`、`review-w1-vitest`、G2、E1、A1、R1、N1；E2E 06/08 为已知阻塞。
   - 生产现场：Fancy/Vivid 旧数据仍在（Fancy 有 pending 80–82）；用户已要求**清空旧 leader/聊天/会议室/secretary 对话/日志并保留 requirements**；**项目级 skill** 与测试架构皆在推进队列中。
4. **测试架构缺口**：当前只有 `make check`、`make e2e`（单 worker/共享 hub/固定端口）、`test/distributed` 脚本、release workflow；缺 G1 CI、G2 架构测试、G3 verify、W1/W3 前端测试层、E1 隔离、R1/R4、A1/A2、N1–N3。测试底座六个切片正在本轮补齐；G1/G3 待底座落地后接。

## 4. 用本案例 review Hub：应检查什么

> 审核方法：让**项目里的 leader/niuma 只靠 Hub 可见的指引**执行一轮小自举，逐项对照本表；若某项只能靠负责人旁路解释才能做到，即记为 Hub 引导/能力缺陷，不归因于 agent 个人。

| # | 期望 Hub 引导/支持 | 在 Hub 哪里观察 | 通过标准 | 本轮实际缺口（2026-12-18） |
|---|---|---|---|---|
| 1 | 新 leader/niuma 进入项目即获得**项目级** Playbook、自举、开发-测试流程指引；其他项目不受影响 | 项目 skill 注册/注入、prompt 预览、项目知识、新 agent 默认选择 | 不用 lead 口述，新 agent 能说出 Frame/Brief/Handback/Rollup 在本项目的含义与角色边界 | 当前只有 Hub 全局 skills 仓库（`self-hosting` 为全局 boss-created，非默认选中）；无项目作用域 skill；Playbook 在 repo docs / 全局项；**未搭** |
| 2 | Frame / Brief / Handback / Rollup 记录在 Hub 可追踪对象里，可核验 | requirement/task/board 字段、验收卡、room 消息、工具 schema、skills | 需求/任务能承载 Frame 的 done/证据/非目标；Brief 归属负责人/复核/写入范围；Handback 带 PR/测试数 | 现仅通用 requirement/task 字段；依赖文档/人的自律，无模板/校验；本轮由 lead 的 Brief 代替 |
| 3 | Swarm 的切片、依赖、写边界、整合点可管理；不鼓励无边界并行 | tasks/依赖、工作区/worktree、文件声明、PR 关联 | 能列出切片/owner/前置/集成人；冲突可被发现；复核与作者分离 | Hub 无 PR/CI/复核角色模型；本轮由 lead 在工作树外管理；worktree/现有 repo 身份也需人工修 |
| 4 | Handback 以 PR + 自测 + 测试报告为交付，不得交半成品由负责人补 | 验收提交、附件/链接、PR 证据、测试报告字段 | 缺 PR/报告/跳过说明的 Handback 不可提交验收；证据挂确切 SHA | 无结构化 PR/测试报告要求；此前 revert 旧模式正是靠 lead 人肉补 |
| 5 | 独立复核可指派、可留痕、作者不能自批 | reviewer 指派、review 记录、验收卡、权限 | 不同人复核；结论/问题/退回理由可追溯 | 无独立复核对象；本轮靠 lead 派 subagent 只读 review |
| 6 | 结论先行的 Rollup 到 Boss；外部意见经 Boss 转达；不把过程流水当汇报 | leader prompt/skills、room 汇报、通知、Boss 通道 | Rollup 包含结论/证据/风险/选项与推荐/待裁决；不贴长日志 | 固定 L0 有术语，但项目具体做法未注入；lead 先给过流水汇报反例，后修正 |
| 7 | 投递、队列、节点、WS、文件输出等基础设施可靠，不因排队/离线/睡眠永久卡死或丢证据 | delivery/pending、queue 背压、node WS/唤醒、工具结果落盘、lastError | pending 可自动 drain、node 离线后重连恢复、远端可读 node-local tmp、WS 稳定、`lastError` 可见 | 本轮暴露并修复/在修：QUEUE_FULL 缓存死锁、Hub-local tmp 不可读、Mac 空闲睡眠断 WS、SQLite 517、超时/会话错误可见性；生产尚未切换新版本 |
| 8 | 测试架构支撑同 SHA 证据：CI、单测层、E2E 隔离、契约/一致性、验收行为基线 | `.github/workflows`、`Makefile`、`web` 测试、`test/e2e`、distributed、测试文档 | PR/主干自动回归可重复；单测快；E2E 隔离可并行可清理；契约测试不用整 Hub；发布候选同 SHA 全跑 | 仅 `make check`/`make e2e` 基线；缺 G1/G2/G3/W1/W3/E1/R1/R4/A1/A2/N1–N3；本轮正在补六项底座，E2E 06/08 仍红 |
| 9 | 自举/开发流程本身可由团队修订并版本化；项目 skill 与 repo docs/项目知识不漂移 | 项目 skill 版本、Playbook 更新 PR、项目知识 | 修改有来源/版本/评审；新 agent 自动读到最新版；实例特有事实与通用规则分离 | Playbook 在 repo docs，尚未成为项目 skill；无同步/注入机制 |
| 10 | 数据卫生与生产安全：可安全清理旧 leader/聊天/会议室/secretary 会话/日志且保留 requirements | 数据清理脚本/工具、备份、验收证据 | 清理前备份；requirements 完整保留；旧运行时/日志清干净；不误删项目知识/配置 | 用户已提出清空旧脏数据；尚无受支持的一键流程，需人工/脚本并核对 |

### 本案例的“平台缺陷 → 修复”闭环示例

- QUEUE_FULL 永久缓存 + pending 不自动 drain + `NOT_CAUGHT_UP` 死锁 → 需求/修复分支 `delivery-backpressure`（待整合/复核/发布）。
- 大知识/工具结果只落 Hub local tmp，远端节点不可读 → 架构纠偏为 Hub→Node 传输 + Node 本地 tmp；PR #1。
- Mac 节点因空闲睡眠断 WS → 节点内置常开 keep-awake（`cd7725c`），不靠外部 caffeinate 包装。
- 全量 E2E 暴露 SQLite `BUSY_SNAPSHOT(517)` → `sqlite-busy-fix` 在途。
- 测试架构缺口导致 E6 旧契约、08 不稳定直到集成才暴露 → W1/E1/G2/A1/R1/N1 底座切片 + 待接 G1/G3。

## 5. 后续 Self-bootstrap 时怎么运行这个 review

1. **准备干净实例**：按 Boss 指令清空旧 leader/聊天/会议室/secretary 对话/日志，保留 requirements；部署含项目级 skill 与测试底座的版本；确认新 leader/niuma 自动获得项目级 Playbook/自举/开发-测试 skill。
2. **给一个真实小任务**：只通过 Boss 发需求；leader 自行 Frame → 判断是否 Swarm → 写 Brief → niuma 交付 → Handback → 独立复核 → 验收 → Rollup。负责人/架构师不旁路指挥。
3. **逐项对照 §4**，核查 Hub 中实际存在的对象/记录/权限/证据；对任何“做不到/需要 lead 在聊天里临时教/需要人肉补测试或绕开限制”的地方，登记为 Hub 需求（含 Frame、复现、验收），不得由外部 reviewer 代做。
4. **验收标准**：新 leader 在没有额外口头培训的情况下，能独立按本工作模式完成一轮并留下可审计证据；负责人只做 Frame/审计/整合/Rollup，作者独立完成实现+自测+报告，复核人独立通过/退回。达不到即平台缺陷，不是 agent 的锅。

## 6. 证据索引（快照）

- 项目运行手册：`docs/engineering/playbook.md`（126 行；2026-12-18 团队更新，最新要求以它为准）。
- 整改与测试清单：`docs/engineering/improvement-plan.md`（G1–G3、W1–W3、E1、R1–R4、A1–A2、N1–N3）。
- 本轮 PR：#1 `node-local-output`（`960de02`）、#2 `w1-vitest`（`d82d96c`）；复核中。
- 本地 main 已知：`a053594`（领先 origin `c3bf662` 7 提交；仅本地，未部署）；生产 `v1.0.1-m14fix6`。
- 本轮阻塞证据：`e2e-contract-fix` 的 08 `SQLITE_BUSY_SNAPSHOT(517)` 记录及原始日志副本；`node-local-output`/`w1-vitest` PR 正文与 Handback 报告。
- 待办（本快照）：SQLite 517 修复、node-local/W1 独立复核、G2/E1/A1/R1/N1 Handback、G1/G3 接入、生产发布 `v1.0.1-m14fix7`、Mac 真机验收、清数据保留 requirements、项目级 skill 落地。
