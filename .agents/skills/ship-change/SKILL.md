---
name: ship-change
description: Take one module issue from Frame to a merged PR. Use when planning, delegating, reviewing or merging work in the Agent Groups repository.
---

# 把一个 issue 做到合并

> **读者**：推进这个项目的 Leader——写 Frame、拆 task、写 Brief、派 Niuma、审、合并、报进度的人。Niuma 不读这份：它只拿每个 task 的 Brief 和 `.dev/common.md`。Hub 用户不读这份：产品内置 skill 是给他们的。

按 [PRD](../../../docs/project/prd.md) 第 9 部分：一个模块一个 issue，一个 issue 一个分支、一个 PR，直接做到最终目标。一个 task 一份 Brief、一个 worktree、在分支上小步提交；做不到独立回退，就说明拆得不够小。

做什么、先做什么在 PRD 9 和 Frame 里定。**这里写怎么做、怎么审**，其他文档只写一行链接过来。

## 1. 强度：审不审，看测试能不能判定

| 强度 | 用在 | 怎么审 |
|---|---|---|
| **最严** | 沟通、Runtime、项目管理；任何改到数据、投递、权限、恢复的 task | 一位独立复核人静态读改动、主动找反例（断一次、重复一次、换个没权限的人来一次）。信作者的运行结果，不重跑整套测试；有具体疑点才单独跑一条。限时 5 分钟左右 |
| **一般** | 页面框架、文档和知识、CoS、拆旧 | 作者自查 + 自动化检查；界面相关的合并前我把页面打开看一眼。不另派复核人 |
| **试跑** | 方法论、集成测试 | 看真 Agent 的完整记录，对照 PRD 8.9 逐条 |

- **只审测试判断不了的改动。** 机械改名、搬运、加测试、纯文档由编译器和自动化检查完全验证，不派复核人；Leader 也不重读 diff。
- 一般档改到「谁能改什么、谁能看到、两人同时改、删数据表」时，按最严的来。
- 拿不准就高一档。要改变已有权限、数据格式或消息重放保证，先写进「需要决定」，不要顺手改。

## 2. 一个 issue 怎么走

1. **开分支、写 Frame。** 从最新 `origin/restart` 开 `issue/<ID>-<slug>`，先开草稿 PR，Frame 写在最前面：怎样算完成、动哪块、拆成哪些 task、谁先谁后、用哪些自动用例或运行记录验收。
2. **拆 task。** 一个 task 一个交付，**时间目标 15–20 分钟**；估到超过 20 分钟就再拆。task 列在 PR 里。
3. **开 worktree。** `scripts/dev/task-new.sh <branch> [base]` 开 task worktree（base 默认 `origin/restart`，可用 `AG_TASK_BASE` 覆盖；自动铺 `.dev/`、拷 `.dev/common.md` 和 `.dev/brief.md`、按 `.nvmrc`/`packageManager` 校验 Node/pnpm、装依赖），合并后用 `scripts/dev/task-done.sh <branch> [integration]` 清掉（默认按 `origin/restart` 判断 merged，可用 `AG_INTEGRATION_BRANCH` 覆盖）。同区域连续的 task 复用同一个 worktree 和同一个 Niuma。
4. **写 Brief、派给 Niuma。** 一个 task 一份，按 Playbook 五段写：要什么、不碰什么、怎么做、验收、预算和交回。模板见 `scripts/dev/brief-template.md`。**「怎么做」必填**：从哪看起、映射或批量命令、先写测试还是直接改、注意事项。同一个文件同一时间只有一个人改。
5. **收 Handback。** 写清 DONE / ISSUES / BLOCKED、提交、每条验收的真实结果和耗时、没验证的。**20 分钟没提交先看提交到哪，再决定拆**；卡住 5 分钟就交回。
6. **审**：按第 1 节的强度。
7. **合并前**：代码有改动的，合并的人跑 `make check`；`make verify` 只在发布候选或整体验收前跑。完整 `make e2e` 属于集成测试（issue 10）的流程验收，不在每个模块 issue 里跑。
8. **合并、汇报**：rebase 最新分支后合并到 `restart`，报告合并 SHA、每个 task 的耗时和 tokens。**基础模块不送 Boss 验收**，只在进度里报一声。

## 3. 测试和证据

- 每个 task 跑自己改动的测试（改动的包、相关的几条 spec）。
- 先写会失败的测试，从 Frame 里「怎样算完成」写起。修 bug 从复现开始。拒绝的路径要证明没有写入，成功的路径要证明提交后才通知。
- 证据必须来自这个 SHA；改了代码旧证据就作废。跳过的测试不算通过；失败就写成失败。
- 机械改动（改名、批量替换）按 Brief 写的映射用批量命令做（如 `git grep -l … | xargs perl -pi -e …`），让编译和测试列出剩下的；只修替换弄坏的地方，不一个文件一个文件手改。
- 在真实界面或真实进程里走一遍，不只看测试通过。

## 4. 文档、验收和成本

- 文档随代码行为同步，**但在批次末尾统一改一次**，不要每个 task 都动；没做完的功能不写成已完成。
- 只有完整的结果（P0 或全部流程走通）才送 Boss 验收，用 [feature-acceptance](../feature-acceptance/SKILL.md)。
- 每个 task 记耗时和 tokens：实现 task 15–20 分钟、约 150k；复核 5 分钟内。超预算就拆细或改成脚本。
- 合并不等于发布；发布、动正式数据、放宽权限按 [release.md](../../../docs/engineering/release.md) 另行授权。

各项检查覆盖什么见 [ci.md](../../../docs/engineering/ci.md)。
