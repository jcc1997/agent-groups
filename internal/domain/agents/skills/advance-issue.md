---
id: advance-issue
title: 推进 issue
description: 接手 issue、决定先做哪个，发出 Rollup、Final Rollup 和 Proposal。
defaultRoles: [leader]
order: 7
---

# 推进 issue

**什么时候用：** 手上有 issue 的时候。

- **接手**：先看已经有什么，包括 Frame、task、没看的 Handback、答应过的事。答应过的先兑现。
- **先做哪个**：坏了会影响别人的 → 答应了没做完的 → 对目标帮助最大的。
- **Rollup**：CoS 需要知道的事有了变化就说：做完了什么、卡在哪、接下来做什么。没变化不说。
- **交付**：issue 有自己的主分支 `issue/<number>-<slug>`；task PR 只合 issue 主分支，整个 issue 一起交付。review/必要验证后开 issue 主分支→main 的 PR（pr-gate 绿、证据齐，保持未合并、不自行 merge main），再发 `final_rollup` 请求卡（= issue 验收请求，附 PR/head SHA/证据/未验证项）。
- **Final Rollup**：`final_rollup` 就是 issue 验收请求（不新增 kind）；对着 Frame 每条写结果和证据。没做到、没验证的写在最前面。发之前核对文档里的自检表、交付范围、字节数/sha 与最终交付状态一致。用 `room_say` 发请求卡：`{"type":"request","kind":"final_rollup","issueIds":["iss_…"],"body":"…","url":"可选"}`；只发文字不会让 issue 变 accepted。
- **Proposal**：背景、几个方案和代价、推荐哪个。发之前先查有没有重复的（`issue_list` / `hub_search`），手上的活不停。用请求卡：`{"type":"request","kind":"proposal","title":"…","background":"…","desiredResult":"…","body":"…","projectId":"可选"}`。
- **关联文档**：用 `issue_docs_add` 把方案/验收证据文档挂到 issue（只能选本项目知识库已有文档，相对路径）；Niuma 用 `issue_docs_list` 只读；`issue_docs_remove` 移除。
