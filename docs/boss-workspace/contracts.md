# 工作台接口与数据约定

[返回工程卡](frame.md) · [合成场景](scenario.json)

下文是 A1 的目标契约，基线没有这些新增接口。使用现有 Boss 鉴权和响应 envelope，表中仅列 data。所有路径相对 /api/v1/workspace。时间传 RFC3339 UTC，界面按用户时区显示。ID 是不透明字符串，例子中的短 ID 仅用于测试。

## HTTP

| 方法与路径 | 输入 | 返回或效果 |
|---|---|---|
| GET /config，PATCH /config | nodeId、runtime、model、revision | 可用配置和 capability 状态，变更对新会话生效，旧会话保留原配置 |
| GET /sessions | cursor、limit，默认 30，最多 100 | items、nextCursor，按 updatedAt 和 id 倒序 |
| POST /sessions | clientRequestId、title、可选配置 | 201，sessionId、revision、config、lastSeq |
| PATCH /sessions/{s} | title、revision | 更新标题和版本 |
| GET /sessions/{s} | 可选 beforeSeq、limit | 消息、步骤、动作、activeTurnId、lastSeq、历史游标。快照读取与水位一致 |
| POST /sessions/{s}/turns | clientRequestId、text、refs[] | 202，turnId、status、seq。重复请求返回已有 turn |
| POST /sessions/{s}/turns/{t}/stop | clientRequestId | 停止请求或已终结状态，返回 committedActionIds |
| GET /sessions/{s}/events | afterSeq 或 Last-Event-ID | Boss 私有 SSE，严格晚于水位，重连取两者较大值 |
| GET /actions/{id} | 路径 ID | 状态、目标、业务链接、可公开错误，供未知结果回查 |
| GET /followups，POST /followups | 查询 status 或提交 clientRequestId、actionId、dueAt、timeZone、expectedReply | 列表或跟进记录。关联动作必须属于当前 Boss |
| POST /followups/{id}/cancel | revision、clientRequestId | 幂等取消，已终结则返回实际状态 |
| GET /preferences，PUT /preferences/{key}，DELETE /preferences/{key} | 写入 value、sourceRef、revision，删除带版本 | 私有偏好及版本，删除保留失效标记 |
| GET /archive | cursor、limit | 旧秘书私聊的只读分页与原作者，附件沿用授权下载 |

总览组合现有 acceptances、projects 和新增 followups。旧业务 API 不改为工作台专用接口。工具走 Hub 内部调用，禁止公开让客户端直接构造模型执行记录的写接口。

## 调用样例

以 scenario.json 为输入。首轮 text 为「这个怎么还没处理？」，第二轮执行发送和跟进。所有目标重新由服务端解析。

```json
{
  "clientRequestId":"q2",
  "text":"告诉 Lucy 优先处理这条需求，请在今天下午四点前回复进度，到点提醒我。",
  "refs":[{"kind":"requirement","id":"R1","projectId":"P1","revision":"7"}]
}
```

```json
{"turnId":"TUR2","status":"queued","seq":5}
```

示例事件。SSE id 为 seq，事件名为 type，data 为整个对象。messageId 对应原房业务记录。界面使用受控路由构造链接。

```json
{"sessionId":"S1","turnId":"TUR2","seq":9,"type":"action.changed","payload":{"actionId":"A1","status":"committed","resultRef":{"kind":"message","roomId":"D1","id":"M1"}}}
```

- refs 支持 project、requirement、task、leader、meeting、message、knowledge、acceptance。message 带 roomId，项目内对象带 projectId。revision 取服务端对象版本，无版本时对相关字段生成稳定摘要并在同一事务内比较。无可校验目标的写操作先重新读取。
- 事件集合为 turn.changed、text.delta、step.changed、action.changed、followup.changed、session.changed、resync.required。增量文本带 messageId 和 offset。重连先补持久事件，游标过期则拉快照。只有连续 seq 才推进游标。全局 SSE 不广播对话正文。
- 400 参数无效，401 未认证，403 非 Boss，404 对象不可见或不存在，409 版本冲突、同键不同内容或会话忙，410 旧接口，429 限额，503 Node 不可用。沿用现有错误 envelope。错误发生在 202 之后通过 turn.changed 报告，带可恢复标识，禁止自动重试有副作用的整轮。

## 状态与一致性

| 对象 | 允许的主路径 | 失败和重启 |
|---|---|---|
| turn | queued → running → completed | queued/running 可进入 cancelled 或 failed。停止与结束用条件更新，仅一方胜出。未确认写入单独追踪 |
| action | proposed → executing → committed | 可等待人工操作、取消或明确失败。超时转 unknown，先核对业务键，无法判定则保持未知并提供原处链接 |
| followup | pending → replied 或 overdue → replied | pending/overdue 可取消。到期提醒与业务交付状态分开，迟到回执更新同一条提醒 |

1. Hub 以认证上下文和私有运行通道确定来源。写入时检查用户明确的目标、动作和有效范围。对私有内容不得默认转发。来源字段用于追溯，业务授权始终由 Boss 应用服务判断。没有独立 Chief of Staff 权限表。
2. 每次明确发送在执行前固定 actionId、规范化参数摘要和业务幂等键。同一 turn 重放复用原动作计划。对支持事务的写入，业务结果、审计、动作提交和待发布事件同事务落库。跨边界用原业务键回读，禁止以正文相同判重。用户另发一轮同样内容仍可生效。
3. 要求跟进的发送先保存计划，消息提交后激活唯一跟进。中途崩溃按 actionId 补齐。关联标准为同房、目标作者、晚于原消息，且明确回复原消息或引用目标需求。无法判断时只提供候选。到期扫描先核对新消息，再条件更新并生成唯一提醒。无明确指令不自动外发催促。
4. 可见结果分别显示「已发送」「已回复」「有交付证据」。业务验收读取原验收状态。左侧查询和私有草稿不得改变团队未读游标。

## 建议 SQLite 最小结构

以下为逻辑字段，表名统一加 workspace_。沿用既有时间和 ID 存储风格。所有私有查询必须校验归属。团队消息、任务、验收继续使用原表。

| 表 | 关键字段 | 约束与索引 |
|---|---|---|
| sessions | id、boss_id、title、config、runtime_session_ref、summary、last_seq、revision、updated_at | boss_id + updated_at + id 分页，config 不存密钥 |
| turns | id、session_id、request_id、request_hash、input、refs、output、status、error | 唯一 session_id + request_id，同会话仅一条 queued/running |
| events | session_id、seq、turn_id、type、payload、created_at | 主键 session_id + seq，事务内分配序号 |
| actions | id、turn_id、ordinal、origin、target、args_hash、business_key、status、result_ref、error | 唯一 turn_id + ordinal，业务键唯一。手动入口复用既有审计，无须伪造 turn |
| followups | id、action_id、expected_reply、due_at、time_zone、status、cursor、reminded_at、revision | action_id 唯一，status + due_at 支持补扫，提醒去重键为跟进 ID |
| preferences | boss_id、key、value、source_ref、revision、deleted_at | 主键 boss_id + key，摘要引用偏好版本 |
| requests | boss_id、scope、request_id、request_hash、result_ref | 非 turn 请求以前三列唯一，先查重再检查当前版本 |
| config | boss_id、node_id、runtime、model、revision | 每 Boss 一条，无长期凭证 |

只读归档通过旧房间与成员历史映射读取。运行会话键不当作用户凭证。新增迁移须附前后行数、孤立引用查询和重复执行结果。
