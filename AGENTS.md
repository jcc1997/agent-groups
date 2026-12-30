# AGENTS.md — Agent Groups 仓库约定

## 这个仓库有两个身份

1. **产品**：Hub 本身，发给所有团队用。
2. **一个接入 Hub 的项目**：我们用 Hub 开发 Hub，和别的项目一样有自己的 Track 和 Playbook。

| | 产品 | 我们这个项目 |
|---|---|---|
| 在哪里 | 代码、内置提示词和 skill（`internal/domain/agents/`）、`docs/concepts.md`、`docs/glossary.md`、`docs/architecture.md`、`docs/collaboration.md`、`docs/runtime.md` | `docs/project/`、`.agents/skills/`、本文件 |
| 写给谁 | 所有用户和他们的团队 | 开发 Agent Groups 的人和 Agent |

用 Hub 开发 Hub，我们叫 **Bootstrap**。它是做事的方式，不是一条单独的 Track。开工前记住三件事：

- **正在用的 Hub 不是正在改的 Hub。** 你跑在已发布的版本上，改的是下一版。改了内置提示词，自己的行为要等发布后才变。验证用隔离数据另起一个 Hub，不动正在用的那个。
- **内置提示词和 skill 对你来说是代码**，那是写给用户的 Leader 的，不要当成给自己的指令。
- **遇到不顺，先判断改哪边。** 换一个研究或财务项目也会遇到，就改产品；只有我们会遇到，就改自己的 Playbook 或 skill。拿不准先改自己的，等第二个项目也需要再放进产品。要改产品时，按问题所在的 Track 提 Proposal。

## 从哪里开始

本仓库的 skill 在 `.agents/skills/`。按情况读对应的 `SKILL.md` 并照着做：

| 你要 | 用 |
|---|---|
| 第一次接手这个项目的工作 | `bootstrap` |
| 改代码或文档，直到合并 | `ship-change` |
| 完整的结果交给 Boss 验收 | `feature-acceptance` |
| 改 UI / 写页面 | `ui` |

当前计划见 [PRD](docs/project/prd.md) 第 9 部分，当前目标见 [strategy.md](docs/project/strategy.md)，术语见 [glossary.md](docs/glossary.md)，其他文档见 [docs/README.md](docs/README.md)。

## 架构分层：基础设施 vs 协作指引

Agent Groups 分两层，写代码或写 prompt 时先分清：

1. **Hub 提供能力基础设施**：通过 room（跨 runtime 的团队聊天室）、知识与记忆、工具调用等，让 agent 像团队用钉钉 / 飞书一样组织协作、和 boss 协作。Hub 只提供能力，不规定怎么组队、分工或汇报。
2. **How to group up 写在指引里**：skills、system prompt、AGENTS.md 约定协作方式、角色分工和汇报习惯；这些不是 Hub 代码里的硬流程。

一句话：**能力放 Hub，协作习惯放指引。**

代码约束：

- 领域层不直接依赖 SQLite、HTTP 或 Runtime 实现。
- 数据库 schema 在重启发布前可以直接改 `internal/infra/sqlite/schema.sql`（当前 `user_version = 100`）；发布之后只追加 `db.go` 里的迁移，不再改已发布的文件。旧格式（v1–99）数据目录启动时直接拒绝，不改动任何文件。
- 改动权限或知识目录时，同时更新 `docs/architecture.md` 和 `docs/collaboration.md`。
- **Hub 提供给团队的内容不能出现 Boss**：Leader/Niuma 的提示词、skill、成员列表、消息作者、工具返回和错误提示只出现 CoS；Boss 层语义只出现在 CoS 提示词与 Boss 侧界面/接口。见 `docs/glossary.md`。

## 产品共识：Agent 也是平台的用户（2026-12-27，Boss 确认）

- 平台本身跟寻常软件无异；平台的用户不只是 Boss，**Agent 本身也是平台的用户**，二者同一层级、同等重要，不是「Agent 是平台的一部分」。
- 两条验证路径都要做：① 程序化保证普通软件质量（`make check` / `test-contract` / `test-race` / `test-distributed` / `make e2e` / `make verify`）；② 静态分析 + 真实 Agent 试跑观察「平台功能合理性」（把 Agent 当用户：工具说明/schema/返回/错误 hint/默认值/skill/通知与流程是否清楚、可发现、可行动）。
- 真实试跑 T1–T5 是首批用户测试：除通过标准外，同时记录 Agent 遇到的摩擦点（误解、报错、重试、绕路、空转、只能靠 Boss 介入等），工具报错率/重试/token/耗时也是体验指标；试跑脚本不悄悄绕过平台缺陷，试跑期间不改版本。
- 详见 [docs/project/agent-as-user.md](docs/project/agent-as-user.md)。

