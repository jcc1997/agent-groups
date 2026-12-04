# web/ — Agent Groups 前端

从 `prototype/index.html` 派生，把假数据换成 hub 的真实 REST + SSE。
**纯静态**：没有构建、没有前端框架、没有 npm 依赖，直接打开 `index.html` 就能跑。

设计基线：`prototype/index.html`（视觉/交互照它）；接口契约：`docs/api.md`；
切片范围：`docs/plan-v0.1.md`。

---

## 1. 怎么打开

### A. 接真 hub（正式用法）

```bash
node hub/server.js                 # 默认 http://127.0.0.1:7701
open web/index.html                # 双击 / open / 拖进浏览器都行
```

页面默认请求 `http://127.0.0.1:7701`。hub 在别的地址/端口时用 query 覆盖：

```
web/index.html?api=http://127.0.0.1:7702
```

> 页面是 `file://` 打开的，跨域请求之所以能成，是因为 hub 按契约把 CORS 放开到 `*`。
> 如果以后 hub 收紧 CORS，把 `web/` 用任意静态服务器托管到同源即可（前端不用改）。

### B. hub 没起来：用本地 mock 自测

`web/mock-api.js` 是一个**真的本地 HTTP 服务**（Node 标准库，无依赖），按 `docs/api.md` 实现全部端点，
并额外把 `web/` 静态托管在 `/`：

```bash
node web/mock-api.js               # 127.0.0.1:7701（--port 7702 换端口）
open http://127.0.0.1:7701/        # 或者照样直接打开 web/index.html
```

mock 的数据在内存里，重启即重置。它会模拟 leader 收到消息后 ~650ms 回一句并带 `focusNodeId`，
用于验证「1 秒内出现」和「画布飘过去」。

> 为什么不用 `?mock=1` 在页面里打桩：真 HTTP + 真 SSE + 真 CORS 能保证**正式代码路径**
> 与线上完全一致，不存在「mock 能跑、真 hub 不行」的偏差。
> 页面里没有任何 mock 分支；正式代码只认 REST + EventSource。

### C. 什么都不起

直接打开 `web/index.html`：顶部会出现明确的离线提示，页面显示空态/上一次缓存的数据，不会白屏。

---

## 2. 文件

| 文件 | 说明 |
|---|---|
| `index.html` | 六视图 + 弹窗的 DOM 骨架，只引 `style.css` / `app.js` |
| `style.css` | 原型 CSS 原样搬过来 + 离线条/空态/表单/toast/移动端补充 |
| `app.js` | 全部逻辑：REST 客户端、SSE、本地缓存、hash 路由、六视图渲染、无限画布 |
| `mock-api.js` | 本地 mock hub（`node web/mock-api.js`），只在自测时用 |
| `test/e2e.js` | 真 Chrome（CDP）端到端自测脚本，详见第 6 节 |
| `test/screenshots/` | 自测产出的截图（桌面/手机/离线） |

---

## 3. 视图与数据来源

| 视图 | 数据来源 |
|---|---|
| 待办 | `GET /api/rooms` + `GET /api/approvals`（hub 扩展端点；拿不到则退回 SSE `hello` 快照）+ `GET /api/projects` / `.../requirements` / `.../requirements/:id` |
| 会议 | `GET /api/rooms/:id`（含 messages）、`GET /api/requirements/:id`（nodes=画布）；`EventSource /api/events?room=<id>` |
| 批准 | 批准对象来自列表/hello 快照；对话走 `GET /api/rooms/:id`；决定走 `POST /api/approvals/:id` |
| 验收 | v0.1 契约里没有 acceptance 对象 → 保留视图与布局，显示空态（不造假数据） |
| 人员 | `GET /api/agents`；接管申请取 `kind=claim` 的 pending 批准；新增走 `POST /api/agents` |
| 项目 | `GET /api/projects` → `GET /api/projects/:id/requirements` → `GET /api/requirements/:id`；新建项目/需求、开会分别走契约的 POST |

### 实时链路（会议）

