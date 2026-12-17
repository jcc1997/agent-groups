# D5 可观测、安全与打包


> **v1.2 范围修正（CR-002，2026-12-15）**：容器 / 镜像 / exec 能力已移出 v1，转入 [Stage Extra](../stage-extra/README.md)。本文件中所有 container/image 相关工具、async 契约、错误码、配置、权限均不再属于 v1 合同，仅保留为历史设计记录。

> **CR-003 增量（2026-12-15；2026-12-16 验收通过）**：见 §14——secretary 自己的 token/身份、`actor=secretary`+`delegatedBy=boss` 审计、消息 authorKind=secretary、site/强制召回/会议/知识写入审计、无额外权限硬闸门、无新进程/打包变化。§1–§13 为 CR-003 前 as-built 历史。


- 版本：v0.3（CR-003 增量 2026-12-15；2026-12-16 验收通过；正文 v0.2 已通过 2026-12-09）
- 日期：2026-12-07
- 输入：D1–D4；ADR-0005（本地 OTel、无云遥测）、ADR-0006（不做桌面壳）、ADR-0007（单二进制 + 安装脚本）、ADR-0008（token-only）
- 范围：排障用的 trace/日志/turn 记录、少量计数、排障入口；安全必选项；打包/安装/升级/回滚的最简形态
- 不在本篇：前端页面结构（D6）、CI 流水线（D6）、性能分析与容量规划
- v0.2 修订（boss）：**排障优先，不做性能采集/指标分析平台**——砍掉采样配置、OTLP/collector 导出、消息正文采集、完整指标清单与看板；只保留 trace + 结构化日志 + turn 记录 + 少量计数。

## 1. 目标

- **解决的问题**：一条消息为什么没回/回错房间、runtime 为什么挂、自动 git/迁移为什么失败、工具为什么失败——能定位到具体 agent / 回合 / 工具调用。
- **不做**：性能分析、分位/趋势指标、容量规划、告警、指标面板、远程遥测。
- 本地、零上传、默认开销低（日志 + 少量 JSONL 写盘）。

## 2. 排障要回答什么 → 需要哪些信号

| 问题 | 需要的信号 |
|---|---|
| boss 发消息后 agent 没回 | turn 记录 + delivery 记录 + hub/adapter 日志（按 `trace_id` 串起来） |
| 回错房间 / 内容不对 | 消息审计 + `tool.call` 记录（`room_say` 参数与结果） |
| runtime 挂了 / 卡住 | adapter / DSH 日志 + agent 状态事件 + 重启计数 |
| 自动 git / 迁移失败 | autogit 日志 + `meta` 版本 + 最近 commit 状态 |
| 工具调用失败 | `tool.call` span/日志（tool 名、错误码、耗时） |

结论：**只需要 trace_id 串联的日志 + 回合记录 + 少量计数**；不做性能指标采集。

## 3. Trace（轻量 OTel）

- hub 内嵌 OTel Go SDK，**本地文件 exporter**（`obs/traces.jsonl`）；不接 collector、不推远程；OTLP 导出留作以后（v1 不做）。
- 只保留排障必需的 span：`http.request`、`agent.turn`、`tool.call`、`runtime.send`、`delivery.flush`、`autogit.commit`；
- span 属性精简：`agent.id`、`runtime`、`room.id`、`tool.name`、`status`、`error.code`、`duration`；
- 传播：hub→adapter 帧带 `traceparent`；runtime→MCP 尽量带 `traceparent`，带不了就用 `agent.id` + 当前 turn 兜底关联，并标 `trace.degraded=true`；
- 采样固定全采（本地量小），不暴露配置项。

## 4. 日志与 turn 记录

**结构化日志**（JSON lines）：

- 文件：`logs/hub.log`、`logs/adapter-<agentId>.log`、`logs/dsh-<agentId>.log`；
- 固定字段：`ts` / `level` / `component` / `agent_id` / `trace_id` / `span_id` / `event` / `msg` / `error.code`；
- 脱敏：token、`*_API_KEY`、`Authorization`、请求头原文一律不写；**不记消息正文**；
- 用途：排障时按 `trace_id` 或 `agent_id` grep。

