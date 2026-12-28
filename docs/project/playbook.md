# Agent Groups Playbook（v5.0）

2026-12-26 · 六个词是什么意思见[方法论](../concepts.md)。这里写它们在 Agent Groups 这个项目里具体是什么，用同一个 issue 贯穿：**接入一个新的 Agent runtime**。

## Track

每条都要长期有人维护，也能单独变好。

| Track | 长期要做好什么 | 主要代码 |
|---|---|---|
| **CoS** | 用户聊着就能把项目建起来、管起来 | `internal/app/{setup,cos}.go`、`web/src/pages/SetupPage.vue` |
| **项目管理** | issue 和 task 走到哪一步、在谁手上，一眼看清 | `internal/domain/work`、`internal/app/{issues,tools_work,work_decisions,request_decisions,work_overview}.go` |
| **沟通** | 消息送得到，不丢，不乱 | `internal/domain/{rooms,delivery}`、`internal/app/{rooms,delivery,office_delivery,notices,page_router}*.go` |
| **文档和知识** | 写下的东西找得到、用得上 | `internal/domain/{knowledge,whiteboard}`、`internal/infra/{boards,files,autogit}` |
| **Runtime** | 各种 Agent 在各台机器上稳定干活 | `internal/{runtime,node,nodewire,nodedist}` |
| **方法论** | Leader 和 Niuma 拿到共同/角色提示词、人格和 skill，就会这样做事 | `internal/domain/agents`、`docs/concepts.md` |
| **Infra** | 我们自己开发、检查、发布得顺，在用的 Hub 稳定 | `Makefile`、`scripts`、`test`、`.github`、`internal/infra/sqlite` |

Web 界面跟着各条 Track 的功能走，不单独成一条。方法论写给所有用户的 Leader，只有我们自己用的 Playbook 和仓库 skill 归 Infra。

**Bootstrap 不是一条 Track，是我们做事的方式**：用 Hub 开发 Hub。用着不顺，就按问题所在的 Track 提 Proposal，每个人都有这个责任。

## Frame

Leader 先看代码，再写清四件事：怎样算完成、动哪块代码、拆成哪几个 task、谁先谁后。从「怎样算完成」倒推，优先写成能跑的测试。

> **怎样算完成**：新 runtime 通过[接入标准](../runtime-integration-standard.md)和通用的 `internal/runtime/conformance_test.go`；真实对话两轮，停掉再启动还能接上。
>
> **动哪块代码**：主体在 `internal/runtime/adapters/<新 runtime>`。接入点是 `internal/domain/shared/types.go`、`internal/runtime/{detect,manager}.go`、`internal/node/executor.go` 和 `web/src/components/leader/CreateLeaderDialog.vue`。不动投递和房间。
>
> | task | 怎样算完成 | 先后 |
> |---|---|---|
> | 1. 常驻 driver | 假 CLI 测试通过：多轮同一 session、取消、超时、重启恢复 | 先做 |
> | 2. 权限和隔离 | 测试通过：读不到工作区外的文件，凭据不进日志 | 1 之后 |
> | 3. 接入 Node 和界面 | Node 能上报，创建 Leader 时能选到 | 1 之后，与 2 并行 |
> | 4. 真实跑一次 | 两轮对话和重启恢复的运行记录 | 最后 |

先做什么，按这个顺序：主干坏了、数据或凭据有风险；Boss 这轮等着验收的；其他。

框得够不够具体，看一点：Niuma 拿到后，还需不需要猜改哪里、做到哪。一个 issue 一个分支、一个草稿 PR，Frame 写在 PR 最前面；每个 task 目标 15–20 分钟，超过就再拆。

## Brief

一个 task 一份，没有聊天记录也能照着做。一份 Brief 有五部分：要什么、不碰什么、怎么做、验收、预算和交回。同一个文件同一时间只有一个人改，谁写的不能自己复核；要不要复核见 [ship-change](../../.agents/skills/ship-change/SKILL.md) 的强度表。模板见 [brief-template.md](../../scripts/dev/brief-template.md)；要跑哪些检查、审不审、预算和超时怎么办见 [ship-change](../../.agents/skills/ship-change/SKILL.md)。

- **要什么**：结果和怎样算完成（对应 Frame 的哪几条）
- **不碰什么**：范围、别人正在改的目录
- **怎么做**：从哪看起、给映射或命令、机械改动（改名、批量替换、搬运）用脚本按映射做、先写测试还是直接改、注意事项
- **验收**：要跑的最小命令集（自己改的包 / 相关的几条 spec / 新写测试），以及需要走一遍的真实界面或进程
- **预算和交回**：时间目标、卡住怎么办、Handback 写什么（见 [ship-change](../../.agents/skills/ship-change/SKILL.md)）
- 先问再做：发布、删除、花钱、对外发消息，先问上一级；[Playbook](../project/playbook.md) 或 [release.md](../engineering/release.md) 写明可直接做的除外

