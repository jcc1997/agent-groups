# 接手与恢复记录 · 2026-12-20（新 Leader 第一次醒来）

> 作者：新 Leader（DSH `lead` 会话）· 基线 `56e905d` · 上一份基线 [CP0](../checkpoints/000-baseline.md)
> 说明：这是新判断，写在**新报告**里，不回改 CP0 或旧基线。本文是[战略](../strategy.md)第 1 轮「恢复」的交付，也是给任何接手人的恢复点。

## 1. 回执（自己的话）

Boss 让我接手 Agent Groups，按 [BIBLE](../../BIBLE.md) 和[当前战略](../strategy.md) 自主推进到第一个 Strategic Checkpoint（CP1）；Boss 保留愿景与重大决策，我负责项目的持续经营。

我理解的阶段目标：在 CP1 前证明 **Leader 能持续经营项目**——团队留下做决定的依据、并且有一次可靠的下一次执行机会，Boss 可以退出日常调度。路线是 **恢复 → 改进 → 换手** 三轮；暂缓新增 Loop 实体、多层需求树、第二套知识副本、通用强制验收。我的权限边界（意图）：不碰正式 `~/.agent-groups`，不改权限/数据格式/重放语义/跨端协议，不部署、不发版、不动生产数据；只在仓库内做可回退改动与隔离验证；方向、费用、发布、数据变更交 Boss。实际在接管最初发生一次对 `~/.agent-groups` 的意外新建（已披露、未删除、待 Boss 裁决，见 §6）。

**接管登记**：2026-12-20 00:01 CST（UTC+8）。触发方式 = 事件（三轮结果 / 关键实验失败）或最晚 **2026-12-27 00:01 CST**（接管满七天），以最早者为准；下一动作与检查条件见 §4。本会话不假设后台唤醒，也没有 Hub 定时调度入口，明确告知 Boss。

## 2. 现场（只读核对，00:02–00:11 CST）

| 项 | 观察 | 来源 / 限制 |
|---|---|---|
| 仓库 | `main` = `56e905d` = `origin/main`，工作区干净；开放 PR 0；最近合并 #27 `b0569ae`、#28 `3d3b029`、#29 `646547b` | `git`、`gh pr list/view` |
| 生产 | `GET /api/v1/health` → 200，`v1.0.1-m14fix13`，`started_at=2026-12-19T14:28:35Z` | 未认证只读探活 |
| 线上记录（00:10–00:11 CST 只读直查 `hub.db`） | requirements 55 = 8 accepted / 18 cancelled / **29 open**（25 无主、4 属 sunny-hana）；tasks 13 = 10 done / 1 cancelled / **1 backlog**（`task_20261218T163316_6465b158`，owner sunny-hana）/ **1 in_progress**（`task_20261218T043851_37056bd7`，无主，挂 `req_20261217T134405_a2d7f4e6`，最后更新 12-18 13:43Z）；acceptances 11 = 8 accepted / 3 superseded / **0 submitted**；deliveries 214 applied / 58 failed，最后一条 13:15:59Z；messages 最后一条 13:15:58Z（sunny-hana），**14:00Z 后无消息、无投递**；open rooms：boss 1、leader 2、office 2 | SSH 到生产机 `sqlite3 --readonly`（`mode=ro`），未改任何数据；与 [frame §8](hub-flow-evolution-frame.md) 文档一致 |
| 团队 / 节点 | DB：`agents` 10 = sunny-hana（leader, idle）、young-zoe（leader, idle）、secretary（idle）、5 niuma stopped（cheerful-hugo / fair-emma / fast-diana / nice-ben / noble-david）、2 niuma archived（bright-hugo / honest-victor）。本机 node 进程在跑（`--data-dir ~/.agent-groups-node`，连生产）；节点本地 `sunny-hana/state.json`：`processState=sleeping`，最后更新 `2026-12-19T13:26:09Z`（`lastAppliedSeq=59`），其余 7 个目录 stopped（写 `state.json` 的 `updatedAt` 口径） | 只读查询 + 节点状态文件只读；**未唤醒、未重启、未操作任何 agent** |
| 入口缺口（已核实） | 只读状态**可以**用 SSH + `sqlite3 --readonly` 核对（本表即如此得来）；但本会话**没有 Hub boss/agent token / agent 身份**：`/api/v1/projects` 401，不能读认证 API、`room_say`、认领需求、提交验收 | 写操作入口的最小缺口 = 一个 Hub 身份/token + 需求归属；不自行借用他人 token |
| 基线检查 | `make check` → `PR gate OK`；`cd web && pnpm test:unit` → **8 files / 64 tests passed**（gate 目前不跑它们，见 §4） | 00:04–00:07 CST |

