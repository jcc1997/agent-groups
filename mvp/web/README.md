# web · 待办 + 直聊

Vue 3.6 RC + Vite + TypeScript，Composition API。没有引入 vue-router，页面用模块级状态 + URL hash 切换。

## 页面

| 页面 | 入口 | 内容 |
|---|---|---|
| 待办 | `#todos`（默认） | 待处理 / 已完成、加载 / 失败 / 空态、真实接口 + mock 回退 |
| 直聊 | `#chat` | leader 直聊列表、消息流、发送、右侧浮窗、空态 |
| 房间页 | `#chat?room=<roomId>` | 会议 / 验收 / 其他房间共用消息视图；验收房间带验收卡片；深链刷新后仍可直达 |

直聊列表只显示 `kind === 'direct'` 的房间，按 `GET /api/rooms` 返回顺序排列，默认选中第一个。房间标题会补上 leader 名字（标题里已经有名字就不重复）。

点待办行：

- **会议 / 验收**：优先用接口返回的 `todo.context.roomId` 直接进房间，不再请求 `GET /api/meetings/:id` / `GET /api/acceptances/:id`；只有 context 缺 `roomId` 时才回退到用 `refId`（`mt_*` / `ac_*`）解析房间。进入验收房间后，验收卡片会按 `context.acceptanceId` 拉验收详情（见下节）。
- **审批**：弹出详情占位（`aria-modal` 对话框），展示 leader、时间、状态、关联记录；审批卡片在后续里程碑接入，不写回 hub。
- **已完成**：会议 / 验收和待办行走同一套跳转逻辑，审批同样弹详情。
- 待办只有三类（会议 / 审批 / 验收）；知会不是待办，leader 直接在直聊房间说。
- mock 待办里的 `refId`（如 `room-meeting-1`）解析不到房间 → 房间页显示「房间 xxx 还没有创建」占位，并保留待办标题，不静默回退到某个真实房间。

## 验收卡片

房间 `kind === 'acceptance'` 时，`web/src/pages/ChatPage.vue` 在消息流上方渲染验收卡片：

1. **找数据**：在 `GET /api/todos` 的结果里找 `kind === 'acceptance'` 且 `context.roomId` 等于当前房间的待办（pending / done 都算，同房间优先未完成、其次最新创建），再用 `context.acceptanceId`（旧 hub 回退 `refId`）请求 `GET /api/acceptances/:id`。
2. **展示**：验收摘要、分支、证据（有才显示）、状态（待裁决 / 已通过 / 已打回）、提交时间；已裁决的卡片额外显示裁决时间与只读结果。
3. **裁决**：`acceptance.status === 'submitted'`（或只有待办且 todo pending）时显示「通过」/「打回」：
   - 「通过」→ `POST /api/acceptances/:id/decide { decision: 'accepted' }`；
   - 「打回」→ 弹出原因输入框（必填）→ `POST /api/acceptances/:id/decide { decision: 'rejected', reason }`；
   - 提交中禁用按钮；成功后直接用返回的 `acceptance` 渲染结果，并刷新房间状态与消息（hub 会写一条老板反馈再关闭验收房间）；失败展示 HTTP 状态 / `error.code` / `error.message` / `error.hint`。
4. **只读**：`accepted` / `rejected` 的卡片不再出现裁决按钮；重交会开新的验收房间。
5. **空态**：找不到验收待办或验收记录被删（404）时只显示空态提示，不报错；其它加载失败才显示带重试的结构化错误。

## 数据接口

| 用途 | 请求 | 说明 |
|---|---|---|
| 房间列表 | `GET /api/rooms` | 前端筛 `kind === 'direct'`；房间页按 id 查全部房间 |
| 成员 | `GET /api/rooms/:id/members` | 用 `role === 'leader'` 取 leader 名字，`role === 'boss'` 判定「自己」 |
| 消息 | `GET /api/rooms/:id/messages?after=<seq>&limit=200` | 首屏 `after=0`；增量按 `after=lastSeq`，按 seq 升序渲染 |
| 发送 | `POST /api/rooms/:id/messages { text }` | 省略 `authorId`，hub 自动用房间里的 boss 成员；成功后追加返回的 message |
| leader 状态 | `GET /api/agents` | 通过成员的 `agentId` 关联，显示空闲 / 忙碌 / 离线 |
| 待办摘要 | `GET /api/todos` | 右侧浮窗显示该 leader 的 pending 待办；`context.roomId` 用于待办行直达房间、验收房间找卡片数据；接口不可用时只留空，不显示 mock |
| 验收详情 | `GET /api/acceptances/:id` | 验收房间卡片：用 `todo.context.acceptanceId` 拉摘要 / 分支 / 证据 / 状态 / 时间 |
| 验收裁决 | `POST /api/acceptances/:id/decide` | body `{ decision: 'accepted' \| 'rejected', reason? }`；成功后刷新房间状态与消息 |
| 实时 | `GET /api/events` | SSE 帧 `{ topic, data }`；只处理 `topic=message` |