> **要什么**：task 1 常驻 driver 做好，对应 Frame「假 CLI 测试通过」：多轮同一 session、取消、超时、重启恢复都过。
>
> **不碰什么**：只改 `internal/runtime/adapters/<新 runtime>` 和假 CLI 测试文件，不动投递和房间。
>
> **怎么做**：分支 `issue/<issue ID>-runtime-driver`，用 `scripts/dev/task-new.sh` 开 worktree，从 `docs/runtime-integration-standard.md` 看起。先写假 CLI 测试并看到它失败，再实现；不做 one-shot 退路。
>
> **验收**：`go test ./internal/runtime -run Test<新 runtime> -count=1` 通过。
>
> **预算和交回**：目标 15–20 分钟；卡住约 5 分钟就交回，说明卡在哪。Handback 写清每条验收的真实结果和耗时，没验证的写明。

**谁写的不能自己复核。** 最严档用于沟通、Runtime、项目管理里改到数据、投递、权限、恢复的 task：一位独立复核人静态读改动、主动找反例，限时约 5 分钟。一般档作者自查加自动化检查。只审测试判断不了的改动；机械改名、搬运、加测试、纯文档由编译器和自动化检查验证，不派复核人，Leader 也不重读 diff。机械改动按 Brief 的映射用批量命令做（如 `git grep -l … | xargs perl -pi -e …`），让编译和测试列出剩下的，只修替换弄坏的地方。

## Handback

没做到和没验证的写在最前，再对着 Brief 逐条写结果，附上别人打得开的链接；要有提交（PR 链接、SHA）和每条验收的真实结果。做不下去就说卡在哪里、试过什么、需要谁做什么。检查没跑或跳过了，要写出来。

> 没做到 / 没验证：Linux 上的重启恢复。
>
> DONE。PR 链接，SHA。四种情况的测试各在哪里、结果如何；按 Brief 逐条对应。

## Rollup

每个工作日一次。有变化就说：做完了什么、卡在哪、接下来做什么。攒够一批能验收的，或者卡住了，随时发。日常 Rollup 默认按任务状态（task-by-task status）：按 Track 分段，一行一个 task，写做完的、可以一起验收的、谁在做什么、卡住的、接下来做什么。没变化的不写，细节放链接。

带上消耗——每个 task 花了多少时间、多少 tokens（只看 token 消耗，不统计金额）、复核花了多少；超预算就拆细或改成脚本。

> **Runtime**
> **请验收**：新 runtime 已在验收环境，约 5 分钟。PR 和步骤见链接
> **在做**：Niuma A 补 Linux 上的重启恢复
> **接下来**：整理各 runtime 共用的测试

请 Boss 验收时附一份验收 Rollup（acceptance Rollup）：对着 Frame 逐条写结果和证据——哪个版本、去哪里看、应该看到什么。写法见 [submit.md](../../.agents/skills/feature-acceptance/references/submit.md)。它是冻结快照的验收清单，不是日常状态。

没有 Boss 拍板就走不下去的，写成「需要决定」：推荐、代价、等待期间做什么。没回复不等于同意。改变权限、数据格式、消息重放或跨端协议，以及发布、动正式数据，都属于这一类。

**合并前**：代码有改动的，合并的人跑 `make check`（`gofmt` / `go vet` / 全部 Go 测试 / Web 类型检查与单测 / preview 回归）；完整 `make e2e` 属集成测试，`make verify` 只在发布候选或整体验收前跑。rebase 最新分支后合并，报告合并 SHA 和每个 task 的 token 消耗与耗时。**合并不等于发布**：发布、回退和正式数据操作按 [release.md](../engineering/release.md) 由 Boss 另行授权，先固定候选 SHA、定退路，再打 `v*` 标签或手动触发，发布后核对版本、健康、Node 重连和最短路径。基础模块不送 Boss 验收，只在进度里报一声。

## Proposal

写清背景、几个方案和代价、推荐哪个。提之前先查有没有重复的。已有的工作不等它；Proposal 批了不会打断手上的事。

> **背景**：接入第六个 runtime 时，同样的假 CLI 又写了一遍。**方案**：抽出共用测试工具，或维持现状。**推荐**：抽出来，下次接入少写一份。

## 怎么改

谁觉得不好用都可以提，在真实工作里试过，再改这里。现在以仓库里的这份为准。

具体怎么操作不写在这里：接手用 [bootstrap](../../.agents/skills/bootstrap/SKILL.md)，改动到合并用 [ship-change](../../.agents/skills/ship-change/SKILL.md)，交验收用 [feature-acceptance](../../.agents/skills/feature-acceptance/SKILL.md)，检查和发布见 [ci.md](../engineering/ci.md)、[release.md](../engineering/release.md)。
