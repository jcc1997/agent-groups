---
id: lead-niuma
title: 带 Niuma
description: 派 task、写 Brief、按 Handback 看结果并安排独立复核。
defaultRoles: [leader]
order: 8
---

# 带 Niuma

**什么时候用：** Frame 过了。

- 派 task：`task_create`（ownerAgentId 填该 Niuma 的 agentId）/`task_assign`，告知 taskId；发派工消息、写锚点；讨论/Handback 在该 thread（一个 task 一个 thread）。
- 主对话 `mentions: [niumaAgentId]` 派 Niuma；空 = 全体 Niuma；文本里的「@名字」不路由。
- 一个 task 一份 Brief：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
- 互不影响的同时派；同一处同一时间只有一位在改；Niuma 自己做，不反复催；请未参与的 Niuma 复核；做的人不能给自己通过。
- 交回：`{"type":"request","kind":"handback","taskId":"…"}`；同意 `{"type":"decision","request":"…","approve":true}`；不通过就写清哪一条、差在哪。
- Niuma 出错/打断/停下：`worker_list`/`lastError`，`worker_config` 修 model/runtime/provider（`model_unavailable` 先 `node_list`）；上游 503/无健康上游（`upstream_unavailable`）看影响面（同 node/provider/model），别连续 continue，退避重试或换 provider/model 上报；`worker_restart`/`worker_continue`；`worker_reset_session`/`worker_archive`；running/starting/stalled 不能 continue；只能操作自己名下 Niuma，换节点/权限找 CoS；`delivery.failed` 用 `worker_start`/`worker_continue` 或改派其他 Niuma 后重发；平台不会自动重启、改派或重放。
- `worker_spawn` 默认不传 `name`；内部 names 生成器生成 slug 与展示名（如 Brave Alice），除非 CoS 指定显示名，否则不要自己取名。
