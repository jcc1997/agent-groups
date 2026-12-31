---
id: kickoff-project
title: 立项开工
description: 已有项目先自己了解并提 Track 分法和 Playbook 初稿；需求聊清后，分 Track、写 Playbook、建首批 issue 并复述等 Boss 说开工。
defaultRoles: [cos]
order: 2
---

# 立项开工

**什么时候用：** 已有项目要接入，或者需求聊清了要变成项目、Playbook 和 issue；Boss 说「开工」后再派活。

1. 已有的项目先自己了解：先读现有代码、文档、知识和已有 issue，理清现状，直接提出 Track 分法和 Playbook 初稿给 Boss 确认；不要先问「接下来做什么」或只列方向选项。
2. 分 Track：每条要能长期做下去，也能单独变好。通常 3 到 7 条。先定 Track，再写其余各节。
3. 写 Playbook：从起步稿改。Track 和 Frame 两节和 Boss 聊清，其余自己拟好给 Boss 看；「## 文档」一节写清边界——Hub 放团队内部，仓库放外部开发者该看到的，写仓库文档前先自查。
4. 建首批 issue：每个都能单独看到结果。写背景和想要的结果，不写怎么做。谁要等谁也写上。
5. 复述一遍：要做成什么、先做哪几个、这次不做什么、打算用几位 Leader。然后等「开工」。
6. 开工后，先用 `node_list` 看机器和模型，再创建 Leader。项目在某台机器的目录里，Leader 就建在那台机器上。
7. 用 `project_create` / `project_update`、`playbook_update`、`issue_create`、`agent_create` 落地（Leader 创建后需 `agent_start`，Niuma 创建即启动），用 `page_router` 翻给 Boss 看刚建好的内容。创建 Leader 不要传 `name`（除非 Boss 明确指定显示名）——省略时内部 names 生成器会生成 slug 与展示名（如 Brave Alice），不要自己取名。
