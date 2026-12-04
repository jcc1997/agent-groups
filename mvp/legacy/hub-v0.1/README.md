# hub — Agent Groups 本地服务

v0.1 的本地 hub：项目 / 需求 / 房间（会议）/ 白板节点 / 消息 / 批准 / 会话，REST + SSE。
**只用 Node 18+ 标准库，没有任何 npm 依赖**（没有 `node_modules`，不需要 `npm install`）。

契约以 `docs/api.md` 为准；契约缺口和扩展端点的说明在 [notes.md](./notes.md)。

## 启动

```bash
node hub/server.js
# 或
cd hub && node server.js
```

默认监听 `http://127.0.0.1:7701`，数据落在 `hub/data/`：

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `PORT` | `7701` | 监听端口 |
| `HOST` | `127.0.0.1` | 监听地址（只跑本机） |
| `HUB_DATA_DIR` | `hub/data` | 数据目录，冒烟脚本用临时目录覆盖 |

首次启动自动创建数据目录；`state.json` 损坏时拒绝启动（避免静默丢数据）。

## 冒烟测试

```bash
bash hub/scripts/smoke.sh
```

起服务（临时数据目录，7701 被占用会自动往后找空闲端口）→ 建项目/需求/节点/房间 →
订阅 SSE → 发消息并断言 `event: message` 实时收到 → 批准 → 关房间并断言 `event: room` →
校验 `state.json` / `events.jsonl` 落盘。全部通过退出 0，失败打印 hub/SSE 日志并退出 1。

## 数据落盘

- `data/state.json`：当前快照（原子写：先写 `.tmp` 再 rename）。
- `data/events.jsonl`：append-only 事件流，每行 `{seq, type, payload, ts}`，`seq` 从 1 递增。
- 顺序固定：**先追加事件 → 再改内存 → 再写快照 → 最后广播 SSE**（见 `store.js` 的 `_commit`）。

## 代码结构

| 文件 | 职责 |
|---|---|
| `server.js` | 进程入口：装配 store/SSE/路由，HTTP 分发，优雅退出 |
| `http.js` | 极小 HTTP 工具：路由匹配、JSON body 读写、CORS、错误响应 |
| `routes.js` | REST 路由表 + 入参校验（契约端点 + 扩展端点） |
| `store.js` | 领域对象与落盘（id 分配、事件追加、快照写入、查询） |
| `sse.js` | SSE 客户端注册、hello 快照、按房间过滤广播、心跳 |
| `errors.js` | 带状态码的 `HttpError` |

## 快速自检

```bash
curl -s http://127.0.0.1:7701/api/health
curl -s -X POST -H 'Content-Type: application/json' -d '{"name":"我的项目"}' http://127.0.0.1:7701/api/projects
curl -sN 'http://127.0.0.1:7701/api/events?room=r_1'   # 订阅一间房实时事件
```

## 与 runtime 层的边界

hub 只负责平台状态与广播，**不直接拉起或驱动 agent 会话**：

- `POST /api/agents/:id/say` 目前只记录 `agent.say` 事件、通过 SSE 推给前端，并返回投递回执；
  真正把话送进会话由 `runtime/` 适配层负责（v0.1 先 mock）。
- 会话状态（running/idle/offline）由运行时通过 `PATCH /api/agents/:id` 上报，hub 不知道真实进程状态。