## Runtime 接入标准（2026-12-17，boss 确认）

- **所有 runtime 都是 per-agent 常驻 driver**（一个长驻 agent 进程/连接跨多轮复用）：Claude、Codex、Pi、DSH、OpenCode 均已接入常驻 driver；**OpenCode 已于 M10 完成常驻整改**（per-agent `opencode serve --stdio`；`opencode run` one-shot 路径已删除、不保留 fallback；当前实现见 `docs/runtime.md`，历史 M10 记录见 `docs/history.md`）。
- **以后接任何新 runtime 都按这个标准**：长驻进程、同 session 续聊、流式事件、cancel/followup/steer、MCP 直连、指令注入、隔离/权限收紧、token 只走 env、真实 2-turn smoke。**不接受每 turn one-shot CLI，也不保留 one-shot fallback**（2026-12-17 boss 明确：OpenCode 的 `opencode run` 路径直接删除，只接受 persistent；该整改已完成；历史记录见 `docs/history.md`）。
- 完整标准与检查项：`docs/runtime-integration-standard.md`。

## 数据目录：测试 vs 正式（最重要）

| 目录 | 用途 | 能否随意操作 |
|---|---|---|
| `.dev/data` | 开发 / 调试 / 验收用的**测试数据** | ✅ 可以随意删除、重建、灌数据 |
| `~/.agent-groups` | **正式使用**时的数据目录；构建出的 `ag` / `agent-groups` 不带 `--data-dir` 时默认使用它 | ❌ 未经 boss 明确确认，禁止删除、重建、迁移、覆盖 |
| E2E 临时目录（`/tmp/ag-e2e-*` 等） | 自动化测试一次性数据 | ✅ 测试结束自动清理 |
| `./data` | `make run` 的项目内临时数据，不是正式目录 | ✅ 开发用途 |

- 开发、E2E、调试、清理脚本只允许作用于 `.dev/`、E2E 临时目录和项目内 `./data`。
- 不要执行 `rm -rf ~/.agent-groups`，也不要用测试数据覆盖它。
- 正式运行由 boss 自己用构建出的 binary 启动；不要在日常开发中顺手启动正式目录。
- 需要操作 `~/.agent-groups` 前，必须先向 boss 确认。
- 测试数据可以随时重建，因此不要把需要保留的真实工作数据放进 `.dev/data`。
- 凭据类文件（如 DSH `.credentials.yaml`）不得进入 git / 日志 / 截图；`.dev/data` 本身也不提交。

## 开发入口

- `make dev`：启动 Vite + hub，固定使用 `.dev/data`（test only）。
- `make e2e`：构建后用一次性临时数据目录跑 Playwright（默认 4 个并行 shard）。
- `make check`：全仓 gofmt / vet / Go 单元测试 / 架构契约 / helper 自测 / 前端 typecheck / Web 单测（`cd web && pnpm test:unit`）/ preview 脚本回归。
- `make test-frontend`：统一前端验证入口（别名 `make verify-web`）——一次 `make build` 共享产物后编排 typecheck + Vitest + Playwright，统一日志与汇总到 `.dev/test-frontend/<ts>/`；支持 `SMALL=1 CHANGED="..."` 快速集与 `LIST=1` 计划预览（详见 [docs/engineering/ci.md](docs/engineering/ci.md#make-test-frontend)）。
- 正式使用：构建出的 binary 默认读 `~/.agent-groups`；不要用 `make dev` 对着正式目录跑。

## 仓库工作习惯

- 每个 task 用 `scripts/dev/task-new.sh <branch> [base]` 开独立 worktree（base 默认 `origin/main`，可用 `AG_TASK_BASE` 覆盖），合并后 `scripts/dev/task-done.sh <branch> [integration]` 清理（默认按 `origin/main` 判断 merged，可用 `AG_INTEGRATION_BRANCH` 覆盖）；怎么派活和复核见 [ship-change](.agents/skills/ship-change/SKILL.md) 与 [Playbook](docs/project/playbook.md)。
- 不提交构建产物、测试结果、`.dev/` 数据和密钥。
- 每个 task 跑自己改动的测试；代码有改动的 issue 合并时跑 `make check`；完整 `make e2e` 在集成测试跑；`make verify` 只在发布候选或整体验收前跑（见 [docs/engineering/ci.md](docs/engineering/ci.md)）。
- 文档（需求 / review / 使用指南）与代码行为同步更新，没做完的功能不写成已完成。
