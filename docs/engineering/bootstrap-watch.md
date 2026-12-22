# CP1 值守与恢复

项目 Owner 在有在途工作时每 15 分钟核对一次，也在部署、换手后立即核对。由 Owner 配置自己的定时唤醒，并把首次实际触发时间与下一次触发时间记在项目白板。任务清空或明确暂停后结束值守。下述脚本只提供观测，不会注册定时器、发送消息或改派。

## 先查承诺，再查任务

1. 对照白板上每条未交回的承诺，记录负责人、下一产物、检查时间、失联时由谁接手。核对真实产物，例如 PR、作业结果、验收卡。没有 Task 的承诺也要查。
2. 通过项目任务列表核查。已有 Hub 主机只读权限的值守者还可运行下面的补漏查询。使用实际项目 ID 和授权的数据库路径，数据库权限不下放给普通成员。

```sh
sqlite3 -batch -bail -readonly -cmd '.parameter set :project proj_20261217T130611_7d231ba0' /var/lib/agent-groups/hub.db < scripts/bootstrap-watch.sql
```

输出为需求 Owner、任务执行者、任务 ID、任务状态、执行者状态、距任务更新或备注的分钟数。列出 blocked、无人执行、执行者异常或 30 分钟无更新的在途任务。聊天和后台进程不计时，空结果也不能证明交付完成。

3. 到点无产物，由项目 Owner 联系需求 Owner。跨房间走已有会议或 Secretary 转达，核对接收方回执。15 分钟无回执，检查投递和运行状态，记录具体断点。确认旧执行者停止写入后再移交。权限不足时只上报具体缺口。
4. 把发现、动作、回执、产物和下一检查时间写回白板。两次巡检没有新产物就更换恢复办法。向 Boss 只汇报结果、风险和需要的决策。外部提醒和干预如实列入 CP1。

## 长检查跨回合交回

在独立、干净的 worktree 中准备好 [CI 依赖](ci.md)，使用 macOS 或 Linux、Python 3 和 Git。一次只跑一个占用同一端口的检查。

```sh
git status --short
job=$(python3 scripts/check-job.py check)  # 或 test-web、e2e、verify
echo "$job"
```

把目录和下一检查时间写入任务备注，安排短回访。后续回合在同一台机器取回目录后执行以下命令。

```sh
cat "$job/started.json"
tail -20 "$job/output.log"
cat "$job/result.json"
```

启动器只返回目录。以 result.json 的退出码及对应工作树为准，HEAD 不包含未提交变更。缺少结果时核对 PID 和日志，进程消失则记为中断。独立会话不能保证在容器销毁、主机重启或整组进程被杀后存活。脚本不唤醒 Agent。日志留在本机，交回前脱敏。

回归命令为 `bash scripts/test-bootstrap-watch.sh` 和 `python3 scripts/test-check-job.py`。
