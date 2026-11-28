# hub 契约说明与实现备注（v0.1）

实现以 `docs/api.md` 为契约。**契约里已列的 16 个端点全部实现，路径/方法/字段名未改动**。
下面记录两类内容：

1. 契约缺口 —— 照契约实现会有功能走不通的地方。为了 v0.1 能用、前端能联调，我补了少量**扩展端点/事件**（纯增量，不改变任何已列端点的语义）。
2. 契约没写死、我做了取舍的地方，方便前端和 lead 对齐。

## 一、契约缺口与扩展（增量，不改已有端点和对象字段）

### 1. Approval 只有“决定”，没有“创建”

对象表里有 `Approval`，REST 表里只有 `POST /api/approvals/:id`（决定批准），没有创建入口。
但 `task-1` 要求“创建批准”，且设计文档 §6、§12 的认领/越界都需要它。

- 补：`POST /api/approvals`，body `{roomId|null, kind:'claim'|'boundary', title, detail}` → Approval（status 初始 `pending`）。
- 补：`GET /api/approvals?status=pending&room=<roomId>&kind=claim`、`GET /api/approvals/:id`。
  原因：待办页要发现 pending 批准，契约里没有任何列表入口。

### 2. 需求没有更新入口，`status` / `leaderId` 永远写不进去

`Requirement` 有 `status:'open'|'closed'` 和 `leaderId`，但契约只有创建 `{title}`。

- 补：`PATCH /api/requirements/:id`，body 支持 `{status?, leaderId?}`。
- 说明：创建需求仍严格只接受 `{title}`（`leaderId` 初始为 `null`），leader 归属由 `PATCH` 写入。
- 建议正式契约补上（或明确“v0.1 不做需求关闭”，那就把字段去掉）。

### 3. Agent 状态没有上报入口，`agent` SSE 事件不可能触发

`Agent` 有 `status:'running'|'idle'|'offline'`，`POST /api/agents` body 只有 `{name,runtime,cwd}`，
契约又没有更新端点 → 运行时永远无法上报状态，`agent` 事件类型形同虚设。

- 补：`PATCH /api/agents/:id`，body 支持 `{name?,runtime?,cwd?,status?}`；创建时默认 `status:'idle'`。
- hub 不拉起会话，不知道真实状态，所以不猜 `running`；由 runtime 层上报。

### 4. 房间/批准的列表入口缺失

`GET /api/requirements/:id` 契约写明只含 `nodes`；`GET /api/rooms/:id` 只能按 id 取。
前端无法发现“这条需求下有哪些会”“哪些会是 open 的”。

- 补：`GET /api/rooms?requirementId=<id>`（不带参数返回全部）。
- 没有把 `rooms` 塞进需求详情，避免改变契约里 `GET /api/requirements/:id` 的形状。

### 5. SSE 没有“批准状态变化”事件类型

契约的事件类型只列了 `message` / `room` / `agent` / `hello`，但批准是有状态的（pending → granted/denied），
前端若只靠轮询会卡。

- 补：额外推 `approval` 类型事件，data 为完整 Approval 对象（`approval.created` / `approval.decided`）。
- 这是增量类型：只监听契约内类型的客户端不受影响；前端愿意用就加一个 listener。

### 6. `POST /api/agents/:id/say` 的“投递”没有定义通道

契约说“投递给该会话”，但 hub 是状态服务，v0.1 还没有把运行时接进来（`runtime/` 是独立模块）。

- 现状：hub 记录 `agent.say` 事件、SSE 广播、返回 `{ok:true, agentId, agentName, text, at}` 回执；
  **不真正唤醒会话**。
- 真正投递建议由 runtime 适配层实现，hub 只作为事件总线；接线位置见 `hub/README.md` 最后一节。
- 如果 lead 希望 hub 直接调 runtime，建议加一个明确的适配接口，而不是让 hub 依赖 `runtime/` 内部实现。

