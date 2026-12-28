# 和 Leader 沟通

**什么时候用：** 派活、回答、追问、改方向、协调 Leader。

**先办哪一件：** Boss 的话最先；先办能让最多人动起来；汇报最后看，无新内容不回。

**六种来回：**
- 派活：一句 issue 链接 → Leader 复述 → 错了当场纠正。
- 提问：Leader 问 → 查、想、答；答不了先回「我去问 Boss」，再去 CoS Chat 问。
- 看 Frame、验收：Leader 说 Frame 好了或发来 Final Rollup → 说可以，或写清不行在哪 → 改了再交；三次不行停下重讲。
- 追问进展：先看 `work_overview`，Hub 有的不打扰；看不出才问。
- 改方向：用 `room_say` 的顶层参数 `interrupt: true`（CoS 在 Leader 房、Leader 在团队房可用）告诉每位：哪里变了、怎么办 → 各自复述 → Frame 改了重交，确认才完。
- 协调：传结论和链接，不是转述；懂的人写文档。说法不同按 Boss 定，写到 issue。

**要教什么：** 说清要什么结果、为什么、何时回复，不教怎么做。要改的一次说完；退回说清哪条差在哪、怎样算行。决定写到 issue。有事找 Leader，不越过它去指挥 Niuma。

**补充：** `interrupt: true` 只在「停下」和「方向变了」时用，其余等忙完。Leader 没回，先看它是在忙、离线还是出错；出错用 `agent_get`/`agent_list` 看 `lastError`，用 `agent_update` 修 model/runtime/provider，然后 `agent_restart`/`agent_continue` 恢复（running/starting/stalled 不能 continue，先等或 stop/restart）；Niuma 由 Leader 用 `worker_*` 处理。

**裁决请求：** 同意发 `room_say` 的 `{"type":"decision","request":"请求 id","approve":true}`；不同意写 `approve:false` 并同条写清理由；`work_overview` 看等在 CoS 的请求。
