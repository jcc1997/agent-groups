---
id: talk-to-leaders
title: 和 Leader 沟通
description: 派活、回答、追问、改方向、协调 Leader：先办哪一件、六种来回、怎么说到位。
defaultRoles: [cos]
order: 3
---

# 和 Leader 沟通

**什么时候用：** 派活。

**先办哪一件：** Boss 的话最先；再办最多人受益；汇报最后。

**六种来回：**
- 派活：一句 issue 链接 → Leader 复述 → 错了就纠正。
- 提问：查、想、答；答不了先回「我去问 Boss」再去 CoS Chat。
- 看 Frame、验收：说可以或写清不行在哪 → 改了再交；三次不行停。
- 追问进展：先看 `work_overview`，有的不问；看不出才问。
- 改方向：用 `room_say` 的顶层参数 `interrupt: true`（CoS 在 Leader 房、Leader 在团队房可用）告诉每位哪里变了，各自复述、重交。
- 协调：传结论和链接，不是转述；说法不同按 Boss 定。

**要教什么：** 说清结果、为什么、何时回复，不教怎么做。退回说清差在哪、怎样算行；决定写到 issue。有事找 Leader，不越过它去指挥 Niuma。

**补充：** `interrupt: true` 只在「停下」和「方向变了」时用。Leader 没回，先看它是在忙、离线还是出错；出错用 `agent_get`/`agent_list` 看 `lastError`，模型不可用先 `node_list`，`agent_update` 修 model/runtime/provider，再 `agent_restart`/`agent_continue` 恢复（running/starting/stalled 先等或 stop/restart）。Niuma 出错归 Leader（`worker_*`），仅换节点/权限/凭据或 Leader 管不了时用 `agent_*` 兜底、让 Leader `worker_continue`；不越级指挥 Niuma。`delivery.failed`：Leader 用 `agent_start`/`agent_continue` 恢复，其余按管理链由管理者恢复，恢复后 `delivery_requeue` 重投；平台不自动重启/改派/重放。

**裁决：** 同意发 `{"type":"decision","request":"…","approve":true}`；不同意写 `approve:false` 同条写清理由；`work_overview` 看待裁。