失败时展示结构化错误：HTTP 状态、hub 返回的 `error.code` / `error.message` / `error.hint`。发送失败会保留草稿，方便重试。

## 实时与降级

- 优先订阅 `/api/events`，收到本房间的 `topic=message` 就按 `after=lastSeq` 拉增量并合并（按消息 id 去重）。
- SSE 连不上（浏览器没有 `EventSource`、连接报错）时静默降级为 4 秒轮询，页面不报错；顶部胶囊显示「接口数据 · 实时」或「接口数据 · 轮询」。
- 轮询只拉当前房间增量；没有选中房间时不做请求。

## mock 回退

只有待办保留 mock 回退：`GET /api/todos` 返回 404 / 405 / 501 或不可达时，页面用 `web/src/api/mock.ts` 的 `mockTodos()`，并在顶部显示 `MOCK` 提示与重试按钮。

直聊、房间页、成员、消息、发送全部走真实接口，**没有** mock 分支；没有直聊时显示「还没有 leader 直聊」，不会出现 MOCK。

## 命令

```bash
npm run build:web                                  # Vapor 生产构建 -> web/dist
npm run typecheck                                  # tsc --noEmit
bash scripts/run-node.sh web/scripts/capture.mjs   # 起隔离 hub + headless 截图 + 交互断言
```

`capture.mjs` 自己起两个隔离 hub（`AG_HOME` 临时目录、`AG_NO_SPAWN=1`、随机端口），用 `/api/debug/tool` 造真实待办和房间，再验证：

- 待办列表（三类排序、已完成）、会议 / 验收行用 `context.roomId` 直达房间、审批详情占位、空态、501 mock 回退；
- 验收卡片：`context.acceptanceId` 拉详情、待裁决展示摘要 / 分支 / 证据 / 时间、打回弹窗（原因为空禁用、失败结构化错误、成功后写回消息并关房）、通过流程、已裁决只读无按钮；
- 直聊列表、默认选中、消息按 seq 升序、双方气泡；
- 发送写库、刷新后仍在、SSE 自动追加、轮询回退、发送失败结构化错误；
- 没有 leader 直聊的空态。

## 截图（`web/screenshots/`）

- `todos.png`：真实待办（3 类 pending + 3 类已完成）
- `todos-mock.png`：`GET /api/todos` 501 时的 mock 回退
- `todos-empty.png`：待办 / 已完成空态
- `todo-detail.png`：审批详情占位
- `chat.png`：直聊列表 + 消息流 + 浮窗
- `chat-sent.png`：发送后追加到消息流
- `chat-sse.png`：SSE 外部写入自动出现
- `chat-room-2.png`：切换到第二个 leader 直聊
- `chat-send-error.png`：发送失败的结构化错误 + 草稿保留
- `chat-polling.png`：SSE 不可用时降级轮询
- `chat-room-meeting.png`：待办会议行进入的会议房间
- `chat-room-acceptance.png`：待办验收行进入的验收房间（刷新后仍在，带验收卡片）
- `chat-acceptance-card.png`：验收卡片待裁决态（摘要 / 分支 / 证据 / 时间 + 通过 / 打回）
- `chat-acceptance-rejected.png`：打回后只读结果 + 打回原因进消息、房间关闭
- `chat-acceptance-decided.png`：通过后只读结果 + 「验收通过。」反馈
- `chat-acceptance-empty.png`：验收房间里找不到验收记录时的空态（不报错）
- `chat-room-missing.png`：mock 待办指向的房间不存在
- `chat-empty.png`：还没有 leader 直聊

## Vapor

默认开启 Vapor：`vite.config.ts` 给 `@vitejs/plugin-vue` 传 `features: { vapor: true }`，`main.ts` 用 `createVaporApp` 挂载。已用 headless Chrome 验证生产构建下的导航、v-for、v-if、事件、输入、发送、SSE / 轮询。

Vue 3.6 仍是 RC，保留一键回退：

```bash
AG_VAPOR=0 npm run build:web
```

回退构建会把 SFC 编回标准 DOM 模式，`main.ts` 走 `createApp`；同一套 `capture.mjs` 断言在 Vapor 开 / 关两种构建下都通过。

## 未做（后续里程碑）

- 审批卡在消息流里的交互（M5/M6）；当前只有详情占位。
- 房间线程、@ 与引用、白板、改成员等房间能力。
- 项目 / 团队 / 设置页面。
