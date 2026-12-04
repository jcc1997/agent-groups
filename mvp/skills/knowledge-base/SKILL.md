---
name: knowledge-base
description: Use when you need to record or retrieve this project's long-lived knowledge — decisions, constraints, facts, preferences, pitfalls — or when a requirement starts, a meeting ends, or you learn something future work will need. Covers when to capture a memory, when to write a knowledge page, how to keep MEMORY.md current, and how to search before asking.
---

# 项目知识库怎么用

知识库是这个项目的长期记忆。你的目标不是「多记」，而是让下一个接手的人（包括你自己下次）少问一遍。

## 先读再写

认领或接手需求时，平台会把注入包给你（`kb_context` 的返回值）：MEMORY.md、进行中需求、当前需求的目标与验收口径、最近记忆、未决问题。**先读它再动手。**

干活途中有疑问，先搜，别急着问人：

1. `mem_search({ query, scope })` —— 搜记忆和知识页
2. `mem_open({ id })` —— 打开命中的那一条看全文
3. `mem_links({ id })` —— 看它和谁有关
4. 搜不到、也没有相关页面，再去问 boss 或同事

## 什么记成什么

| 你手上的东西 | 放哪 | 工具 |
|---|---|---|
| 一句能站得住的结论：定了什么、发现了什么、boss 要求什么 | 记忆 | `memory_capture` |
| 一个值得展开、以后会被反复引用的主题 | 知识页 | `note_write` |
| 还没想清楚的碎片、待查线索 | 收件箱 | 先记一条 `question` 记忆，整理时再提升 |
| 某类主题的入口清单 | 地图 | `mem_map` |
| 一场会的记录 | 需求目录 | 平台会议记录工具（不是知识库工具） |

记忆和知识页的区别：**记忆是一句话，知识页是一页纸。** 一句话能说清的，不要写成页；超过两行还说不清的，不要塞进记忆。

## 什么时候写

写完就走的三个时机：

1. **一场完整的谈话或会议结束之后**——定了什么、为什么。
2. **你做了一个会影响后续的判断**——口径、边界、取舍。
3. **踩了一个以后可能还会踩的坑**——现象、原因、绕法。

不要每条消息都记。重复的、临时的、从代码和 git 里一眼能看出来的，不记。

## 一条记忆怎么写

```
memory_capture({
  text: "跨零点批次按支付时间归属，不按记账时间",
  kind: "decision",
  scope: "req-17",
  refs: ["mtg-20261120-评审会"]
})
```

规则：

- **一句话**，不超过两行；写「是什么」，不写过程。
- `kind` 选准：`decision`（定的）、`fact`（发现的）、`constraint`（不能违反的）、`preference`（boss 偏好）、`question`（没定）、`handoff`（交接事项）。
- `scope` 用项目、需求 id 或任务；不确定就放项目。
- 有来源就填 `refs`；没有来源的结论，自己先确认再记。
- **纠错不要改旧条**：新记一条，填 `supersedes: 旧id`，旧条自动作废但保留可查。

## 知识页怎么写

只在两个条件同时满足时写页：主题会被反复引用，且一页纸能讲清。

```
note_write({
  title: "跨零点批次怎么切",
  type: "decision",
  scope: "req-17",
  summary: "回答跨零点交易算哪一天批次，以及为什么按支付时间切",
  body: "## 结论\n...\n## 理由 / 反例\n...\n## 关联\n..."
})
```

- 第一段就是结论，不要铺垫。
- 建议写理由和至少一个反例/边界；只写结论的页没有价值。
- 修订用 `note_edit` 按节改，不要新建重复页。

## MEMORY.md 怎么维护

用 `kb_index_write` 更新 MEMORY.md。它是常驻索引，不超过 120 行。只在三种情况更新：

1. 项目级硬约束变了；
2. 需求开始或关闭；
3. 定下了以后会反复用到的结论（追加一行，带记忆 id）。

不要把记忆全文粘进去——它是目录，不是仓库。

## 记忆升页与整理

- 同一条记忆被引用两次以上，或者围绕一个主题攒了多条，用 `memory_promote` 提升为知识页。
- 需求关闭时、或记忆超过 200 条时，跑一次 `kb_tidy`（默认 dryRun，先看计划再执行）：清理收件箱、合并重复、更新地图、检查悬空链接。
- 矛盾不要自己判：写一条 `question` 进未决问题，见 boss 时确认；涉及口径和边界的直接走知会。

## 反模式

- ❌ 把聊天原文整段粘进知识库。
- ❌ 同一条结论每周记一遍。
- ❌ 改了旧记忆的正文，而不是用 `supersedes`。
- ❌ 把「从代码里一眼能看到」的东西当知识记。
- ❌ 搜都不搜就问人。
- ❌ 知识页只写结论、不写理由和反例。
- ❌ 在 MEMORY.md 里堆全文。

## 好例子 / 坏例子

好：

```
text: "金额比较统一用分，不用元和浮点"
kind: "constraint"
scope: "project"
```

坏：

```
text: "今天开会讨论了很久，大家觉得金额用分比较好，因为浮点数有问题，之前也有过类似的坑，所以以后都这样"
```

坏在哪：过程、语气词、重复解释；一句话被写成了日记。
