# Hub API 契约 v0.3

- 状态：**目标契约**。这是房间模型的全量定义；hub 现有实现还是 v0.1 的扁平版本，迁移中。
- 状态列含义：`已实现` = hub 当前代码有；`待迁移` = 本契约定义、hub 还没做。
- 只描述 **HTTP + SSE** 这一面。agent 与平台之间的 MCP 工具面见 `docs/td-runtime.md`。

## 1. 对象

### 已实现（v0.1 扁平版）

```ts
Project     { id, name, createdAt }
Requirement { id, projectId, title, status, leaderId, createdAt }
Node        { id, requirementId, title, body, x, y, w, kind }
Room        { id, requirementId, topic, status, participants: [{name, role}] }
Message     { id, roomId, from, role, text, focusNodeId, ts }   // 将被 v0.3 取代
Approval    { id, roomId, kind, title, detail, status }
Agent       { id, name, runtime, cwd, status }
```

### 目标模型（v0.3）

```ts
interface Room {
  id; requirementId: string|null;
  kind: 'meeting'|'work';          // 会议=不得到建线程；工作=可以
  title; status: 'open'|'closed';
  threadsEnabled: boolean;          // = (kind === 'work')
  createdAt;
}

interface Member {                  // 房间里的一等实体
  id; roomId;
  role: 'boss'|'leader'|'worker';
  displayName: string;
  team?: string;                    // 显示用的团队后缀，如 "SPP QA"
  sessionId?: string;               // 背后支撑它的会话；会话可换，成员不变
  joinedAt; leftAt: number|null;
}

interface Thread {                  // 挂在首层消息上，不单独创建
  id; roomId;
  rootMessageId: string;
  followers: string[];              // 成员 id；决定谁被通知
  createdAt; status: 'open'|'closed';
}

type Block =
  | { type:'text';   content: string }                 // markdown，可含 @[名](member:id)
  | { type:'code';   language?: string; content: string }
  | { type:'image';  assetId: string; alt?: string; w?: number }
  | { type:'card';   ref: Ref; compact?: boolean }
  | { type:'notice'; level:'info'|'warn'|'error';
      code?: string; retryable?: boolean; text: string }

type Ref =
  | { kind:'requirement'|'subtask'|'approval'|'canvasNode'|'message'; id: string }

interface Message {
  id; seq;                          // 房间内单调递增
  roomId;
  authorId: string | 'system';      // 'system' 为保留值，不是成员表里的行
  blocks: Block[];
  mentions: string[];               // 解析自 text 块里的 @token，用于通知与校验
  threadRootId?: string;            // 有值即在某条线程里
  replyTo?: string;
  focusNodeId?: string;             // 把画布带到某个节点
  ts;
  originSessionId?: string;         // 仅溯源，不参与任何判断
}

interface Attachment { id; kind:'image'|'file'; name; size; url }

interface Delivery {                // 投递是「消息 × 成员」一条，不是消息字段
  messageId; memberId;
  requestedMode: 'followup'|'steer'|'interrupt';
  appliedMode:   'followup'|'steer'|'interrupt';
  degraded: boolean;
  state: 'queued'|'sent'|'failed';
  attempts; lastError?: string;
}

interface Cursor { roomId; memberId; lastSeq }
```

## 2. REST

