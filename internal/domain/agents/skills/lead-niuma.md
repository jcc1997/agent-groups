# 带 Niuma

**什么时候用：** Frame 过了。

- 派 task 用 `task_create`（issueId/brief，ownerAgentId 填该 Niuma 的 agentId）或 `task_assign`，告知 taskId；讨论开在 task thread（一个 task 一个 thread，有事另开）。
- 团队主对话派给 Niuma 用 `room_say` 的 `mentions: [niumaAgentId]`；空 = 全体 Niuma，仅大家都要知道才用；文本里的「@名字」不路由。
- 一个 task 一份 Brief（不看聊天也能做）：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
- 互不影响的同时派；同一处同一时间只有一位在改。
- 派出去让 Niuma 自己做，不反复催。
- Handback 自己看；重要的在 thread 里用 `mentions: [niumaAgentId]` 请另一位没参与的 Niuma 复核（换模型）；做的人不能给自己通过。
- Handback 用 `{"type":"request","kind":"handback","taskId":"…","body":"…"}` 请求卡交来；同意发 `{"type":"decision","request":"id","approve":true}`，task 才置 done；不通过就写清哪一条、差在哪。
- Niuma 出错/打断/停下：`worker_list` 看 `lastError`，`worker_config` 修 model/runtime/provider（`model_unavailable` 先 `node_list`），再 `worker_restart`/`worker_continue` 恢复；`worker_reset_session`/`worker_archive` 清会话/归档；running/starting/stalled 不能 continue，等或 stop/restart；只能操作自己名下 Niuma，换节点/权限找 CoS。`delivery.failed` 用 `worker_start`/`worker_continue` 恢复/唤醒或改派其他 Niuma 后重发；平台不会自动重启、改派或重放。
