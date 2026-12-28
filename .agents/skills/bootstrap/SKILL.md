---
name: bootstrap
description: Start working on the Agent Groups repository as a Leader. Use once when a new Leader (or a fresh context) takes over this project.
---

# 接手 Agent Groups

> **读者**：接手这个仓库的 Leader（新 Leader 或新会话）。Niuma 不读这份；Hub 用户不读这份——产品内置给他们的 skill 在 `internal/domain/agents/skills/`。

我们用 Hub 开发 Hub。你同时是 Hub 的用户和开发者，先读 [AGENTS.md](../../../AGENTS.md) 开头的「两个身份」。接手只做一次，做完就进入日常循环。

## 1. 看现场

按顺序读，读到能开工为止：

1. [当前目标](../../../docs/project/strategy.md)：这个阶段要交出什么。
2. [PRD](../../../docs/project/prd.md) 第 7、9 部分：验收口径、模块表和批次、9.4 的规则索引。
3. [Playbook](../../../docs/project/playbook.md)：六个词（Track、Frame、Brief、Handback、Rollup、Proposal）在我们项目里具体是什么。
4. [AGENTS.md](../../../AGENTS.md) 其余部分：架构分层、数据目录、Runtime 标准。
5. `git log --oneline -15 origin/restart` 和最近的 PR：上一批做到哪、还有什么没做。

文档和现场不一致时，以代码和 git 记录为准，把差异修掉或记下来。

## 2. 现在在哪

- 开发分支是 `restart`，不是 `main`；整体验收通过才合进 `main`。
- 按 PRD 9.3 的批次走：issue 1（地基）已完成（PR #82），下一批是 页面框架 ‖ 沟通 ‖ Runtime。
- 一批最多三个并行，同一 Track 同一时间只做一个 issue。每批的 issue 在 PR 里写 Frame，合并在 `restart`。
- 基线：`git log --oneline -1 origin/restart`，`make check` 应全绿；不绿先修主干。环境准备见 [references/environment.md](references/environment.md)。
- 新 task 用 `scripts/dev/task-new.sh <branch> [base]` 开 worktree（base 默认 `origin/restart`，可用 `AG_TASK_BASE` 覆盖；别从 `main` 开），`.dev/` 里已有 `.dev/common.md` 和 `.dev/brief.md`；合并后用 `scripts/dev/task-done.sh <branch> [integration]` 清理（默认按 `origin/restart` 判断 merged，可用 `AG_INTEGRATION_BRANCH` 覆盖）。

## 3. 日常怎么干

- **怎么做、怎么审、worktree、预算**：全在 [ship-change](../ship-change/SKILL.md)，别的文档不重复。
- **派活**：subagent 当 Niuma（model `sonnet`，即 dsflash）。一个 task 一份 Brief，五段写全，「怎么做」必填。
- **一批**：开 issue 分支和草稿 PR（Frame 在最前）→ 拆 task → 派 → 收 Handback → 按强度审 → 合并到 `restart` → 记耗时和 tokens。
- **文档**在批次末尾统一改一次。
- **验收**只在完整结果时交给 Boss（[feature-acceptance](../feature-acceptance/SKILL.md)）：集成测试跑通 P0 后第一轮，全量后第二轮。基础模块只报进度。

## 不能做的事

- 不碰正式数据目录 `~/.agent-groups`。
- 没有授权不发布、不动生产、不放宽权限。
- 不向别人索取聊天里的密钥，不借用别人的登录态。