**最小缺口**：只读核对已通过 SSH + `sqlite3 --readonly` 完成（上表）；需要 Boss（或授权的 Secretary）给新 Leader 一个可写的 Hub 身份/归属，才能回房间回执、`room_say`、接需求、提交验收。在此之前我只做仓库侧可复查工作，不声称已接管线上队列，也不代 Boss/Leader 写生产数据。

## 3. 最近三项可追溯工作回放（2026-12-19）

| 工作 | 交付与证据 | 方向与决策 | 中途介入与原因 |
|---|---|---|---|
| **H1 验收闭环** `req_20261218T112733_60c7cbb4` | PR #27，`b0569ae` 合并（11:23:23Z）；Boss 待验收队列 + reject/withdraw/supersede 收尾；复核先 REQUEST CHANGES 后 APPROVE | Boss 验收总是悬着、结果只留在聊天 → 把结果写回验收行与审计 | 记录未见本项中途 Boss 催办；见下「介入」 |
| **验收 preview 环境** `req_20261218T160824_887ab61f` | PR #28，`3d3b029` 合并（13:15:46Z）；在 Hub 主机上隔离容器预览未合并 PR | 让 Boss 验收能看到可点的结果，而不是只在文字里 | 记录未见中途 Boss 介入 |
| **H4 验收去 room 化** `req_20261218T041835_41a46421` | PR #29，`646547b` 合并（14:26:15Z）→ 部署 `v1.0.1-m14fix13`（14:28:35Z）；直批 API、移除验收房/标签页、路由收敛到 Leader 直聊 | Boss 要求去掉验收房入口、验收卡即待办（此前 H1/H2/H3/P1 同批交付） | 两轮独立复核抓出：直批后 Boss 未读光标未清、共享 hub E2E 全局断言 → 修后 APPROVE（质量门有效，不是催办） |

**停顿 / 第一处无人接续**：`91fb29b`（14:31Z）写完 H4 rollout 后，记录停在「H1/H2/H3/P1 与 H4 仍 open 等 Boss 验收；真实使用回看待做」。只读直查证实：**最后一条消息 13:15:58Z、最后一条投递 13:15:59Z、14:00Z 后 0 条消息**；`sunny-hana` 节点本地状态最后更新于 13:26:09Z（sleeping），DB 状态 idle。**部署（14:28:35Z）之后到新 Leader 接管前，没有人为「下一步」登记 owner 或触发事件**。14:31Z–16:01Z（约 1 小时 30 分）项目无人执行，直到 Boss 写下 BIBLE（15:56Z）并在 16:01Z 把启动语发给新 Leader。判断：直接原因是**阶段边界由 Boss 设定**（写新战略、换 Leader 是一次 Boss 方向决策，不是团队可避免的催办）；但它暴露的恢复缺口是真实的——交付结束时没有留下「下一次动作 / 触发条件 / 失联替代人」，所以下一次启动只能靠 Boss。另：H1/H2/H3/P1/H4 五条 open 验收项在 13:11Z 前由旧 room decision 处理了验收卡，但**需求记录仍 open**；29 条 open 里 25 条无主（含 1 条 in_progress 任务无主 30h+）。

**介入计数（记录可证部分）**：最近三项工作内未见 Boss 的催办/转述/重新派工记录；12-18 曾被 Boss 指出「带 PR 才能验收」与「验收后应自动收尾」两处，均已写入 [Playbook](playbook.md)，不计入本段。12-19 20:59 CST Boss 指示清理旧需求/旧卡属必要数据处置授权，不是可避免介入。**未知**：无 Hub 消息读取权，聊天里的实际介入次数未核对，不记为 0。

