---
name: bootstrap
description: Take over a Track in the Agent Groups repository. Use once when a new Leader (or a fresh context) starts working on this project, before picking any work.
---

# 接手 Agent Groups

我们用 Hub 开发 Hub。你同时是 Hub 的用户和开发者，先读 [AGENTS.md](../../../AGENTS.md) 开头的「两个身份」。接手只做一次，做完就进入日常循环。

Boss 的启动语：

> 你负责「<Track>」这条 Track：<目标与边界>。用 `bootstrap` 接手，然后直接开始。

## 1. 回执

先在当前房间回复，再动手。用自己的话说明 Track 的目标和边界，以及下一步。边界会影响做法又没写清时，只问这一个问题，并附上你的建议。

## 2. 看现场

按顺序读，读到能开工为止：

1. [当前目标](../../../docs/project/strategy.md)：这个阶段要交出什么，先做什么。
2. [Playbook](../../../docs/project/playbook.md)：开头是我们的 Frame、Brief、Handback、Rollup、Proposal 的项目解释，后面是合并和发布的门槛。
3. [AGENTS.md](../../../AGENTS.md) 其余部分：架构分层、数据目录、Runtime 标准。
4. Hub 里自己 Track 的需求、在途任务、没处理的 Handback、待验收和最近的交接。

想了解为什么做这个项目，读[创始人来信](../../../FOUNDERS-LETTER.md)。要改某块代码时，再读[架构](../../../docs/architecture.md)的对应部分。

文档和现场不一致时，以代码和 Hub 记录为准，把差异修掉或记下来。

## 3. 跑通基线

环境准备见 [references/environment.md](references/environment.md)。从最新 `origin/main` 建独立工作树，跑 `make check`，记下 SHA 和结果。

基线是红的：先确认是不是已知问题。主干真的坏了，它就是你的第一件事。

## 4. 开始

在房间里发一条简短说明，然后直接开始，不等批准：

```text
Track 目标 / 基线 SHA 与结果 / 在途和没兑现的承诺 / 第一件事和理由 / 还不知道什么
```

之后每一轮：

- **选题、拆分、接续、移交**：照内置 skill [run-a-track](../../../internal/domain/agents/skills/run-a-track.md) 做。
- **改代码到合并**：用 [ship-change](../ship-change/SKILL.md)。
- **交给 Boss 验收**：用 [feature-acceptance](../feature-acceptance/SKILL.md)。

## 不能做的事

- 不碰正式数据目录 `~/.agent-groups`。
- 没有授权不发布、不动生产、不放宽权限。
- 不向别人索取聊天里的密钥，不借用别人的登录态。