**turn 记录**（`logs/turns/<agentId>/<date>.jsonl`，一行一次投递批次/回合）：

- delivery：`deliveryId`、`mode`（steer/followup）、批次消息摘要（room/seq/kind，**不记正文**）；
- turn：开始/结束时间、outcome（completed/failed/cancelled/no_reply）、duration；
- tool calls：tool 名、参数摘要、结果状态、错误码；
- session 引用（runtime session/thread id），便于回放。

**轮转与保留**（固定策略，不做复杂管理）：单文件 20MB × 5 份；保留 7 天；目录总上限 500MB；目录 0700、文件 0600；不进数据目录 git。

## 5. 少量 metrics（够排障即可）

| 指标 | 类型 | 用途 |
|---|---|---|
| `hub_agents{status}` | gauge | 是不是全挂了 |
| `hub_delivery_queue_depth` | gauge | 投递是不是堵了 |
| `hub_errors_total{component,code}` | counter | 最近错误类型/频率 |
| `hub_runtime_restarts_total{runtime}` | counter | runtime 是否频繁重启 |
| `hub_sse_connections` | gauge | 前端连接是否正常 |

- 导出到 `obs/metrics.jsonl`（周期写）；**不暴露 `/metrics` HTTP 端点**；
- 不做 histogram/分位/趋势/告警——这些是性能分析，不属于 v1 目标。

## 6. 排障入口（不做面板）

- `GET /api/v1/health`：存活探针（ADR-0005，仅 liveness）；
- `GET /api/v1/meta`：版本、DB schema、数据目录、runtime 检测状态、日志与 turn 记录路径；
- 设置页只展示：runtime 检测结果、自动 git 最近提交/失败、日志目录路径；
- 不做指标看板/查询 UI；排障按固定路径走：

```
1) 找到出问题的 agent / 房间的最近 turn 记录 → 拿 trace_id
2) 按 trace_id grep logs/hub.log、logs/adapter-*.log
3) 看 tool.call / delivery 失败码与时间线
```

## 7. 配置（只留必要几项）

| 配置 | 默认 | 说明 |
|---|---|---|
| `obs.enabled` | true | 总开关 |
| `obs.logLevel` | info | debug 仅排障时临时开 |
| `obs.retentionDays` | 7 | 日志/记录保留 |
| `obs.maxTotalMB` | 500 | 总上限 |

固定、不暴露的东西：采样率（全采）、导出方式（本地文件）、消息正文（不采集）、`/metrics`（不提供）。

## 8. 安全（保持必要项，不做复杂威胁建模）

| 项 | 做法 |
|---|---|
| token | boss token / agent token 随机生成，DB 只存哈希；boss 可轮换，旧 token 立即失效 |
| 网络 | 默认只监听 `127.0.0.1`；校验 Origin/Host；CORS 关闭；SSE 用 `fetch` + Authorization header（不用 EventSource 把 token 放 URL） |
| 文件权限 | 数据目录 0700；`config.toml` / DB / 日志 0600；每 agent 独立 runtime home |
| runtime 权限 | Codex `workspace-write`、Claude 默认 mode（不用 bypass）、DSH 默认非 danger-full-access、Pi gate Stage 4 评估 |
| 越权/注入 | 工具 allowlist + 角色限制 + 审计；平台不是 agent 执行沙箱（危险动作在 runtime 内，边界是工作区+runtime 权限，D3 §2.5） |
| 供应链 | 4 种 runtime 版本 pin；DSH 插件 bundle 随二进制分发；不做自动更新 |
| 日志隐私 | 不记消息正文/token/密钥；排障只靠 id、状态、错误码 |

## 9. 打包、安装与升级（最小形态）