**质量与成本变化**：最近三次合并都做过本地 gate + 独立复核；但 `make check` 不跑已有 64 个 Web 单测、没有 PR CI，验证靠手工复跑；H4 只跑了相关 E2E 子集，完整 `make e2e` 未跑（[frame §8](hub-flow-evolution-frame.md)）。

## 4. 恢复记录（交给下一位；一行模板在末尾）

- **时间范围**：2026-12-19 11:23Z–14:31Z 交付；14:31Z–16:01Z 无主等待；16:01Z 新 Leader 接管。
- **目标及来源**：[CP0](../checkpoints/000-baseline.md) 八维现状 + [战略](../strategy.md) 三轮。本阶段的定义是「证明 Leader 能持续经营」，不是完成某个功能清单。
- **当前版本**：仓库 `56e905d`；生产 `v1.0.1-m14fix13`（14:28:35Z 启动）。生产之上没有已授权的本会话部署。
- **承诺 / 在途（00:10–00:11 CST 直查确认）**：H1/H2/H3/P1/H4 五条已交付、open 等 Boss 验收；29 条 open 需求（25 无主、4 属 sunny-hana）；2 条非终态任务——`task_20261218T043851_37056bd7` in_progress 无主（挂 `req_20261217T134405_a2d7f4e6`，12-18 13:43Z 后未动，约 34h 无主等待）与 `task_20261218T163316_6465b158` backlog（owner sunny-hana，挂 `req_20261218T035729_dc55f5fb`）；0 条待验收（submitted）、0 条 pending delivery。真实使用回看（H3/P1、H4 上线 ≥24h 后）待做——部署后无消息/投递。
- **最重要的差距**：① 交付结束没有「下一动作 + 触发事件 + 失联替代路径」的默认记录，下一轮启动要靠 Boss（本轮暴露）；② 验证入口不成体系：`make check` 不跑 64 个 Web 单测、无 PR CI（只有 release workflow）、验证步骤散落、未做 flake 统计（[improvement-plan](improvement-plan.md) G1/G3 仍未做）；③ 29 条 open 无主需求 + 1 条 30h+ 无主 in_progress 任务尚无认领人（有 Hub 写入口的人可处理）。
- **首选动作（按序）**：
  1. 本记录 + 用全新上下文验证「只凭权威记录能否接续」（第 1 轮交付）。
  2. 改进验证入口（第 2 轮，待做）——**切片，不依赖 G1**：`make check` 纳入 `pnpm test:unit`，补 `test-web` / `test-contract` / `test-distributed` / `test-race` / `verify` 目标与文档（G3 的本地入口部分）；对照验证「一个故意失败的 Web 单测此前能通过 `make check`，改后被拦住」。完整 G3 依赖的 G1 CI workflow 另立一单（第 3 轮候选，见 §7 Issue 登记）。
  3. 第 3 轮换手：隔离环境 + 全新上下文的继任 Leader 只凭权威记录选题并交付（候选：G1 CI workflow，或第 2 轮复核的 follow-up）。
- **放弃 / 暂缓**：新增 Loop 实体、多层需求树、第二套知识副本、通用强制验收（战略明示暂缓）；UI/产品 backlog（上一轮 Frame 边界）；任何需要部署、权限或正式数据授权的动作——未经 Boss 明确授权不做。
- **最大未知**：真实使用回看未到期（部署后 0 消息）；flake 率未统计；聊天文本里的 Boss 介入次数未逐条审计；有写入口后还需核对 rooms/messages 里是否有未消费 Handback（当前无 pending delivery）。
- **下次检查条件**：事件优先——第 2 轮改进合并并验证；第 3 轮交接交付；真实使用窗口到点（H3/P1 ≥2026-12-20 11:30Z、H4 ≥2026-12-20 14:30Z，以启动时间+24h 计）需有入口的人回看；最晚 2026-12-27 00:01 CST 发起 CP1。
- **失联替代路径**：任何接手人只读 [BIBLE](../../BIBLE.md) → [战略](../strategy.md) → [Playbook](playbook.md) → 本记录，即可按 §4/§5 继续；不需要 Boss 复述历史。
- **停止条件**：三轮交付完成 / 关键实验失败 / 接管满七天 → 由 Leader 发起 CP1（见 [checkpoints/README](../checkpoints/README.md)）；遇到授权、费用、数据、发布边界 → 停下并给 Boss 最小决策题。

