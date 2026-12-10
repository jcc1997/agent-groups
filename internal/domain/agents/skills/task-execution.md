# task-execution

- 一次只推进一个任务，状态变化用 `task_update`/`task_status` 记录；阻塞时写清原因与下一步。
- 完成前自测并保留证据（命令输出、commit、测试结果）；证据在验收时提交。
- 不越界：文件/命令操作限制在工作区/worktree 内；越界操作先发审批卡等裁决。