- **产物**：单二进制（macOS/Linux × amd64/arm64）；`web/` 前端构建产物与 DSH 插件 bundle 都 `go:embed` 进二进制；附 `checksums.txt` + `install.sh`；
- **安装**：`install.sh` 下载对应平台二进制 → 校验 checksum → 放 PATH → 提示启动；不要求预装 Node/Python/DB；
- **首次启动**：建数据目录 0700 → 生成 boss token → DB 初始化/迁移 → 检测 4 种 runtime → 解压 DSH 插件 → 打印带一次性 token 的访问 URL；
- **升级**：不自动更新；替换二进制 + 启动时迁移（append-only、事务；D4）；回滚 = 旧二进制 + 文件型数据 `git checkout` + DB 本地 `.bak`（临时快照，不是备份功能）；
- **发布前 checklist（不阻塞设计）**：macOS 签名/公证、分发渠道（建议 GitHub Releases）、Linux 校验；卸载不删数据，文档写明数据目录位置。

## 10. 风险 / 评审记录

1. **trace 断链**：部分 runtime 的 MCP client 不带 `traceparent`，用 agent+turn 兜底，不追求完整链路；
2. **turn 记录体积**：高频回合/大团队需要按天分文件 + 7 天清理，Stage 4 压测；
3. **只做排障、不做性能指标**：性能问题只能靠日志时间线推断——接受；
4. **日志脱敏**：脱敏规则要覆盖 token/密钥/请求头，Stage 4 用真实流量检查；
5. **安全依赖部署**：默认只监听 127.0.0.1；用户自行反代公网时需 HTTPS + 加固，文档写清风险。

## 11. ADR → D5 映射

| 来源 | D5 落点 |
|---|---|
| ADR-0005 本地 OTel / 无云遥测 | §3 trace、§4 日志、§5 少量 metrics、§6 排障入口 |
| ADR-0006 不做桌面壳 | §9 前端 embed 进二进制、浏览器访问 |
| ADR-0007 单二进制 + 安装脚本 | §9 打包/安装/升级/回滚/发布 checklist |
| ADR-0008 token-only | §8 token/网络/权限 |
| D1/D2 观测与 trace 传播 | §3 传播、§4 日志字段 |
| D4 存储/迁移 | §9 升级与 `.bak`、§4 日志目录 |


## 12. As-built 增补（Stage 4 整改，2026-12-10）

> 实际实现与本文设计的差异/细化；执行契约见 `docs/stage4/remediation/obs-shape.md`。

### 12.1 Trace（§3）

- 使用 `go.opentelemetry.io/otel` + `otel/sdk/trace`（无 OTLP/网络 exporter，仅 2 个直接依赖）；AlwaysSample；
- 导出器自实现 JSONL → `<data>/obs/traces.jsonl`（一行一个 span：trace_id/span_id/parent_span_id/name/start/end/attributes/status），0600，shutdown flush；
- spans：`http.request`、`agent.turn`、`tool.call`、`runtime.send`、`delivery.flush`、`autogit.commit`；
- 传播：HTTP/MCP 入口 W3C extract；delivery ctx inject → runtime 帧/事件携带 traceparent；vendor CLI 的 MCP 不带头时标 `trace.degraded=true`。

### 12.2 日志与 turn 记录（§4）

- `logs/hub.log`：rotating JSONL（20MB×5、7 天、500MB 上限），字段 ts/level/component/agent_id/trace_id/span_id/event/msg/error.code，token/secret/api_key/authorization/password/cookie 脱敏；同时写 stderr；
- runtime：`logs/adapter-<agentId>.log`（codex/claude/pi driver）、`logs/dsh-<agentId>.log`（DSH Host）；
- turn 记录：`logs/turns/<agentId>/<YYYY-MM-DD>.jsonl`，start/end 两行，含 delivery/mode/messages ids、toolCalls 摘要、outcome（completed/failed/cancelled/no_reply/deliveredNoReply）、duration、session、runtime/version、traceId；**不记正文**；
- 保留/清理：`obs`/`logs` 过期文件 + agent tmp（7 天/单 agent 200MB）启动+每小时清理（`internal/app/maintenance.go`）。

### 12.3 Metrics（§5）

- `obs/metrics.jsonl`：启动立即 + 每 10s + shutdown flush；ts/agents{idle,running,stalled,error}/deliveryQueueDepth/errorsTotal{hub,app,runtime}/runtimeRestarts{dsh,codex,claude,pi}/sseConnections；无 HTTP 端点、无看板。

### 12.4 安全（§8）落地