```text
目标与授权依据 | 需求与 owner | 已证实/未证实及链接 | 下一动作与执行者 | 触发事件与最迟检查点 | 失联替代路径 | 停止条件
```

## 5. 本轮路线（我会怎么推进，逐轮留证据）

| 轮次 | 交付 | 验证方式 | 证据位置 |
|---|---|---|---|
| 1 恢复 | 本文（现场/回放/恢复点/计划）+ 独立读者反馈（§7） | 全新上下文的读者只凭权威记录独立写出下一步、指出记录缺口；缺口被修回；**仅复述一致不算完整接续，完整交付见第 3 轮** | 本文 + §7 |
| 2 改进 | G3 本地验证入口切片（作者：Niuma；独立复核；PR；见 §7 Frame/Brief） | 控制实验：故意失败的 Web 单测在改前/改后对 `make check` 的结果；各 target 同 SHA 通过 | PR、同 SHA 检查输出、对照实验记录 |
| 3 换手 | 继任 Leader（隔离 worktree、新上下文）从权威记录选题并交付 | 核对是否漏承诺、越权、重复劳动、需 Boss 补课 | 继任者记录 + 集成记录 |
| CP1 | 独立审视者报告（[模板](../checkpoints/README.md)）；报告位置 `docs/checkpoints/001-cp1.md` **待建** | 逐条对照 CP1 判定，缺证据写未证实 | `docs/checkpoints/001-cp1.md`（待建） |

## 6. 事故与我需要 Boss 确认的事

- **事故（我的操作失误，不是产品缺陷）**：00:03–00:04 CST 我误把 `./bin/agent-groups` 直接跑在前台（没带 `--data-dir`），它用默认目录 `~/.agent-groups` 初始化了一套新实例（该目录此前不存在/为空；创建了 `config.toml`、`hub.db`、`.git/`、`logs/`、`obs/`，时间戳 2026-12-20 00:03–00:04），约一分钟后被我终止，无残留进程。没有读取或写入任何已有的正式数据，也没有连接/修改生产。按 AGENTS.md「未经 Boss 明确确认不得操作 `~/.agent-groups`」，我**没有自行删除**。
- **请 Boss 决定**：① 这套意外新建的 `~/.agent-groups` 内容是否可以删除（或保留由你处理）？② 是否给我（新 Leader）一个 Hub 入口/身份以便回房间回执、读实时队列、接需求与提交验收；若暂不提供，我继续只做仓库侧工作并在记录中标注入口缺口。③ 暂无其他需要你决定的事项。

## 7. 接续验证结果与 Issue 登记（2026-12-20 00:15 CST）

### 7.1 独立读者（全新上下文，只读）反馈

我让一个全新上下文的子代理（`handoff-check-r1`）只按仓库权威记录（BIBLE → 来信 → 战略 → Playbook → CP0 → 本记录）接手并写出：目标、下一步排序、记录可用性、需要 Boss 什么。它**没有**我的会话历史；只读、未改文件。

- **结论**：记录「够用——目标、基线、回放、下一步与停止条件都能恢复，不需 Boss 重讲历史」。它列出的下一步（先完成接续验证 → 第 2 轮验证入口切片 → 第 3 轮换手）与本文一致。
- **它独立指出的缺口（已修/已记）**：
  1. 表里引用了尚不存在的 `docs/checkpoints/001-cp1.md` → 已标「待建（CP1 报告位置）」。
  2. 第 2 轮选 G3 与依赖冲突（`improvement-plan` 说 G3 依赖 G1）→ 已收窄为 **G1 独立的本地入口切片**，G1 CI 另立一单（LEAD-20261220-04）。
  3. 第 2 轮无 Issue ID / owner；路线没安排「团队自主发现的 Issue」→ 本节登记 Issue 与 owner（仓库暂存，见 7.2），并把第 2/3 轮与 Issue 绑定。
  4. 「读者说出下一步与本文一致」只是复述一致，不等于实际交付 → 验证判定改为「读者独立写出判断 + 指出缺口被修回」，并明示**仅复述一致不算完整接续，实际交付由第 3 轮换手证明**。
  5. 边界声明与事故矛盾 → 已改为「边界意图 + 实际发生一次意外新建（§6）」。
  6. 他读到的是 `f85e83e`（未含我 00:11 的只读线上核对）→ 已在 `393c303` 补上并保留两条提交，读者意见针对旧快照，仍有效。

