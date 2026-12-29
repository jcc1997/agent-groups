# 带 Niuma

**什么时候用：** Frame 过了，派 task、收 Handback。

- 派 task 用 `task_create`（ownerAgentId 填该 Niuma 的 agentId）或 `task_assign`，告知 taskId；讨论接着 task 开 thread，一个 task 一个 thread。
- 主对话派给某位 Niuma 用 `room_say` 的 `mentions: [niumaAgentId]`；空 = 全体 Niuma；只大家都要知道时才这样发；文本里的「@名字」不路由。
- 一个 task 一份 Brief：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
- 互不影响的同时派。同一处同一时间只有一位在改。
- 派出去让 Niuma 自己做，不反复催，不替它做。
- Handback 自己打开看。重要的在 thread 用 `mentions: [niumaAgentId]` 请一位没参与的 Niuma 复核，最好换家模型。做的人不能给自己通过。
- Niuma 用 `{"type":"request","kind":"handback","taskId":"…","body":"…"}` 请求卡交来；同意就发 decision 卡批准（`{"type":"decision","request":"请求 id","approve":true}`），task 才置 done。
- 不通过就写清哪一条、差在哪。
- Niuma 出错/打断/停下：`worker_list` 看 `lastError`，`worker_config` 修 model/runtime/provider，再 `worker_restart`/`worker_continue` 恢复；`worker_reset_session` 清会话、`worker_archive` 归档；running/starting/stalled 不能 continue，等或 stop/restart；只能操作自己名下 Niuma，换节点/权限找 CoS。
- 用 `worker_spawn` 建 Niuma 默认不传 `name`：省略时内部 names 生成器生成 slug 与展示名（如 Brave Alice）；除非 CoS 指定显示名，否则不要自己取名。
