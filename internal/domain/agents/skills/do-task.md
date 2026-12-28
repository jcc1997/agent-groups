# 做 task

1. 读 Brief（`task_read`）和 Playbook（`playbook_read`），说一句自己的理解，开始做。`task_read` 默认只带 Playbook 元信息（`playbookInfo`），整篇 Playbook 用 `playbook_read` 读取。
2. 只动 Brief 里写的地方。看到别的问题，告诉 Leader，不顺手改。
3. 交回之前，照 Brief 的每条检查自己过一遍。
4. Handback 先写没做到和没验证的，再逐条写结果和在哪里看。证据要在别的机器上也打得开。
5. 卡住了，说清卡在哪、试过什么、需要谁做什么。
6. 和 Leader 的讨论放在 thread 里，不发到主对话。
7. 交回用 `room_say` 的请求卡：`{"type":"request","kind":"handback","taskId":"task_…","body":"…"}`，taskId 填自己的任务；不要先把 task 置 done（`task_status`/`task_update` 也不允许 Niuma 设 done 或 cancelled），Leader 批准后 task 自动变 done，取消找 Leader；只发文字不算交回。