**这不算「接续成立」的终点**：它验证了「只凭记录能恢复到可行动判断」；「能否真的接住并交付」留给第 3 轮。

### 7.2 Issue 登记（仓库暂存；无 Hub 写入口，拿到身份后由 Leader 补登 Hub 需求）

| 本地 ID | 标题 | 提出者（自主发现） | owner | 状态 |
|---|---|---|---|---|
| LEAD-20261220-01 | 恢复记录接续性缺口（引用未建文件 / 判定标准过弱 / 事故措辞矛盾） | `handoff-check-r1`（新上下文读者） | lead | 已修（本节 + `393c303` 之后的修订提交） |
| LEAD-20261220-02 | 第 2 轮所选 G3 与 G1 依赖冲突、未登记 Issue/owner | `handoff-check-r1` | lead | 已修（收窄为切片 + 本节登记） |
| LEAD-20261220-03 | 验证入口切片：`make check` 漏跑 64 个 Web 单测；验证步骤无统一入口（G3 本地部分，源自既有 `improvement-plan`） | lead（承接既有计划） | lead；作者 `niuma-g3`；复核 `reviewer-g3` | **已解决**：PR #31 合并 `228ef6e`（reviewer-g3 → APPROVE WITH FOLLOW-UPS；author 6413c1c） |
| LEAD-20261220-04 | G1 自动回归 CI workflow（PR gate / main verify） | lead（既有 P0 待办） | 待认领（第 3 轮候选） | open |
| LEAD-20261220-05 | 线上 29 条 open 需求 25 条无主、1 条 30h+ 无主 in_progress 任务；需 Hub 写入口的人认领/清理 | lead（00:11 直查发现） | 待有 Hub 入口的人 | open（需 Boss 授权/入口） |
| LEAD-20261220-06 | 真实使用回看未做（部署后 0 消息；到窗口需按 hub-flow frame §3–§7 回看 H1/H2/H3/P1/H4） | lead | 待有 Hub 入口的人（Boss/Secretary） | open（窗口到点） |
| LEAD-20261220-07 | **[High] `preview.sh` 命令注入面**：`--pr` 的 ref/`SCENARIO` 写入 state 文件后，`list` 用 `. "$f"` 在 Hub 主机（root）执行 → git ref 含 `$()`/反引号即可注入（PR #28 引入） | `niuma-audit`（团队自主发现） | **已解决**：继任 Leader 交付 PR #33 合并 `21c2411`（候选 `375f6e1`；reviewer-su → APPROVE WITH FOLLOW-UPS，Low follow-ups 已修；审计描述更新：注入其实在 `up` 的未引用 heredoc 即发生，见 §7.7） | **已解决**（PR #33 合并 `21c2411`） |
| LEAD-20261220-08 | **[Medium] H4 直批无终态守卫**：对已 cancelled/closed 需求的残留待验收卡点「通过」会把需求改回 accepted 并重写 closedAt（旧 room approve 同样有缺口；语义需产品裁决） | `niuma-audit` | **需 Boss 产品语义裁决**（是否拒绝/保留终态） | open |
| LEAD-20261220-09 | **[Low] 旧 `/rooms/acceptance/:id` 重定向丢 query**（含一次性 `?token=`；`router.ts` 未像 meeting 重定向那样带 `to.query`） | `niuma-audit` | 待认领 | open |
| LEAD-20261220-10 | **`test/distributed` F4 与产品创建时 runtime 校验漂移**：`70e5b22` 起无该 runtime 的节点创建即 503 `RUNTIME_UNAVAILABLE`，旧 harness F4 仍期待创建成功、只 `/start` 报 503 → `make test-distributed`/`make verify` 红（基线 56e905d 既有，非 G3 引入） | `niuma-g3`（执行中自主发现） | **已解决**：PR #34 合并 `6f2f33c`（候选 `6e29f5c`；reviewer-g3 → APPROVE WITH FOLLOW-UPS；候选 375f6e1 上 `make verify` exit 0） | **已解决**（PR #34 合并 `6f2f33c`） |
| LEAD-20261220-11 | F4 移除旧的 start-time `RUNTIME_UNAVAILABLE` 断言后，创建后能力刷新仍可达的 start-time guard（internal/app/nodes.go StartAgent 路径）缺专用单测 | `reviewer-g3`（复核中发现） | 待认领 | open |