- 数据目录锁 `<data>/.lock`（flock，二次启动 actionable error）；
- MCP：sync 工具 30s 超时、每 agent 10 QPS、`Mcp-Session-Id` 绑定校验；
- HTTP：Origin/Host 校验（loopback/config host；跨源 403）；
- token：仅哈希入库；撤销 token 返回 `TOKEN_REVOKED`；文件权限沿用 0700/0600；日志脱敏。

### 12.5 打包（§9）未变

- 安装脚本/签名/公证/自动更新/nightly 仍按 D5 §9 延后到对外前；Stage 4 只做源码构建（`make build`）。


## 13. D8 增量：Node 安全与部署（2026-12-15，部分实现）

- Node 到 Hub 全出站 WSS/TLS；Hub 由 Caddy/Nginx 终止 TLS；当前实现 WSS 连接层，生产 TLS/反代待 M6.6；
- join token 一次性/15 分钟；node token 存 hash，撤销后拒绝重连并关闭 WS；
- Node 只接受受控 agent 指令，无通用 shell API；
- agent token 按 agent 隔离；MCP HTTPS；
- Node 凭据/session/workspace 不上传 Hub；
- Node 数据目录独立；单机自动 node 使用 `<hub-data>-node`，workspace root 默认 `~/.agent-groups-workspace`；
- 单二进制支持 `hub` / `node join` / `node run`；
- WSS handshake 用 node token 做鉴权边界；daemon 无 Origin，当前跳过 Origin 校验，不接受的只是浏览器 Origin 语义；
- 详见 [D8](D8-hub-node-execution.md) 与 [Stage1 25](../stage1/25-distributed-execution.md)。

## 14. CR-003 增量：SECRETARY 身份、审计、安全与排障（2026-12-15；2026-12-16 验收通过）

> 上游：[CR-003](../changes/CR-003-secretary-role.md)（B/D/F/G）、[ADR-0012](../stage2/decisions/ADR-0012-secretary-site-presence.md)。**不新增打包产物/进程/部署组件**；secretary 是普通 runtime agent（D2 §15），只是多一个全局单例角色与审计/权限边界。

### 14.1 身份与权限边界

| 项 | 目标 |
|---|---|
| 身份 | `role=secretary` 是全局唯一一等 agent；有自己的 agent id / token / runtime / session / config；**不得持有或冒用 boss token** |
| token | 沿用 agent token 的随机生成/哈希/撤销/轮换；MCP 按 token 绑定 agentId；boss token 只用于 HTTP API |
| 能力 | 与 boss 同级、几乎完全相同（agent/项目/需求/任务/房间/会议/知识/白板/skills/设置）；**不额外做 per-tool 权限裁剪，不设“只有 boss 能调用”的硬门槛** |
| 读取边界 | 仍按 **room membership**：只读/写它是成员的 room（boss room / leader room / 参与 meeting / acceptance）及 backlog；**不是永久读所有房间、没有 boss 全部可见房间的全局读取权** |
| 写边界 | 所有写操作审计 actor=secretary、delegatedBy=boss、来源 room/message；高风险动作保留 boss 原始指令引用 |
| 消息身份 | `authorKind=secretary`，不能伪装成 boss；UI 可显示 “Secretary（代表 boss）”；`decision` 由 secretary 发出时 authorKind 仍=secretary |
| 硬闸门 | 身份/token、全局单例/不可删除、membership、site 不变量、会议只能 boss/secretary confirm/close/create、`decision` 仅 boss/secretary、无 DB 记忆/无 summarizer、数据完整性；**不把 workflow 规则（删除先确认、无纪要不能关会等）做成硬闸门** |
| Settings → Secretary | runtime/model/provider/persona 人格/skills（M9 起默认 `managing-up`；旧 `secretary-duty` 已退役）/状态/启动·停止·重启/重置会话/site；修改走正常配置保存与审计（`agent_config_audits`，before/after） |

- 没有新增 “secretary 二次确认弹窗 / 审批硬门槛”；是否先问 boss 由 prompt/skill/hard rules 决定（B 已定）。
- 没有新增 “密钥类”字段暴露；Settings 读取/工具返回不含 token/API key/凭据；DSH/CLI 凭据沿用 per-agent 目录（0600、不进 git/日志）。
- onboarding 06 与既有实例一次性创建：均走同一创建用例 + 审计；不存在通过普通 `POST /agents` 创建 secretary 的普通路径（`agent_create` 拒绝 `role=secretary`；只能一次性入口）。

