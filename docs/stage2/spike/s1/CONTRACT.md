# S1 Spike 最小 hub 契约

目的：在同一套最小行为上比较 Node 与 Go 两个 hub 的**运行内存**、单二进制打包、启动、体积。
两边实现必须行为一致，否则数据不可比。

## CLI

```
<binary> --data-dir <dir> --http-port <port> --socket <path>
```

- 启动成功后 stdout 打印一行 `READY http://127.0.0.1:<port>` 并 flush；
- 之后常驻，收到 SIGTERM 优雅退出（退出码 0）；
- 参数非法或端口/socket 失败：stderr 打错误、退出码非 0。

## HTTP

| 方法 | 路径 | 行为 |
|---|---|---|
| GET | `/api/health` | `200 {"ok":true}` |
| GET | `/api/messages?limit=N` | `200 {"messages":[{"id":1,"text":"...","ts":"..."}]}`，limit 默认 100、上限 1000，按 id 升序 |
| POST | `/api/messages` | body `{"text":"..."}` → `201 {"ok":true,"id":<int>}`，写入 SQLite |
| GET | `/api/events` | SSE：`text/event-stream`；连接先发 `: connected\n\n`；每新增一条消息广播 `data: {"topic":"message","id":<id>}\n\n`；每 15s 心跳 `: ping\n\n`；保持连接 |
| GET | `/` | 返回嵌入的 `index.html`（`text/html`） |
| GET | `/assets/app.js` | 返回嵌入的 `app.js`（`text/javascript`） |
| 其他 | — | `404 {"ok":false}` |

## SQLite

- 文件：`<data-dir>/spike.db`；`PRAGMA journal_mode=WAL`；
- 表：`messages(id INTEGER PRIMARY KEY AUTOINCREMENT, text TEXT NOT NULL, ts TEXT NOT NULL)`；
- 启动时建表（IF NOT EXISTS），三个 API 都走 SQLite。

## Unix socket（JSONL，每行一个 JSON）

监听 `--socket`。支持的帧：

| 方向 | 帧 | 响应 |
|---|---|---|
| 客户端 → hub | `{"type":"hello","agentId":"a1","protocol":1}` | `{"type":"hello_result","ok":true}` |
| 客户端 → hub | `{"type":"ready","agentId":"a1","sessionId":"s1"}` | `{"type":"ready_result","ok":true}` |
| 客户端 → hub | `{"type":"deliver_result","requestId":"x","ok":true}` | 无 |
| hub → 客户端 | `{"type":"deliver","requestId":"x","text":"..."}` | 客户端回 deliver_result（bench 可选，不强制） |

- 多个连接同时存在；hub 维护连接数即可；
- 断线要清理连接状态；SIGTERM 关闭监听。

## 静态资源

- `index.html` + `assets/app.js` 必须**嵌入二进制**（Node SEA assets / Go `go:embed`），运行时不依赖外部文件；
- `index.html` 里通过 `/assets/app.js` 引用脚本。

## 构建要求

- macOS arm64：可运行的单文件二进制；
- Linux amd64：可构建；能至少启动并响应 `/api/health`；
- 不要求预装语言运行时（Node 用 SEA；Go 静态编译）。

## 测量口径（bench 用）

- `ps -o rss= -p <pid>`（单位 KB）采样，转 MB；
- 场景：idle / 1 stub agent / 3 stub agents / 10 SSE 连接 / 1000 条消息写入 / 混合峰值；
- 同时记录：启动时间（spawn → READY）、二进制体积、空闲 CPU。

## 边界

- 这是 spike：不写产品功能、不改 `mvp/`、不把代码当产品基础；
- 只写各自目录：`docs/stage2/spike/s1/{node-hub,go-hub,bench,plugin-form,artifacts}`；
- 产物不进 git（二进制/blob/临时数据目录）。

## 已有环境

- macOS arm64（M4 Pro，24GB），Node v24.21.0，Go 1.27.1，Docker，网络可用；
- `dsh 0.2.2-rc.5` 在 `~/.local/bin/dsh`（S1 不启动真实 agent，用 stub；插件形态单独验）。
