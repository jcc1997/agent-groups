---
name: bootstrap
description: Start working on the Agent Groups repository. Use once when a new contributor or agent (or a fresh context) takes over this project.
---

# 接手 Agent Groups

> **读者**：第一次接手这个仓库的人或 Agent（新会话也可以从这里看起）。产品内置给用户的 skill 在 `internal/domain/agents/skills/`，不是这份。

## 1. 看现场

按顺序读，读到能开工为止：

1. [docs/README.md](../../../docs/README.md)：仓库文档总索引（架构、协作、术语、工程、测试）。
2. [AGENTS.md](../../../AGENTS.md)：仓库约定（分层、数据目录、Runtime 标准、开发入口）。
3. `git log --oneline -15 origin/main` 和最近的 PR：上一批做到哪。

文档和现场不一致时，以代码和 git 记录为准，把差异修掉或记下来。

## 2. 现在在哪

- 开发分支和发布分支都是 `main`。
- 基线：`git log --oneline -1 origin/main`，`make check` 应全绿；不绿先修主干。环境准备见 [references/environment.md](references/environment.md)。
- 新 task 用 `scripts/dev/task-new.sh <branch> [base]` 开 worktree（base 默认 `origin/main`，可用 `AG_TASK_BASE` 覆盖），`.dev/` 里已有 `.dev/common.md` 和 `.dev/brief.md`；合并后用 `scripts/dev/task-done.sh <branch> [integration]` 清理（默认按 `origin/main` 判断 merged，可用 `AG_INTEGRATION_BRANCH` 覆盖）。

## 3. 日常怎么干

- **怎么做、怎么审、worktree、预算**：全在 [ship-change](../ship-change/SKILL.md)，别的文档不重复。
- **一个 task 一份 Brief**，按 `scripts/dev/brief-template.md` 写全五段（要什么、不碰什么、怎么做、验收、预算和交回），「怎么做」必填。
- **一批**：开 issue 分支和草稿 PR（Frame 在最前）→ 拆 task → 派 → 收 Handback → 按强度审 → 合并到 `main` → 记耗时和 tokens。
- **文档**在批次末尾统一改一次。
- **验收**只在完整结果时交给 Boss（[feature-acceptance](../feature-acceptance/SKILL.md)）。

## 不能做的事

- 不碰正式数据目录 `~/.agent-groups`。
- 没有授权不发布、不动生产、不放宽权限。
- 不向别人索取聊天里的密钥，不借用别人的登录态。