### 14.2 审计

- `audit_log` 目标字段（D4 §9.6）：`actor_id`、`action`、`target`、`detail`、`trace_id`、`created_at` + **`delegated_by`、`source_room_id`、`source_message_id`**。
- secretary 的写操作统一：`actor_id = secretaryId`、`delegated_by = 'boss'`；能从触发消息定位时写 source room/message；高风险操作（删除 agent、验收/审批裁决、改配置/system prompt/skills、会议关闭）在 detail 中保留 boss 原始指令文本/消息引用。
- 审计动作至少覆盖：`room_say`/`decision`、`site.change`（含 send/force_recall/meeting_enter/meeting_leave/room_enter）、`meeting.create/request/confirm/close`、`agent.create/update/delete/start/stop/restart/reset_session`、`knowledge.write/append/delete`、`kb.write/delete`、`board.*`、`skill.*`、`settings.update`、`secretary.create`。
- 消息本身：`messages.author_kind=secretary`；`decision` 的 `reference` 唯一约束继续防重复裁决；`detail`/消息 data 中不放 token/密钥。
- 审计字段由服务端按认证身份生成；客户端不能传 `delegated_by=boss` 自证；`source_*` 只能来自服务端可验证的触发消息/投递上下文。
- 审计查询：既有审计/运行记录能力可查（D5 §6 排障入口；不新增指标面板/审计 UI 硬要求；M7 若做 Settings 审计视图属 UI 可选项）。

### 14.3 日志 / trace / turn 记录增量

- 沿用 §3–§5：不新增指标平台/云遥测；不记消息正文；turn 记录仍按 agent 分文件（secretary 也一样）。
- 新增/补充 span 或事件字段（不需要新 exporter）：
  - `site.change`（旧/新 roomId、reason、actor、sourceMessageId）；
  - `meeting.request` / `meeting.confirm` / `meeting.close`（meetingId、roomId、actors、restored/stayed 数量）；
  - `knowledge.write`（root、path 摘要、bytes；通过 `tool.call`/审计亦可）；
  - 日志/turn 记录字段补充 `actor`、`delegated_by`、`message.author_kind`；仍只记 id/状态/错误码，不记正文。
- 排障路径补充：
  1. “secretary 没回复/没被召唤”：查 `@secretary` 是否由 boss 触发、收件是否有 delivery（site 是否 boss 所在 room）、是否有 `no_reply`/turn 记录；leader 的 @ 不算召唤。
  2. “消息没实时到”：先看 `agent_sites.current_room_id` 是否等于消息 room；不在 site → backlog（不是丢消息），`room_read` 可查；membership 是否缺失 → 403。
  3. “会议没自动跳/不在会议房”：confirm 成功响应是否带 roomId、前端是否导航；服务端确认全员 site=meeting、`preMeetingSiteId` 已记录；失败确认不跳转。
  4. “会议关了没纪要”：是 workflow 质量问题，不是 Hub 错误；查 room 消息/知识文档；没有 summarizer 调用可查（**不应存在**）。
  5. “审计 attribution 不对”：查 `audit_log.actor_id/delegated_by/source_*` 与 `messages.author_kind`；secretary 写绝不能记成 boss。
- 不做一次性总结 LLM/摘要服务；turn 记录里不会出现 summary job；没有新 metrics 硬要求（若需要可加 `hub_meetings_open` 等少量计数，属可选项，不是 v1 门禁）。

