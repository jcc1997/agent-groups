# Agent Groups Playbook（v4.0）

2026-12-25 · 六个词是什么意思见[方法论](../concepts.md)。这里写它们在 Agent Groups 这个项目里具体是什么，用同一个 issue 贯穿：**接入一个新的 Agent runtime**。

## Track：我们有哪几条业务线

每条都要长期有人维护，也能单独变好。

| Track | 长期要做好什么 | 主要代码 |
|---|---|---|
| **CoS** | 用户聊着就能把项目建起来、管起来 | `internal/app/{setup,cos}.go`、`web/src/pages/SetupPage.vue` |
| **项目管理** | issue 和 task 走到哪一步、在谁手上，一眼看清 | `internal/domain/work`、`internal/app/{tools_work,acceptance_closure}.go` |
| **沟通** | 消息送得到，不丢，不乱 | `internal/domain/{rooms,delivery}`、`internal/app/{rooms,delivery,meetings}*.go` |
| **文档和知识** | 写下的东西找得到、用得上 | `internal/domain/{knowledge,whiteboard}`、`internal/infra/{boards,files,autogit}` |
| **Runtime** | 各种 Agent 在各台机器上稳定干活 | `internal/{runtime,node,nodewire,nodedist}` |
| **方法论** | Leader 和 Niuma 拿到提示词和 skill，就会这样做事 | `internal/domain/agents`、`docs/concepts.md` |
| **Infra** | 我们自己开发、检查、发布得顺，在用的 Hub 稳定 | `Makefile`、`scripts`、`test`、`.github`、`internal/infra/sqlite` |

Web 界面跟着各条 Track 的功能走，不单独成一条。方法论写给所有用户的 Leader，只有我们自己用的 Playbook 和仓库 skill 归 Infra。

**Bootstrap 不是一条 Track，是我们做事的方式**：用 Hub 开发 Hub。用着不顺，就按问题所在的 Track 提 Proposal，每个人都有这个责任。

## Frame：怎么框定一个 issue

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

框得够不够具体，看一点：Niuma 拿到后，还需不需要猜改哪里、做到哪。

## Brief：怎么交给 Niuma

一个 task 一份，没有聊天记录也能照着做。一份 Brief 有五部分：要什么、不碰什么、怎么做、验收、预算和交回。同一个文件同一时间只有一个人改，谁写的不能自己复核；要不要复核见 [ship-change](../../.agents/skills/ship-change/SKILL.md) 的强度表。完整例子见 [brief.md](../../.agents/skills/feature-acceptance/references/brief.md)。

- **要什么**：结果和怎样算完成（对应 Frame 的哪几条）
- **不碰什么**：范围、别人正在改的目录
- **怎么做**：从哪看起、给映射或命令、机械改动用脚本、先写测试还是直接改、注意事项
- **验收**：要跑的最小命令集（自己改的包/相关的几条 spec）；整套 `make check`、`make e2e` 由合并的人在代码有改动时跑，`make verify` 只在发布候选或整体验收前跑
- **预算和交回**：时间目标 15–20 分钟；卡住约 5 分钟就交回并说明卡在哪；超过 20 分钟 Leader 先看提交到哪，再决定拆出去；Handback 写清每条验收的真实结果和耗时

> **要什么**：task 1 常驻 driver 做好，对应 Frame「假 CLI 测试通过」：多轮同一 session、取消、超时、重启恢复都过。
>
> **不碰什么**：只改 `internal/runtime/adapters/<新 runtime>` 和假 CLI 测试文件，不动投递和房间。
>
> **怎么做**：分支 `issue/<issue ID>-runtime-driver`，从 `docs/runtime-integration-standard.md` 看起。先写假 CLI 测试并看到它失败，再实现；不做 one-shot 退路。
>
> **验收**：`go test ./internal/runtime -run Test<新 runtime> -count=1` 通过。
>
> **预算和交回**：目标 15–20 分钟；卡住约 5 分钟就交回，说明卡在哪。Handback 写清每条验收的真实结果和耗时，没验证的写明。

## Handback：交回什么

一定有 PR 和测试结果，和 Brief 逐条对应，再说明哪些没验证。做不下去就说卡在哪里、谁能解除。检查没跑或跳过了，要写出来。

> DONE。PR 链接，SHA。四种情况的测试各在哪里、结果如何。没验证：Linux 上的重启恢复。

## Rollup：怎么向上汇报

每个工作日一次。攒够一批能验收的，或者卡住了，随时发。日常 Rollup 默认按任务状态（task-by-task status）：按 Track 分段，一行一个 task，写做完的、可以一起验收的、谁在做什么、卡住的、接下来做什么。没变化的不写，细节放链接。

带上成本——每个 task 花了多少时间、多少 tokens、复核花了多少；超预算就拆细或改成脚本。

> **Runtime**
> **请验收**：新 runtime 已在验收环境，约 5 分钟。PR 和步骤见链接
> **在做**：Niuma A 补 Linux 上的重启恢复
> **接下来**：整理各 runtime 共用的测试

请 Boss 验收时附一份验收 Rollup（acceptance Rollup）：哪个版本、去哪里看、应该看到什么。写法见 [submit.md](../../.agents/skills/feature-acceptance/references/submit.md)。

没有 Boss 拍板就走不下去的，写成「需要决定」：推荐、代价、等待期间做什么。没回复不等于同意。改变权限、数据格式、消息重放或跨端协议，以及发布、动正式数据，都属于这一类。

## Proposal：怎么提议一个 issue

写背景、两个以上可选方案和各自代价、推荐哪个。提之前先查有没有重复的。已有的工作不等它。

> **背景**：接入第六个 runtime 时，同样的假 CLI 又写了一遍。**方案**：抽出共用测试工具，或维持现状。**推荐**：抽出来，下次接入少写一份。

## 怎么改

谁觉得不好用都可以提，在真实工作里试过，再改这里。现在以仓库里的这份为准，合并后按[线上同步](../guide/live-sync.md)更新 Hub 里的副本。

具体怎么操作不写在这里：接手用 [bootstrap](../../.agents/skills/bootstrap/SKILL.md)，改动到合并用 [ship-change](../../.agents/skills/ship-change/SKILL.md)，交验收用 [feature-acceptance](../../.agents/skills/feature-acceptance/SKILL.md)，发布和事故见 [release.md](../engineering/release.md)。