## 二、契约本身的小问题（不改也能跑，但建议修）

1. **id 示例自相矛盾**：`约定` 说“所有 id 用 `前缀_递增`，如 `r_1`、`m_3`”，但 SSE 示例里
   `"focusNodeId":"n2"` 没有下划线。实现统一用 `n_1` 这种格式；建议把示例改成 `n_2`。
2. **`hello` 事件的 data 形状没定义**。实现：
   - `GET /api/events?room=r_1` → `{"room": {...}, "messages": [...]}`（房间快照 + 历史消息）
   - `GET /api/events`（不带 room）→ `{"rooms": [...], "approvals": [...], "agents": [...]}`
   建议在契约里写死，否则前后端只能互相猜。
3. **“需求详情含 nodes / 房间详情含 messages”没写明字段名**。实现为在对象上加 `nodes` / `messages` 数组
   （保持对象自身字段不变，如 `{"id":"req_1", ..., "nodes":[...]}`）。
4. **SSE 事件的 data 是 payload 本身还是包一层 `{type,payload}` 没写**。实现为 payload 本身
   （`message` 事件 data 即 Message 对象），建议契约补一句。
5. **创建/写操作的状态码没写**。实现统一 `200`（不区分 201），错误统一 `{error:"..."}` + `400/404/405?/413/500`。
   若前端按 `res.ok` 判断则无影响；要严格 REST 可以改成创建返回 201。
6. **关闭会议的返回值之外没定义副作用**。实现：`{ok:true}`，房间 `status` 变 `closed`、
   `knowledgeItems` 存在房间对象上、写 `room.closed` 事件并推 SSE `room`。关闭是幂等的（重复关不重复写事件）。

## 三、实现取舍（契约没写死的地方）

- **状态码/错误**：见上；未知路由返回 404 JSON 而不是 HTML。
- **未知字段**：按契约“未知字段忽略”，body 里的多余字段不报错也不落库。
- **必填校验**：`name/title/text/requirementId/topic?` 等只校验用到的字段；缺了返回 400 和中文错误信息。
- **消息与关闭房间**：不禁止往已关闭的房间发消息（契约没规定，历史保留更稳）；若产品上要禁，加一条 409 即可。
- **时间戳**：毫秒（`Date.now()`），与会话/消息一致。
- **`createdAt` 补充字段**：`Node`/`Room`/`Approval`/`Agent` 在契约对象上多给了 `createdAt`（Approval 还有 `decidedAt`），
  前端可忽略；契约已列出的字段一个不少、类型不变。
- **`focusNodeId` 不校验节点存在性**：白板节点可能已被删/还没同步；只存值。
- **SSE 按房间过滤**：带 `room` 的订阅只收该房间的 `message`/`room`/`approval`（roomId 匹配）事件，
  `agent` 类全局事件不推给房间订阅者；不带 `room` 收全部。每 20s 发 `: ping` 心跳注释行。
- **SSE 连接时房间不存在**：返回 404 JSON（不会建立空连接），避免前端订阅了个不存在的房间还以为连上了。
- **事件命名**：`events.jsonl` 里用 `project.created` / `requirement.created` / `node.created` / `room.created` /
  `room.closed` / `message.created` / `approval.created` / `approval.decided` / `agent.created` / `agent.updated` /
  `agent.say`，事件 payload 带完整对象，为以后“事件重放”留路。
- **快照 vs 事件**：v0.1 用整份 JSON 快照（本地单人，规模小）。设计文档 §17 说最终上 SQLite；
  换成追加型存储时 `_commit` 的“先事件后快照”顺序可以保留。
- **未做重放**：启动只加载 `state.json`，不从 `events.jsonl` 重建；快照损坏时拒绝启动而不是静默重置。
  事件流已按可重放格式写，后续补 replay 不需要改事件结构。
- **并发**：Node 单线程 + 同步写盘，写操作天然串行；本地单人够用。
