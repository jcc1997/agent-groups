# TD：agent groups v1 骨架

- 状态：待实现 · 2026-11-23
- 依据：本轮定稿的房间模型、connector、适配层设计；契约见 `docs/contracts/api.md`
- 范围：本地单机平台的服务端骨架（房间域、connector、运行时适配、HTTP/SSE）。不含 UI、知识库、批准流、真实运行时适配。
- 非目标：多机部署、多用户、权限系统完整实现（先按角色硬编码）

## 0 结论

1. 三段结构：**房间域**（规则）、**connector**（推动装置）、**AgentRuntime/AgentHandle**（驱动运行时）。
2. 房间是聚合根；消息无业务类型，用 blocks + 单条 reference + 行内 @。
3. 两条时间线：房间层与每条线程各自编号；水位按时间线分别记；未读现算。
4. connector 归「成员 × 房间」，参与者即有；只存索引；窗口 1000ms、单批 20、过滤内消息才触发窗口。
5. 同一 agent 同一时刻只有一个 connector 推送活跃；订阅/取消订阅就是切这个活跃。
6. 闸门：在哪回复要求哪条时间线追平；只约束 agent；拒绝给结构化错误。
7. AgentRuntime 是工厂（spawn/attach），AgentHandle 是每个 agent 的实例（send/interrupt/stop/status/onEvent）。
8. steer、resume、approval 是硬要求；做不到的运行时不做适配。

## 1 分层与目录

```
core/           房间域 + connector（纯逻辑，无 IO，可单测）
runtime/        AgentRuntime / AgentHandle 接口 + FakeRuntime（脚本化假 agent）
hub/            HTTP + SSE 服务器，装配 core 与 runtime
agents/         每个 agent 的目录模板（身份、技能、MCP、记忆）
```

依赖方向：`hub → core`、`hub → runtime`；`core` 不依赖 runtime（投递通过注入的 sink 接口）。

```
connector → AgentHandle ──由──> AgentRuntime.spawn/attach
```

## 2 领域模型

```ts
type Role = 'boss' | 'leader' | 'niuma'

interface Room { id; requirementId|null; kind:'meeting'|'work'; title; status:'open'|'closed'; createdAt }

interface Member { id; roomId; role; displayName; team?; agentId?; joinedAt; leftAt? }
// boss 不进 work 房间；niuma/leader 的 agentId 指向会话

type Run = { type:'text'; text } | { type:'entity'; kind:'member'|'canvasNode'; id; label }
type Block = { type:'text'; runs:Run[] } | { type:'image'; assetId; alt? } | { type:'widget'; spec:unknown }

interface Message {
  id; roomId; seq;                    // seq 在所属时间线内单调
  threadRootId?: string;              // 有值 = 线程消息
  authorId: string | 'system'
  blocks: Block[]
  reference?: { messageId: string }   // 单数
  mentions: string[]                  // 从 runs 抽出的成员 id
  focusNodeId?: string
  ts
}

interface Thread { id; roomId; rootMessageId; followers: string[]; createdAt; lastActivityAt }

interface Cursor { scope: {roomId} | {threadId}; memberId; lastSeq }
```

不变量：
1. 消息只追加，序号在所属时间线内连续分配。
2. 线程只能挂在房间层消息上，一条消息最多一条线程；第一条带 threadRootId 的消息同时创建线程。
3. 线程不能嵌套。
4. 消息不投回作者。
5. `system` 不是成员：不接收投递、不占水位、不能被 @。
6. boss 只在 meeting 房间；work 房间无 boss 成员。

## 3 connector

状态：`catchingUp`（追平中）| `pushing`（推送中）。错误态暂不做。

- 归属：成员 × 房间；成员存在即有。
- 存：索引（messageId, seq, threadRootId）、水位引用、配置。
- 过滤：房间层全收；线程只收关注者（followers 含该成员）。
- 只有过滤通过的消息重置窗口计时器。
- 窗口默认 1000ms；单批上限 20；有积压时随批附带提示，然后停手等主动拉取。
- 追平前不推送；agent 主动 `read`，每次最多 10 条，读完推进水位。
- 闸门：`room.say` 需房间水位 == 房间最新；`thread.say` 需该线程水位 == 线程最新。
- 活跃互斥：同一 agent 同时只有一个 connector 处于 pushing。

配置（全局默认 + 个别覆盖）：`windowMs=1000`、`batchLimit=20`、`flushOnSend=true`。

## 4 运行时接口

和运行时原生原语对齐（DSH 内核就是 `steer` / `followup` / `cancel` 三个方法；插件通道直接暴露它们）。不做 `send(mode)` 这种折叠。

