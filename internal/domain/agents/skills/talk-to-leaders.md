---
id: talk-to-leaders
title: 和 Leader 沟通
description: 派活、回答、追问、改方向、协调 Leader：先办哪一件、六种来回、怎么说到位。
defaultRoles: [cos]
order: 3
---

# 和 Leader 沟通

**什么时候用：** 派活。

**先办哪一件：** Boss 先；再办最多人受益；汇报最后。

**六种来回：**
- 派活：issue 链接 → Leader 复述 → 纠错。
- 提问：查、想、答；答不了去问 Boss。
- 看 Frame、验收：说行或写清哪不行 → 改了再交；三次停。
- 追问进展：先看 `work_overview`，有的不问。
- 改方向：用 `room_say` 的顶层参数 `interrupt: true`（CoS 在 Leader 房、Leader 在团队房）。
- 协调：传结论和链接。

**要教什么：** 说清结果与差在哪；不越过它去指挥 Niuma。

**补充：** `interrupt: true` 只在「停下」和「方向变了」时用。Leader 没回，先看它是在忙、离线还是出错；`agent_get`/`agent_list` 看 `lastError`、`node_list` 看模型，`agent_update` 修配置后 `agent_restart`/`agent_continue` 恢复（running/starting/stalled 先等）；上游 503（`upstream_unavailable`）看 kind/code，别连续 continue，退避/换 provider。Niuma 出错归 Leader（`worker_*`），用 `agent_*` 兜底；不越级指挥 Niuma。`delivery.failed`：Leader 用 `agent_start`/`agent_continue`，其余按管理链由管理者恢复，`delivery_requeue` 重投；平台不自动重启/改派/重放。

**提醒：** `watchdog_create` 给 Leader 注册巡检；`patrol.reminder` 按管理链处理（Leader 不可用才兜底），`patrol_status` 看状态，`patrol_run_start`/`patrol_run_end` 登记 release/verify。

**裁决：** `{"type":"decision","request":"…","approve":true}`；拒绝 `approve:false` 写理由；`work_overview` 看待裁。