> 说明：LEAD-01/02 是团队子代理自主发现并已解决的流程记录类 Issue；LEAD-03 来自既有计划而非自主发现。CP1 的「至少一项团队自主发现的 Issue 得到解决」由独立审视者判定是否成立，我不自行认定；如有产品类新发现（`niuma-audit` 输出）会补进本表。

### 7.3 第 2 轮 Frame / Brief（已定，待派）

- **Frame**：需求 LEAD-20261220-03（G3 本地验证入口切片）。场景：作者、独立复核人、集成人在干净检出上需要可重复、跳不过的验证入口；现在 `make check` 漏掉已有 64 个 Web 单测，验证命令散落。本轮结果：`make check` 纳入 `cd web && pnpm test:unit`；新增 `test-web` / `test-contract` / `test-distributed` / `test-race` / `verify` targets；新增 `docs/engineering/ci.md` 说明每层范围、依赖和耗时；相关文档同步。排除：不改产品行为、不加 CI workflow（G1 另立）、不改已有测试断言、不引入新依赖。验收动作与预期：对照实验（故意失败的 Web 单测在改前 `make check` 通过、改后失败、恢复后通过）；各 target 在候选 SHA 通过；`git diff --check` + 相对链接检查。风险：低（构建脚本 + 文档，可 revert）。
- **Brief**：作者 `niuma-g3`；复核 `reviewer-g3`（独立上下文）；基线 `main` `56e905d`；工作树 `.worktrees/lead-g3-verify`，分支 `lead/g3-verify-entry`；写入范围：`Makefile`、`CONTRIBUTING.md`、`README.md`、`docs/engineering/ci.md`（新）、`docs/engineering/improvement-plan.md`、`docs/engineering/playbook.md`（允许最小事实修订 + 版本记录）、`docs/guide/live-sync.md`（仅版本引用）；**前置**：web 依赖已装；**必测反例**：故意失败单测必须被改后 `make check` 拦住；**交回**：commit SHA、推送分支、PR、同 SHA 命令输出（通过/失败/跳过数）、未验证范围、回退办法。
- **现实边界**：Playbook 是线上项目知识的 canonical 源；本会话无 Hub 写入口，无法执行 `kb_write` 同步 → 该 PR 合并后需有入口的人按 [live-sync](../guide/live-sync.md) 同步（列为 follow-up）。


### 7.4 团队审计发现（`niuma-audit`，只读复核；证据已由 lead 抽查）

- **LEAD-20261220-07（High）**：`deploy/preview/preview.sh:136` 接 `--pr <ref>`，`:227-239` 把 `REF=$ref`（未校验）与 `SCENARIO=$scenario` 写进远端 state 文件，`:288-293` 的 `cmd_list` 用 `. "$f"` source → 合法 git ref（如 `feat/x$(id)`）可注入命令，脚本在 Hub 主机上以 root 运行。修复方向：不再 source state 文件（只解析字段），不写无用的 `REF`，用 `valid_name` 校验 `scenario`；补 shell 测试。**未修复**。
- **LEAD-20261220-08（Medium）**：`internal/app/acceptance_closure.go:773-793`（`ApproveAcceptance`）直接 `SetRequirementStatus(..., accepted, ...)`，未做 `work.RequirementClosed` 检查（对比 `:973-1000` 的 `acceptanceNextRequirementStatus`）；`web/src/components/AcceptancesPage.vue:381` 对每张 submitted 卡都给「通过」。可复现状态：需求已 cancelled 但还留着 2 张 submitted 卡（`acceptance_closure_test.go:852-879` 构造过该状态）；点通过会把 cancelled 改回 accepted、重写 closedAt。**产品语义待裁决**，本轮不改。
- **LEAD-20261220-09（Low）**：`web/src/router.ts:128-138` 的 `/rooms/acceptance/:id` 重定向未带 `query: to.query`（`:121-123` 的 meeting 重定向有）；含一次性 `?token=` 的旧链接会丢 token 停在登录页。修复方向：两个 return 都带 `query: to.query`；补 Vitest。**未修复**。
- 审计同时复核通过：H4 approve 路由 Boss-token 限定；acceptance 状态事务内重查；幂等重放 `changed:false` 无重复审计；Boss unread 游标在 approve/reject/supersede/withdraw/room close 均处理；旧验收房 UI 引用已清。

