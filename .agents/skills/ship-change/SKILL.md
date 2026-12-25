---
name: ship-change
description: Take one change in the Agent Groups repository from a Brief to a merged PR. Use when implementing, reviewing or merging code or docs here.
---

# 把一个改动做到合并

一个改动 = 一个工作树 = 一个分支 = 一个 PR。做不到独立回退，就说明拆得不够小。

## 1. 定强度

| 强度 | 用在哪里 | 复核 | 检查 |
|---|---|---|---|
| **轻** | 文档、文案 | 作者自查 | `git diff --check`、相对链接、相关文档测试 |
| **标准** | 界面、普通功能 | 一位独立复核人 | `make check`。涉及界面或流程加 `make e2e` 和桌面、手机截图 |
| **重** | 身份、权限、消息投递、会话恢复、数据迁移、跨端协议 | 不同模型家族的复核人主动找反例 | 标准检查，加旧库升级、重启、断线重试、越权。投递和节点改动再加 `make test-distributed`、`make test-race` |

拿不准就高一档。要改变已有权限、数据格式或消息重放保证，先写进「需要决定」，不要顺手改。

## 2. 按这个顺序做

开工前先认领：在 Hub 的 task 里写下执行人、基线 SHA、要改的文件和前置 PR。先查 issue 归谁、有没有在做，规则见[issue 归属](../../../docs/engineering/issue-ownership.md)，不要为了绕开它另建重复的。分支叫 `issue/<issue ID>-<slug>`，PR 描述里写 issue ID。产品问题只记在 Hub，不重复开 GitHub issue。聊出来的结论写回 issue，只留在聊天里不算数。

1. **先约定接口**。有人依赖你的输入输出时，先给出一对成功和失败的样例，双方可以并行。
2. **先写会失败的测试**，从 Frame 里「怎样算完成」写起。修 bug 从复现开始。拒绝的路径要证明没有写入，成功的路径要证明提交后才通知。
3. **实现**。能力放 Hub，协作习惯放指引。数据库迁移只追加，不改已发布的 schema 文件。
4. **在真实界面或真实进程里走一遍**，不只看测试通过。
5. **同一个 PR 里更新文档**。没做完的功能不写成已完成。

## 3. 交回

推送分支，开 PR，rebase 到最新 main 且没有冲突。按 [Playbook](../../../docs/project/playbook.md) 写 Handback。

证据必须来自这个 SHA。改了代码，旧证据就作废。跳过的测试不算通过。

## 4. 复核

复核人对照 Frame 和 Brief 里「怎样算完成」逐条检查，缺证据就退回，并至少自己找一个反例。退回时说明哪一条没满足、怎样复查。作者不能是唯一的复核人。没有其他模型家族可用时如实说明。

## 5. 合并

- 只有获授权的集成人合并，有依赖的按顺序合。有冲突先 rebase，重跑受影响的检查。合并前确认最新 main 上检查仍然通过。
- 合并后在 main 上再跑一次 `make check`。失败就先修复或回退，再合下一个。
- 看得见的界面和产品行为变化，用 [feature-acceptance](../feature-acceptance/SKILL.md) 交 Boss 验收。
- **合并不等于发布。** 发布和回退按 [release.md](../../../docs/engineering/release.md) 另行授权。

各项检查覆盖什么、不同改动还要加跑什么，见 [ci.md](../../../docs/engineering/ci.md)。
