# 运行记录规范（可审查的 raw 数据）

- 状态：生效 · 2026-11-25
- 目的：每一次真实多 agent 运行都要留下**可审查的原始数据**与一份**按时间平铺的行动记录**，事后能回答「谁在什么时间、读了什么、调了什么工具、说了什么、结果是什么」。
- 原则：只做搬运与排版，不做总结；不记录模型思考过程；原始数据一律保留，缺失就明确标注缺失，不推测。

## 1. 产物

每次运行产出两类东西：

```
runs/<runId>/
├── transcript.txt          # 唯一人工阅读入口：严格按时间顺序的平铺记录
├── raw/                    # 可审查的原始数据（逐字节/逐行）
│   ├── events-by-time.jsonl    # 合并后的原始事件流 {source, ts, raw}
│   ├── hub-trace.jsonl         # hub 侧轨迹
│   ├── agents/<name>-session-*.jsonl   # 模型对话原文（已解压）
│   ├── agents/<name>-plugin.jsonl      # 插件日志
│   ├── agents/<name>-host.log / AGENTS.md / config.json
│   ├── db/*.json               # 每张表快照（脱敏）
│   ├── git/<project>/*         # git log/branches/worktrees/diff 原始输出
│   ├── docker/*                # docker ps/images 快照（可用时）
│   ├── hub-console.log
│   └── MANIFEST.txt
├── report.md               # 可选的摘要报告（给人快速看；审查以 transcript.txt + raw/ 为准）
├── trace.jsonl / db-tables/ / agents/ / projects/ / knowledge/   # capture 原始层
└── run.json / capture.json
```

## 2. 数据源（必须收集）

| 来源 | 内容 | 采集点 |
|---|---|---|
| hub trace | http 请求（含写请求 body）、agent 帧进出、工具调用/结果、投递/投递结果、agent 状态、全局 seq | `platform/trace.ts` 写入 `<AG_HOME>/trace.jsonl` |
| DSH 会话 | 每个 agent 的完整会话 JSONL（system/user/assistant/tool/turn/job/todo 记录） | capture 从 `<agentDir>/dsh-home/sessions/**/*.zstd` 解压 |
| 插件日志 | 启动、hello/ready、deliver、工具收发 | `<agentDir>/plugin.jsonl` |
| Host 日志 | 进程输出、错误 | `<agentDir>/host.log` |
| 数据库 | 每张表 JSON 数组（hubToken 等脱敏） | `<AG_HOME>/hub.db` |
| git | log/branches/worktrees/tree/diff/status | `<AG_HOME>/workspaces/<projectId>/` |
| 知识库 | memory/notes/maps 文件 | `<AG_HOME>/knowledge/<projectId>/` |
| docker | 容器、镜像快照（可用时） | 运行时 |
| 控制台 | hub stdout/stderr | `logs/hub.console.log` |

## 3. transcript.txt 规则

- **严格时间顺序**，所有 agent 与 hub 事件混在同一条时间线上；不按 agent 分节，不做「启动介绍」。
- **只记录行动与内容**：
  - boss/房间消息：全文；
  - 投递：信封全文；
  - 工具调用：`调了什么 + 干什么`（如 `container_exec` 后跟命令），不贴参数 JSON；
  - 工具结果：成功/失败/退出码/测试统计，不贴返回 JSON；
  - 状态事件：需求/任务/验收/agent/worktree/镜像/容器/知识库/ git 提交；
  - **不记录模型思考（reasoning）与步骤边界**。
- 格式：平铺纯文本，无标题、无引用块、无代码围栏；每行以 `HH:MM:SS` 开头（内容行跟随上一事件）。
- 超长内容截断并标注「原文 N 字」；不伪造、不补写。

## 4. 操作流程

```bash
# 1) 跑一次「保留现场」的真实运行（脚本内会固定/打印 AG_HOME）
bash scripts/run-node.sh scripts/record-run.mjs --run-id <id> ...

# 2) capture：从 AG_HOME 收拢原始数据
bash scripts/run-node.sh scripts/capture-run.mjs --home <AG_HOME> --run-id <id>

# 3) 整理 raw/ + 合并事件流
bash scripts/run-node.sh scripts/export-raw-run.mjs runs/<id>

# 4) 渲染平铺记录（可审查入口）
bash scripts/run-node.sh scripts/render-raw-transcript.mjs runs/<id>

# 5) 可选：渲染摘要报告
bash scripts/run-node.sh scripts/render-run.mjs runs/<id>
```

一条命令收尾（capture + raw + transcript）：

```bash
bash scripts/run-node.sh scripts/finalize-run.mjs --home <AG_HOME> --run-id <id>
```

## 5. 修改约定

1. 新增会影响过程的状态变化时，在 hub/module 里补 trace 点，并在本文件登记；不要只靠事后推断。
   已有语义事件包括：`delivery.lock` / `delivery.unlock`（对话流锁，含房间、原因、解锁角色）；`curator.run` / `curator.apply` / `curator.error`（记忆维护任务）。
2. 新增数据表/文件时，capture 自动收录；新目录要更新 capture 与 export。
3. transcript 渲染器只消费 capture 产物；新增事件类型时在 `render-raw-transcript.mjs` 增加映射，不要改历史数据。
4. 敏感信息（token/密钥/凭据）必须在 trace 与 capture 层脱敏；transcript 不再二次脱敏。
5. 每次正式运行结束必须产出 `transcript.txt`；缺 transcript 的运行不算完成记录。