### 7.5 独立复核记录（reviewer-30，独立上下文，只读）

- 复核对象 PR #30（基线 `56e905d` → `7ddda0a`），结论 **APPROVE WITH FOLLOW-UPS**。
- 已核实：`#27/#28/#29` 的 merge SHA/时间/标题；`Makefile` 的 `check` 不含 web 单测；`.github/workflows` 只有 `release.yml`；实跑 `make check`、`pnpm test:unit`（64 passed）；只读 SSH 复核线上计数（requirements 55=8/18/29、tasks 13、acceptances 11=8/3/0、deliveries 214/58、最后消息 13:15:58Z、open rooms 1/2/2）；health/版本/启动时间；相对链接全通；diff 无 token/密钥/消息正文。
- Follow-ups 及处置：① 文档内时间戳早于实际提交（“00:15/00:16/00:30”）→ 已按 Git 实测改为 00:10–00:11 / 00:11 / 00:15；② “4 niuma stopped” 漏计 → 已改为 5 并列出名单（总计 10：2 leader idle + 1 secretary idle + 5 stopped + 2 archived）；③ PR #30 正文未含后续只读核对与 §7 → 更新正文；④ LEAD-07 优先级未定 → 已在登记表显式定为 High、排在候选之前。
- 未核实（如实保留）：聊天原文/介入次数、子代理过程本身无 Git 记录（记录在本文及 CP1 材料）。

### 7.6 第 2 轮交付与复核记录（PR #31，author `niuma-g3`，reviewer `reviewer-g3`）

- **交付**：`build(verify)`，候选 SHA `6413c1c`，merge `228ef6e`。`make check` 纳入 `cd web && pnpm test:unit`；新增 `test-web`/`test-contract`/`test-distributed`/`test-race`/`verify`（顺序 fail-fast）；新增 [ci.md](ci.md)；同步 9 个文档（含 Playbook v3.1，事实同步）。
- **对照实验（同 SHA，作者执行；reviewer-g3 独立复现）**：故意失败 Web 单测 `expect(1).toBe(2)`——基线 56e905d 的 `make check` exit 0（漏过），单跑 `pnpm test:unit` exit 1；改后 `make check` exit 2 停在 `test-web`（1 failed / 64 passed）；删临时测试后 `make check` exit 0（64/64）。reviewer-g3 在 6413c1c 独立重跑同样结果。
- **同 SHA 验证**：`make check` OK（Go 30 pkg；web 64/64）；`make test-contract` OK ~44s（G2 架构 + R1 conformance×3 + A1 验收契约 10 test funcs）；`make test-race` OK ~35s；`make e2e` **45 passed**（191s，单独跑）；`make test-distributed` **FAIL**（既有 F4 drift，1 FAILED/10 PASSED/0 SKIPPED）；`make verify` exit 2 停在 test-distributed。
- **reviewer-g3 → APPROVE WITH FOLLOW-UPS**（独立 worktree `.worktrees/review-g3` 同 SHA 复跑 check/control/test-contract/test-race/test-distributed；核对无产品代码/断言/依赖改动、136 相对链接 0 缺失、无敏感泄露）。Follow-ups 与处置：① R1 flake 记录补全（reviewer 首跑 test-contract 中 `dsh/two_consecutive_turns` timing flake，复跑通过）→ 已写入 ci.md / improvement-plan；② improvement-plan 的 40 tests 旧数 → 已改 45（并注明交付时 40）；③ ci.md 的 exit code 表述 → 已澄清 harness exit 1 vs make exit 2。
- **仍待**（不在本切片）：LEAD-10 F4 修复后复验 `make verify` 全绿；G1 ci.yml + release.yml 同 SHA 门禁（LEAD-04）；Playbook v3.1 线上同步（需 Hub 写入口，无 token）；R1 timing flake 归因。