1. 进入房间：`GET /api/rooms/:id` 拿历史消息 + `EventSource /api/events?room=<id>` 订阅。
2. 发消息：`POST /api/rooms/:id/messages`（`{from:"你", role:"you", text, focusNodeId:null}`）。
3. 收到 SSE `message` 事件 → 按 id 去重后追加到对话流（POST 响应也走同一条去重路径，所以不依赖
   hub 一定给回声）。
4. 消息带 `focusNodeId` → 等节点渲染后调用原型的 `centerOn()` 平滑把画布飘过去，并闪一下节点。
5. 消息里的锚点按钮（↗ 节点标题）点一下也走同一个 `centerOn()`。
6. 结束会议：`POST /api/rooms/:id/close`，`knowledgeItems` 由画板节点生成候选、可勾选/编辑，成功后回待办。

### 契约缺口与扩展端点

`docs/api.md` 没有房间/批准的列表入口，前端按下面的顺序取数据（严格按契约也能跑）：

1. 优先用 hub 扩展端点：`GET /api/rooms`、`GET /api/approvals`（见 `hub/notes.md`）。
2. 端点 404/405 时退回契约内的 `hello` 快照（`GET /api/events` 的 `hello` data 里读
   `{rooms, approvals, agents}` / 房间连接里读 `{room, messages}`）。
3. 允许的扩展写入：`PATCH /api/requirements/:id`（新建需求时挂 leader），拿不到就忽略。
4. 额外监听 SSE `approval` 事件（hub 扩展）；没有该事件也不影响功能。

---

## 4. 离线 / 降级行为

- 首屏用 `localStorage` 的上一次成功快照先渲染出来（key 按 API 地址隔离）。
- 任何拉取/写操作网络失败 → 顶部固定一条提示：`离线 · 连不上 hub（<地址>）。显示的是 X 前缓存的上一份数据。`
  并带「重试 / 立即重连」按钮。
- SSE 断线：EventSource 自动重连；顶部提示改为 `离线 · 与 hub 的连接断了 …`，重连成功后自动 `syncAll()` 并隐藏。
- 写字失败（发消息/批准/结束会议）不会清空页面，只 toast 报错并保留输入。
- 没有缓存又连不上：显示明确空态（不是白屏），并提示可以用 `node web/mock-api.js` 先看效果。
- 所有渲染都有 try/catch，单个渲染异常不会导致整页空白。

---

## 5. 交互细节（与原型一致的部分）

- 左侧 rail：待办 / 项目 / 人员；移动端隐藏，靠页面内返回箭头。
- 会议：左对话、右无限画布；拖拽平移、`⌘/Ctrl + 滚轮` 以指针为中心缩放、底部 `−/＋/适配`。
- 窄屏（≤900px）：白板变底部抽屉，点右上「▤」抽上来；对话/画布和桌面看到的是同一份数据。
- 待办卡片按类型整卡底色区分（会议蓝 / 批准黄 / 验收绿），右上角类型标。
- 接管申请（`kind=claim`）不占待办，显示在「人员」页顶部（和原型一致）。
- hash 路由，可深链：`#todo`、`#meeting/<roomId>`、`#approval/<approvalId>`、`#accept/<id>`、
  `#leaders`、`#projects/<projectId>/<requirementId>`。

---

## 6. 自测

`test/e2e.js` 会自己起服务、起 headless Chrome、用 CDP 真点真输，跑完出截图。
需要本机有 Google Chrome（或 `CHROME_BIN=/path/to/chrome`）。

```bash
# 对着 mock 跑
node --experimental-websocket web/test/e2e.js

# 对着真 hub 跑（会起 hub/server.js、用 /tmp 临时数据目录、自动 seed 一份数据）
node --experimental-websocket web/test/e2e.js --server=hub

# 空库首跑：空 hub → 新增 leader → 新建项目/需求 → 开会 → 发消息 → 结束会议
node --experimental-websocket web/test/first-run.js
```

e2e 两种模式各 **52 项检查全部通过**；`first-run.js`（空库、真 hub）**15 项全部通过**。覆盖：