| 方法 | 路径 | 入参 | 状态 |
|---|---|---|---|
| GET | `/health` | — | 已实现 |
| GET/POST | `/projects` | `{name}` | 已实现 |
| GET/POST | `/projects/:id/requirements` | `{title}` | 已实现 |
| PATCH | `/requirements/:id` | `{status?, leaderId?}` | 已实现 |
| GET | `/requirements/:id` | — | 已实现 |
| POST | `/requirements/:id/nodes` | `{title,body,x,y,w,kind}` | 已实现 |
| GET | `/rooms?requirementId=` | — | 已实现 |
| POST | `/rooms` | `{requirementId, kind, title, participantIds}` | **待迁移**（现在收 topic/participants） |
| GET | `/rooms/:id` | — | 已实现（返回形状待迁移） |
| GET | `/rooms/:id/members` | — | **待迁移** |
| POST | `/rooms/:id/messages` | `{authorId, blocks, mentions?, threadRootId?, replyTo?, focusNodeId?}` | **待迁移**（现在是 `{from,role,text,focusNodeId}`） |
| GET | `/messages/:id/thread` | — | **待迁移**；返回线程 + 线程内消息 |
| POST | `/rooms/:id/close` | `{knowledgeItems: string[]}` | 已实现 |
| POST | `/attachments` | multipart | **待迁移** |
| GET/POST/PATCH | `/agents` `/agents/:id` | 同 v0.2 | 已实现 |
| POST | `/agents/:id/say` | `{text}` | 已实现（只记录不投递，见 §5） |
| GET | `/approvals` | `?status=&room=&kind=` | 已实现 |
| POST | `/approvals` | `{roomId, kind, title, detail}` | 已实现 |
| GET/POST | `/approvals/:id` | `{granted:boolean}` | 已实现 |
| GET | `/events` | `?room=` | 已实现（事件类型待迁移） |

## 3. 消息规则

- **消息没有业务类型。** 派活 = 一条 @ 了某人的消息 + 引用任务卡 + 改任务归属；报错 = `authorId:'system'` 的消息，正文用 notice 块。
- **@ 的写法**：text 块里 `@[显示名](member:id)`。落库时解析成 `mentions`；解析不到的成员直接报错，不静默忽略。
- **线程**：消息带 `threadRootId` 就是在线程里；第一条这样的消息同时创建线程。没有独立的「建线程」接口。
- **系统消息**：`authorId` 固定字符串 `'system'`，成员表里没有这一行；不接收投递、不占水位、不能被 @、不出现在 mentions 里。
- **块不嵌套**，一条消息最多 20 块，总量有上限；图片必须走 `/attachments` 上传，不接受纯外链。

## 4. 通知与投递

**谁被唤醒 = 消息落在哪 + 有没有 @。**

- 房间层消息：通知该房间全体成员（除作者）。
- 线程消息：通知该线程的 followers（除作者）。
- 消息里的 `mentions`：把人加进该线程的 followers（房间层消息则只是强提醒）。
- `authorId:'system'` 的消息不唤醒任何人，只落库、可读、推 SSE。
- 被通知不等于可读：房间里所有成员随时能读到全部消息。

投递方式三种（followup / steer / interrupt），能力由运行时声明，不支持就报错、平台显式降级并在 `Delivery` 上留痕。详见 `docs/td-runtime.md`。

## 5. SSE

`GET /api/events?room=<id>`；不带 room 推全部。每帧 `data` 是载荷本身。

| 类型 | 何时 | data |
|---|---|---|
| `hello` | 连接建立 | 带 room：`{room, members, messages}`；不带：`{rooms, approvals, agents}` |
| `message` | 新消息 | Message |
| `room` | 房间变化 | Room |
| `member` | 成员进出或状态变化 | Member |
| `approval` | 批准创建/决定 | Approval |
| `agent` | 会话状态变化 | Agent |

## 6. `POST /agents/:id/say` 的语义

hub 不唤醒会话。这个端点只记录 `agent.say` 事件、推 SSE、返回回执。真正投递在运行时层，由适配器做（见 TD）。

## 7. 约定

- id 格式 `前缀_递增`：`p_`、`req_`、`n_`、`r_`、`m_`、`a_`、`ag_`、`mem_`、`th_`、`at_`。系统作者固定 `'system'`。
- `seq` 房间内单调；`ts` 毫秒。
- 写操作先落事件，再更新快照。
- 成功 `200`，失败 `{error}` + `400/404/405/413/500`。
- 未知字段忽略。

## 变更记录

| 版本 | 变化 |
|---|---|
| v0.1 | 初版 |
| v0.2 | 合并 hub 的 6 项缺口；补死 SSE 形状、状态码、关会副作用、id 示例 |
| v0.3 | 消息改 blocks + mentions，去掉业务类型；房间模型加成员/线程/水位/投递；新增附件与线程查询；通知规则改为「位置 + mentions」；系统作者定为保留值 `'system'`；标注目标模型与待迁移项 |