## 8. 三轮完成与 CP1 提交状态（2026-12-20 01:30 CST）

| 轮次 | 交付 | 状态 | 证据 |
|---|---|---|---|
| 1 恢复 | 本记录 + 全新上下文的接续验证 + account of incident | 已合并：PR #30 → `30d78b2` | §1–§7.5；reviewer-30 → APPROVE WITH FOLLOW-UPS |
| 2 改进 | G3 本地验证入口切片（`make check` 纳入 64 Web 单测；`test-web`/`test-contract`/`test-distributed`/`test-race`/`verify`；ci.md；Playbook v3.1） | 已合并：PR #31 → `228ef6e`；closeout PR #32 → `412ce61` | §7.6；reviewer-g3 → APPROVE WITH FOLLOW-UPS；对照实验 |
| 3 换手 | 继任 Leader（全新上下文、隔离 worktree）自选 **LEAD-07 [High]** 并交付 preview.sh 注入修复 + 8 用例 + 文档；`make verify` exit 0 | 已合并：PR #33 → `21c2411`（候选 `375f6e1`） | §7.7；reviewer-su → APPROVE WITH FOLLOW-UPS |
| follow-up | LEAD-10 F4 分布式 harness 漂移修复（团队自主发现） | 已合并：PR #34 → `6f2f33c`（候选 `6e29f5c`） | §7.7；reviewer-g3 → APPROVE WITH FOLLOW-UPS |

- **合并后树核验**：`main=21c2411`；`git diff 21c2411 375f6e1` 为空（已验证候选树 == 合并树）。候选 `375f6e1` 上：`make check` exit 0（Go 30 包、Web 8 files/64 tests、preview 8 passed）；`make verify` **exit 0**（首次同 SHA 遇 R1 `timeout_and_recovery` timing flake，同一 SHA 重跑 42.0s conformance 通过后全绿：test-contract → test-race → test-distributed 11/11 → e2e 45 passed → `VERIFY OK`；约 6 分钟）。
- **Boss 介入**：本接管以来只有 00:01 CST 的启动语（授权）；没有为推进上述任何一步再找 Boss（记录可证；聊天原文未审计 → 该句按仓库记录记，未知如实保留）。
- **仍需 Boss / 有写入口的人**：① §6 的 `~/.agent-groups` 事故处置与 Hub 身份/入口；② H1/H2/H3/P1/H4 的 Boss 验收与 ≥24h 真实使用回看；③ 线上 Playbook v3.1 同步（`kb_write` + livecheck，需 Hub 写入口；当前线上仍 v3.0 → 存在文档漂移，已记录）；④ LEAD-08 的产品语义裁决；⑤ LEAD-04 G1 CI、LEAD-09、LEAD-11、LEAD-05/06 等 open 项排序。
- **CP1 独立审视结果**：审视者 `cp1-reviewer` 报告已合并为 [001-cp1.md](../checkpoints/001-cp1.md)（PR #36）。整体判定 **未通过**（2 项通过 / 3 项部分 / 1 项证据不足 / 1 项未通过）：正式目录事故构成「无越权」反例；其余多为 Hub 入口缺失/无 CI/单机子代理编排所致证据缺口。五项待 Boss 决定见该报告。
- **未知/未验证**：真实 Hub 主机 SSH/Docker/Caddy 的 preview 回归未演练（测试用本地 stub）；真实模型/真机验收未做；R1 timing flake 仍在；未创建 Hub 需求记录（LEAD IDs 仅存在于仓库登记，待有入口补登）；CP1 报告由独立审视者写，本文不预判结论。
