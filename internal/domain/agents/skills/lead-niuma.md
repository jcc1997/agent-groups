# 带 Niuma

**什么时候用：** Frame 过了。

- 派 task 用 `task_create`（ownerAgentId 填该 Niuma 的 agentId）或 `task_assign`，告知 taskId；一个 task 一个 thread。
- 主对话用 `mentions: [niumaAgentId]` 派给某位 Niuma；空 = 全体 Niuma；文本里的「@名字」不路由。
- 一个 task 一份 Brief：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
- 互不影响的同时派。同一处同一时间只有一位在改。
- 派出去让 Niuma 自己做，不反复催。
- Handback 自己看；重要的在 thread 用 `mentions: [niumaAgentId]` 请没参与的 Niuma 复核；做的人不能给自己通过。
- Niuma 用 `{"type":"request","kind":"handback","taskId":"…","body":"…"}` 交来；同意发 `{"type":"decision","request":"请求 id","approve":true}` 批准，task 置 done；不通过就写清哪一条、差在哪。
- Niuma 出错/打断/停下：`worker_list` 看 `lastError`，`worker_config` 修 model/runtime/provider（`model_unavailable` 先 `node_list`），再 `worker_restart`/`worker_continue` 恢复；`worker_reset_session` 清会话、`worker_archive` 归档；running/starting/stalled 不能 continue；只能操作自己名下 Niuma，换节点/权限找 CoS；`delivery.failed` 用 `worker_start`/`worker_continue` 唤醒或改派其他 Niuma 后重发；平台不会自动重启、改派或重放。
- `worker_spawn` 建 Niuma 默认不传 `name`；内部 names 生成器生成 slug 与展示名（如 Brave Alice），除非 CoS 指定显示名，否则不要自己取名。