```ts
interface AgentRuntime {
  readonly name: 'dsh-plugin' | 'codex-appserver'
  spawn(spec: AgentSpec): Promise<AgentHandle>     // 新会话
  attach(spec: AgentSpec): Promise<AgentHandle>    // 接管已有会话（验过再用）
}

interface AgentHandle {
  followup(input: Input): Promise<void>            // 排到下一轮
  steer(input: Input): Promise<void>               // 本回合下一步，会唤醒
  cancel(opts?: { keepInbox?: boolean }): Promise<void>
  decideApproval(requestId: string, outcome: 'allowed-once'|'rejected'|'cancelled'): Promise<void>
  status(): 'starting'|'idle'|'running'|'offline'|'error'
  onEvent(cb: (e: AgentEvent) => void): () => void
  stop(): Promise<void>                            // 进程退出；会话保留在磁盘，可 attach
}

interface Input { inputId: string; text: string }   // text 是渲染好的信封

interface AgentSpec { agentId; role:'leader'|'niuma'; homeDir; workspace; model?; sessionId? }

type AgentEvent =
  | { type:'ready'; sessionId }
  | { type:'turn.started'; turnId }
  | { type:'text.delta'; turnId; text }
  | { type:'text.completed'; turnId; text }
  | { type:'tool.started'; turnId; name }
  | { type:'tool.completed'; turnId; name; ok }
  | { type:'turn.finished'; turnId; reason:'completed'|'interrupted'|'failed'|'cancelled' }
  | { type:'approval.requested'; requestId; toolName; reason? }
  | { type:'status.changed'; status }
  | { type:'error'; code; message; retryable }
```

**三个语义约定**

1. **「打断后马上投」是组合动作，不是原语**：`cancel({keepInbox:true})` 中止当前回合且保留队列，然后 `steer()`。放在 connector 层，不塞进接口。
2. **没有 `appliedAs`**：调用方自己选原语，选错就是调用方的问题；不再存在「请求 steer 实际排队」的静默降级空间。运行时没有这个原语，适配器就不实现它。
3. **审批是双向的**：运行时通过 `approval.requested` 事件把请求交上来，hub 用 `decideApproval` 回执。

**与 DSH 插件通道的对应**：插件 RPC 的 `create/get/followup/steer/cancel/events/approval/approvalDecide` 与上表一一对应，适配器只做事件归一化，不加语义。

## 4.1 恢复约定（已验）

- 恢复 = 原样重放 Host 启动组合（同 DSH_HOME、同 profile、同 `--patch` 列表）→ 连上插件 socket → `ctx.agents.resume({ resumeSessionId })`。
- 恢复后不需要重发初始输入，不需要重注入身份（cwd 的 `AGENTS.md` 生效）；工具依赖进程级 patch 重挂。
- 因此 **agent 目录必须持久化自己的启动组合**（profile、patch、MCP 参数、sessionId），这是恢复的唯一依据。
- 错误映射：`SessionPersistenceNotFoundError` → NOT_FOUND，`SessionPersistenceCorruptionError` → CORRUPTED，`SessionAlreadyOwnedError` → OCCUPIED。
- `ctx.agents.get/list` 只覆盖本进程，不能用来接管上一进程的 agent。

## 5 一条消息的旅程

1. 调用方（HTTP 或 agent 的 MCP 工具）发消息 → hub 校验（成员、房间开着、闸门、@ 合法）→ 分配 seq → 落库。
2. 广播：对每个成员取 connector，`offer({id, seq, threadRootId})`。过滤不过的直接丢。
3. 通过的 connector 重置窗口。
4. 窗口到期：取过滤内、水位之后的索引 → 取原文 → 渲染信封 → `handle.send({mode})`。
5. 成功推进水位；失败保持不动。
6. agent 回合结束：hub 取本次投递批次，把 `text.completed` 写成一条消息（作者=该成员，replyTo=批次最后一条），回到第 1 步。

信封格式（全平台统一，两家运行时一致）：

```
[房间 <title> · <kind> · 需求 <reqId>]
你是 <displayName>（<role>）

新消息 N 条（第 a 至 b 条）：
#<seq> · <HH:mm> · <author>
<渲染后的 blocks>
（画布锚点：<nodeId>）

回复用 room.say / thread.say；发言前须读完本时间线。
```

## 6 创建流程

**leader**：hub 建 agent 记录 + 目录（`agents/<id>/` 从模板物化）→ `runtime.spawn` → 投启动说明。

**niuma**：leader 通过平台 MCP 工具 `worker.spawn` → hub 校验 → `runtime.spawn` → 加成员、建 connector（未激活）→ 投初始任务。

## 7 里程碑