> **Stage 5 M9 调整（2026-12-17，M9 已通过 boss 审阅）**：角色层改为固定 L0 + 可编辑 Persona（5 内置，schema v9）+ skills（6 内置：platform-model / managing-up / team-delivery / task-execution / task-framing / review-practice；leader 默认 5、secretary 默认仅 `managing-up`；`task-framing` 替代 `requirement-design`，旧 5 个已退役）；**`knowledge/boss/` 当前权限 leader + secretary 可读/写/删，niuma 不可**。下文对 `secretary-duty` 的引用为 2026-12-16 CR-003 时的规则面记录（历史）；当前见 [M9 审核包](../stage5/m9-review.md)。
> **M10（2026-12-17，进行中）**：新增内置 skill `project-playbook` 为第 7 个；当前内置 **7** / leader 默认 **6**（除 `review-practice`）、secretary 仍仅 `managing-up`、niuma 无默认、退役 **6**（含旧别名 `boss-communication`）；M9 通过时快照为 6/5（末尾计数为上条 M9 快照）。**prompt-v6**（2026-12-17）：固定 L0 追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。评测进行中，尚无结果；见 [Stage 5 README](../stage5/README.md) §0.1。

### 14.4 安全与威胁面

1. **提示词-only 规则的风险**：secretary 具有 boss 级能力，可能越权删除/改配置/裁决；按 boss 决策不设硬闸门。缓解：固定 workflow / secretary persona 明确要求高风险先确认（原 `secretary-duty`，M9 已退役）；审计保留 boss 原指令；定期查审计。**接受该 residual risk**。
2. **secretary 读取面**：不是全局读——仅成员 room；`knowledge/agents/<other>` 不可读；`knowledge/boss` 可写（这是其职责）；防越权靠 membership/root 校验与路径规范化（禁止 `..`、绝对路径、符号链接逃逸）。
3. **身份伪造**：MCP 调用以 token 绑定 agentId，工具参数无 actor 字段；secretary 不能以 `room_say` 伪造 authorKind=boss；`decision` 的 author 仍按 token 身份记 secretary（UI 标注代表 boss）。
4. **消息来源引用**：`source_message_id` 必须属于该 secretary 可见/被投递的消息；不接受任意字符串伪造成“boss 指令”。若无法定位就为空，不阻断操作（workflow 非硬闸门）。
5. **自由文档权限**：`knowledge/boss/` 对所有 leader 可读；**Stage5 M9 2026-12-17 起 leader + secretary 均可读/写/删（niuma 不可）**；`knowledge/agents/<id>/` 默认隔离（owner + boss），secretary 对别的 agent 目录不可读；项目知识沿用项目权限。文件系统权限（数据目录 0700、文件 0600）与自动 git 持久化沿用 D4/D5。
6. **无 DB 记忆/无 summarizer**：减少数据面；`boss_memories` 删除后，旧 DB 中不再保留该表；自由文档可能包含敏感偏好，属于数据目录 0700 + git（本地无 remote）保护范围，不进日志。
7. **部署安全**：不新增端口/服务/进程；Node/WSS/TLS 沿用 D8；secretary 的 runtime 权限模式同普通 agent（默认非 danger-full-access）；Node 凭据/会话不上传 Hub。
8. **Site 一致性/恶意客户端**：site 只能由服务端应用服务变更（send/force_recall/meeting/room_enter）；客户端不能直接 PATCH site；强制召回仅 boss/secretary 合法触发；审计可追溯。

### 14.5 打包 / 部署

- 不新增二进制/子命令/依赖；`web/` 仍 `go:embed`；单二进制形态不变。
- 新角色不需要新部署参数；onboarding 06 只是在既有 setup 中调用创建 API；Settings → Secretary 是前端设置页 section。
- Stage 5 的 v1 文档/部署/验收必须包含 secretary（CR-003 G.5）：安装后 onboarding 必含 06 创建秘书；验收包含秘书 tab/boss room/site/会议/知识目录。
- 观测/日志/自动 git 沿用 D5 §12 as-built；新增内容仍本地、无云遥测。

### 14.6 评审检查点

- [ ] secretary 只用自己 token；消息 authorKind/审计 actor/delegatedBy 正确；
- [ ] 不新增 per-tool 硬门槛（除身份/安全/状态机/数据完整性）；workflow 规则在 prompt/skill；
- [ ] 无 boss token 泄露、无秘书读取全房间、无越权知识目录访问；
- [ ] `boss_memories` 目标删除；无新 memory/open-item 表、无 summarizer；
- [ ] 排障路径覆盖 site/会议/secretary 三处新失败面；
- [ ] 打包/部署/Node 无新组件。