- 待办：真实 REST 渲染 2 条（1 会议 + 1 越界批准）、不显示离线提示、非白屏
- 会议：标题/项目/leader、6 条历史消息、4 个画布节点、画布 fit、4 个锚点
- 发消息：自己的消息 <1s 出现（实测 ~85ms）；外部写入经 SSE 实时追加（实测 ~95ms）
- `focusNodeId` 驱动画布 `centerOn`（transform 变化）；点锚点跳回节点
- 结束会议：弹窗候选 = 画板节点；勾选/编辑后 `POST /close`；`knowledgeItems` 真的落到 hub；回待办
- 批准：对话、`POST /api/approvals/:id {granted}` 生效、从待办消失
- 项目下钻：3 项目 → 需求 → 画布节点；从页面「开一场会」→ `POST /api/rooms` → 进新会场
- 人员：分组、接管申请、确认接管后消失
- 验收：视图存在 + 空态 + 不放按钮（契约未定）
- 手机 390×844：对话可见、白板抽屉抽上来
- 离线：杀掉 hub 后顶部出现提示且数据保留；重载后仍显示缓存；清空缓存重载也不白屏
- 页面无未捕获异常 / 无 console.error
- **空库首跑**（first-run.js）：空态 → 新增 leader → 新建项目 → 新建需求（含挂 leader）→ 开一场会 →
  空画布发消息（<1s）→ 结束会议提交 knowledgeItems → 回待办，hub 侧数据逐条核对

截图在 `test/screenshots/`：`01-todo`、`02-meeting`、`03-meeting-after-message`、`04-close-meeting`、
`05-approval`、`06-projects`、`07-project-detail`、`08b-new-room`、`08-leaders`、`08c-accept-empty`、
`09-mobile-meeting`、`10-mobile-board`、`11-offline`、`12-offline-reload-cached`、`13-offline-no-cache`、
`14-first-run-empty`、`15-first-run-leader`、`16-first-run-project`、`17-first-run-meeting`、`18-first-run-closed`。

---

## 7. 假设与待确认

1. **消息方向约定**：用户消息发 `{from:"你", role:"you"}`；leader 用 `role:"leader"`，其余 `role:"member"`。
   渲染时按 `role` 分 `you / leader / 其他` 三档。已与 hub 实现确认不做枚举校验。
2. **结束会议的 knowledgeItems 从哪来**：契约只规定要提交字符串数组，没规定 leader 如何提案。
   前端暂定「画板节点的标题+正文」作为候选，用户可勾掉/改写后提交。如果以后 leader 通过接口提案，
   换成接口数据即可（`openCloseModal()` 一处）。
3. **「结束会议」是一个显式按钮**：`docs/design.md` §6 说「没有散会按钮，你开口说结束」；
   但 v0.1 任务要求前端能调 `POST /api/rooms/:id/close`，所以放在会议头部（浅色按钮）。
   若产品要严格遵循设计，可改成由「你说结束」触发同一条流程。
4. **验收**：`docs/api.md` v0.1 没有 acceptance 对象，hub 也不实现。视图/布局按原型保留，
   显示空态；没有通过/打回接口，所以不放按钮。若将来 `hello` 里带 `acceptances`，视图能兼容渲染。
5. **未知字段一律忽略**；id 按 `前缀_递增` 处理（`n_1` 而不是契约示例里的 `n2`，已与 hub 对齐）。
6. **画布节点**：位置/宽度用 `Node.x/y/w`；`kind` 已知值（问题/立场/证据/收敛 及英文等价）映射成标签和底色，
   未知 `kind` 原样显示。`body` 里的 ``` 代码块会渲染成 `<pre>`。
7. **消息时间**：`ts` 是毫秒；同一天显示 `HH:mm`，否则 `MM-DD HH:mm`。
8. **移动端**：沿用原型的白板抽屉；没有实现双指缩放（原型也只有滚轮/按钮缩放）。
9. **待办排序**：会议在上、批准在下；同类按最近活动/创建时间倒序。挂着的批准关联房间不再重复显示为会议。
10. **写权限**：整个实现只在 `web/` 下，未改 `hub/`、`runtime/`、`docs/`、`prototype/`。