| 阶段 | 内容 | 验收 |
|---|---|---|
| M1 | core：房间域 + 消息 + 线程 + 水位 + 通知路由 + connector 窗口/过滤/闸门 | `node --test core/` 全绿；场景测试跑通 |
| M2 | runtime：接口 + FakeRuntime（脚本化回复、可 steer） | fake 端到端：改一句话 → 一步内被 agent 看到 |
| M3 | hub：REST + SSE 装配，创建房间/成员/发消息/收事件 | smoke：boss 发言 → leader 收到 → leader 回复 → 消息落库 |
| M4 | 真实 DSH 适配（待 CLI 能力调研结论） | 真会话跑通一条往返 |


## 9 实现约定（对规则矛盾的口径，实现时照此）

D1 **一批只取一条时间线**。`due()` 返回的批次带 `scope: {roomId} | {threadId}`；同一成员同时有房间层和线程待推时，拆成两个批次，按时间排序。`markDelivered({scope, memberId, throughSeq})`。

D2 **作者自己发的消息自动算已读**。写完一条消息，作者的该时间线水位立刻推进到这条。这样「不投回作者」不会卡住闸门，未读也不含自己的消息。

D3 **system 消息不参与闸门与未读**。闸门比较的是「最新可投递序号」，未读只数过滤内的非 system、非自己消息。system 消息不推进任何水位。

D4 connector 状态机补全：订阅时若未读 > 0 → `catchingUp`（不推），agent 主动 read 至未读为 0 → `pushing`；若订阅时未读为 0 直接 `pushing`。`due()` 只处理 `pushing`。

D5 **批次租约**。`due()` 发出的批次带 `batchId` 和 30 秒租约，租约内不重复发；投递失败由 hub 调 `release(batchId)` 让它重新到期；成功后 `markDelivered` 结束租约。

D6 `flushOnSend=true`：成员自己发完消息，立刻结算**它自己**这条 connector 的窗口（仅 `pushing` 态），不等 windowMs。

D7 角色枚举统一为 `'boss' | 'leader' | 'niuma'`；契约 v0.3 里的 `worker` 全量替换为 `niuma`。

D8 `boss` 只能作为 `meeting` 房间成员，不能进 `work` 房间；因此 boss 的发言只发生在会议房间。smoke 剧本里「boss 在 work 房间发言」的写法作废，改由 leader 发。

D9 只有 `leader` 和 `niuma` 有 `agentId`，才产生 connector；`boss` 没有 connector，不参与 due。

D10 `say()` 返回 `{ ok:true, message, thread? }`，新建线程时带 `thread`。`readThread` 接受 `threadId` 或根消息 id；另提供 `getThread(rootMessageId)`。

D11 `meeting` 房间禁止线程：`threadRootId` 非空直接报错。blocks 校验：text 严格校验（runs 结构、entity 的成员合法性）；image/widget 先允许但 opaque。

D12 读的界限：`limit` 超过 10 按 10 截断并返回 `hasMore`；`afterSeq` 小于当前水位时从水位之后开始（不允许回退读）；写操作统一返回 `{ok:false, code, message, hint}`，读操作遇到未知 id 抛错。

D13 **规范以 TD 为准，契约跟随**。消息正文用 `runs`（结构化行内实体），回复引用字段统一叫 `reference`；契约 v0.3 里的 `content` 字符串和 `replyTo` 在实现前统一替换掉。

D14 core 必须补读接口：`getRoom`、`getMembers`、`getMessages(roomId, ids)`、`listProjects`、`listRequirements`；否则 hub 无法渲染信封和响应查询。

D15 写操作统一返回 `{ok:true, ...}` / `{ok:false, code, message, hint}`；`addMember`、`createRoom` 返回创建后的对象（含 `member.id`）。

D16 `subscribe` 语义：只切换活跃 connector；若该成员未读 > 0，connect 进入 `catchingUp`，不推送，等它自己 read。

D17 runtime 入口：`createRuntime(name, options)` 按名创建；`spawn` 返回的 handle 在 resolve 之后才发 `ready`；测试端点不进入契约，agent 发言一律走平台 MCP 工具。

D18 工程约定：`core/`、`runtime/`、`hub/` 各自放 `package.json {"type":"module"}`；HTTP 一律 `/api` 前缀；SSE 事件 M3 先做 `hello/message/room/agent` 子集。

## 8 待研究（不阻塞 M1–M3）

- 各家运行时自动发现的路径与叠加规则（`.agent/skills`、`AGENTS.md`）。
- DSH 走哪条通道（CLI 原生 / gateway / ACP）。
- Codex 能否按会话注入 MCP 与禁用原生委派。
