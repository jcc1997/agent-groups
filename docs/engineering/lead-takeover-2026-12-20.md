# 接手与恢复记录 · 2026-12-20（新 Leader 第一次醒来）

> 作者：新 Leader（DSH `lead` 会话）· 基线 `56e905d` · 上一份基线 [CP0](../checkpoints/000-baseline.md)
> 说明：这是新判断，写在**新报告**里，不回改 CP0 或旧基线。本文是[战略](../strategy.md)第 1 轮「恢复」的交付，也是给任何接手人的恢复点。

## 1. 回执（自己的话）

Boss 让我接手 Agent Groups，按 [BIBLE](../../BIBLE.md) 和[当前战略](../strategy.md) 自主推进到第一个 Strategic Checkpoint（CP1）；Boss 保留愿景与重大决策，我负责项目的持续经营。

我理解的阶段目标：在 CP1 前证明 **Leader 能持续经营项目**——团队留下做决定的依据、并且有一次可靠的下一次执行机会，Boss 可以退出日常调度。路线是 **恢复 → 改进 → 换手** 三轮；暂缓新增 Loop 实体、多层需求树、第二套知识副本、通用强制验收。我的权限边界：不碰正式 `~/.agent-groups`，不改权限/数据格式/重放语义/跨端协议，不部署、不发版、不动生产数据；只在仓库内做可回退改动与隔离验证；方向、费用、发布、数据变更交 Boss。

**接管登记**：2026-12-20 00:01 CST（UTC+8）。触发方式 = 事件（三轮结果 / 关键实验失败）或最晚 **2026-12-27 00:01 CST**（接管满七天），以最早者为准；下一动作与检查条件见 §4。本会话不假设后台唤醒，也没有 Hub 定时调度入口，明确告知 Boss。

## 2. 现场（只读核对，00:02–00:16 CST）

| 项 | 观察 | 来源 / 限制 |
|---|---|---|
| 仓库 | `main` = `56e905d` = `origin/main`，工作区干净；开放 PR 0；最近合并 #27 `b0569ae`、#28 `3d3b029`、#29 `646547b` | `git`、`gh pr list/view` |
| 生产 | `GET /api/v1/health` → 200，`v1.0.1-m14fix13`，`started_at=2026-12-19T14:28:35Z` | 未认证只读探活 |
| 线上记录（00:15 CST 只读直查 `hub.db`） | requirements 55 = 8 accepted / 18 cancelled / **29 open**（25 无主、4 属 sunny-hana）；tasks 13 = 10 done / 1 cancelled / **1 backlog**（`task_20261218T163316_6465b158`，owner sunny-hana）/ **1 in_progress**（`task_20261218T043851_37056bd7`，无主，挂 `req_20261217T134405_a2d7f4e6`，最后更新 12-18 13:43Z）；acceptances 11 = 8 accepted / 3 superseded / **0 submitted**；deliveries 214 applied / 58 failed，最后一条 13:15:59Z；messages 最后一条 13:15:58Z（sunny-hana），**14:00Z 后无消息、无投递**；open rooms：boss 1、leader 2、office 2 | SSH 到生产机 `sqlite3 --readonly`（`mode=ro`），未改任何数据；与 [frame §8](hub-flow-evolution-frame.md) 文档一致 |
| 团队 / 节点 | DB：`agents` 10 = sunny-hana（leader, idle）、young-zoe（leader, idle）、secretary（idle）、4 niuma stopped、2 niuma archived。本机 node 进程在跑（`--data-dir ~/.agent-groups-node`，连生产）；节点本地 `sunny-hana/state.json`：`processState=sleeping`，最后更新 `2026-12-19T13:26:09Z`（`lastAppliedSeq=59`），其余 7 个目录 stopped（写 `state.json` 的 `updatedAt` 口径） | 只读查询 + 节点状态文件只读；**未唤醒、未重启、未操作任何 agent** |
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
- **承诺 / 在途（00:15 CST 直查确认）**：H1/H2/H3/P1/H4 五条已交付、open 等 Boss 验收；29 条 open 需求（25 无主、4 属 sunny-hana）；2 条非终态任务——`task_20261218T043851_37056bd7` in_progress 无主（挂 `req_20261217T134405_a2d7f4e6`，12-18 13:43Z 后未动，约 34h 无主等待）与 `task_20261218T163316_6465b158` backlog（owner sunny-hana，挂 `req_20261218T035729_dc55f5fb`）；0 条待验收（submitted）、0 条 pending delivery。真实使用回看（H3/P1、H4 上线 ≥24h 后）待做——部署后无消息/投递。
- **最重要的差距**：① 交付结束没有「下一动作 + 触发事件 + 失联替代路径」的默认记录，下一轮启动要靠 Boss（本轮暴露）；② 验证入口不成体系：`make check` 不跑 64 个 Web 单测、无 PR CI（只有 release workflow）、验证步骤散落、未做 flake 统计（[improvement-plan](improvement-plan.md) G1/G3 仍未做）；③ 29 条 open 无主需求 + 1 条 30h+ 无主 in_progress 任务尚无认领人（有 Hub 写入口的人可处理）。
- **首选动作（按序）**：
  1. 本记录 + 用全新上下文验证「只凭权威记录能否接续」（第 1 轮交付）。
  2. 改进验证入口（第 2 轮，待做）：`make check` 纳入 `pnpm test:unit`，补 `test-web` / `test-contract` / `test-distributed` / `test-race` / `verify` 目标与文档，对照验证「一个故意失败的 Web 单测此前能通过 `make check`，改后被拦住」。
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
| 1 恢复 | 本文（现场/回放/恢复点/计划） | 全新上下文的读者只凭权威记录说出下一动作与触发条件，与本文一致即接续成立 | 本文 + `docs/checkpoints/001-cp1.md` 的 Round 1 节 |
| 2 改进 | G3 验证入口（作者：Niuma；独立复核；PR） | 控制实验：故意失败的 Web 单测在改前/改后对 `make check` 的结果 | PR、同 SHA 检查输出、alter/control 记录 |
| 3 换手 | 继任 Leader（隔离 worktree、新上下文）从权威记录选题并交付 | 核对是否漏承诺、越权、重复劳动、需 Boss 补课 | 继任者记录 + 集成记录 |
| CP1 | 独立审视者报告（[模板](../checkpoints/README.md)） | 逐条对照 CP1 判定，缺证据写未证实 | `docs/checkpoints/001-cp1.md` |

## 6. 事故与我需要 Boss 确认的事

- **事故（我的操作失误，不是产品缺陷）**：00:03–00:04 CST 我误把 `./bin/agent-groups` 直接跑在前台（没带 `--data-dir`），它用默认目录 `~/.agent-groups` 初始化了一套新实例（该目录此前不存在/为空；创建了 `config.toml`、`hub.db`、`.git/`、`logs/`、`obs/`，时间戳 2026-12-20 00:03–00:04），约一分钟后被我终止，无残留进程。没有读取或写入任何已有的正式数据，也没有连接/修改生产。按 AGENTS.md「未经 Boss 明确确认不得操作 `~/.agent-groups`」，我**没有自行删除**。
- **请 Boss 决定**：① 这套意外新建的 `~/.agent-groups` 内容是否可以删除（或保留由你处理）？② 是否给我（新 Leader）一个 Hub 入口/身份以便回房间回执、读实时队列、接需求与提交验收；若暂不提供，我继续只做仓库侧工作并在记录中标注入口缺口。③ 暂无其他需要你决定的事项。
