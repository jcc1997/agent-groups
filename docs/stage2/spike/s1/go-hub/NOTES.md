# S1 Go hub（spike）

`docs/stage2/spike/s1/go-hub/`：按 [`../CONTRACT.md`](../CONTRACT.md) 实现的最小 hub（Go 版），
用于与 Node 版做运行内存 / 体积 / 启动对比。**spike 代码，不是产品代码，不进 git。**

- 实现日期：2026-12-04
- 环境：macOS arm64（M4 Pro / 24GB）、Go 1.27.1、Node v24.21.0、Docker 29.2.1
- 单文件入口 `main.go`；静态资源 `assets/` 通过 `go:embed` 编译期嵌入；产物是单文件二进制，运行时无外部文件、无语言运行时依赖。
- SQLite 用纯 Go 驱动 `modernc.org/sqlite v1.64.0`，`CGO_ENABLED=0`，可静态编译 + 交叉编译。
- 默认参数对齐 Node 版：`--data-dir ./spike-data`、`--http-port 18080`、`--socket <data-dir>/hub.sock`。

## 构建

```bash
cd docs/stage2/spike/s1/go-hub
./build.sh
# 内部：CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"
# 可用 ARTIFACTS_DIR=... 覆盖产物目录（默认 ../artifacts）
```

产物（构建命令、`go build` 产物，已 strip）：

| 文件 | 字节 | 人类可读 | 格式 |
|---|---:|---:|---|
| `../artifacts/hub-go-darwin-arm64` | 10,352,290 | 9.9 MiB | Mach-O 64-bit arm64 |
| `../artifacts/hub-go-linux-amd64` | 10,903,712 | 10.4 MiB | ELF 64-bit x86-64, **statically linked**, stripped |

- sha256：`d570ca1231d83bda4e07c3f8af0c3395727960efb3f491828958c3223cd1af63`（darwin-arm64）、
  `36187e6e304423549822ec4dbd05b849a3033ebf6729e0bdd7b563b2be8055a2`（linux-amd64）
- 同目录 Node SEA 对照产物约 116 MiB（`hub-node-darwin-arm64`，bench 口径以 bench 报告为准）→ Go 体积约为其 1/12。
- `go build` 全量构建耗时约 13s（首次含依赖编译）；产物本身无依赖，`go mod tidy` 需要网络。

## 冒烟验证

一键：`./smoke.sh all`（本次完整日志见 [`smoke-all.log`](smoke-all.log)，`ALL SMOKE CHECKS PASSED`）。
脚本分组可单独跑：`./smoke.sh native|socket|measure|docker`。

### 1) macOS 原生（darwin/arm64）

`./smoke.sh native` 覆盖：

- 启动打印 `READY http://127.0.0.1:18991`（stdout 一行，格式符合契约）；
- `GET /api/health` → `200 {"ok":true}`；
- `POST /api/messages {"text":"smoke-hello"}` → `201 {"ok":true,"id":1}`；第二条（中文）→ id 2；
- `GET /api/messages?limit=10` → 2 条，id 升序，`ts` 为 ISO8601（`2026-12-04T…Z`）；
- `GET /api/messages?limit=99999` → 200（上限钳制到 1000 不报错）；
- `GET /` → `text/html; charset=utf-8`，返回嵌入的 index.html；
- `GET /assets/app.js` → `text/javascript; charset=utf-8`，返回嵌入的 app.js；
- 未知路径 → `404 {"ok":false}`；
- `GET /api/events` → 收到 `: connected\n\n` + `data: {"topic":"message","id":3}\n\n`，连接保持；
- SQLite WAL 生效（运行中 `spike.db-wal` 存在）；
- 非法参数（`--http-port not-a-number`）、端口冲突均 stderr 报错 + 退出码非 0；
- SIGTERM → 优雅退出、退出码 0，socket 文件被清理；
- 负载下 SIGTERM：2 个 SSE 连接 + 2 个 stub-agent 常驻时发 SIGTERM，退出码 0，所有客户端连接断开、socket 清理
  （另做的一次独立计时：关闭耗时约 80ms）。

### 2) unix socket（JSONL）

`./smoke.sh socket` 覆盖：

- 独立 Node 协议检查脚本：连上后 `hello` → 收到 `{"type":"hello_result","ok":true}`；再发 `ready` → 收到 `{"type":"ready_result","ok":true}`；`deliver_result` 无响应（符合契约）；
- `node ../stub-agent.js --socket …` 起 3 个并发 stub，均完成 hello/ready 后常驻（连接成功且未被断开），SIGTERM 后 stub 退出码 0；
- hub SIGTERM 退出码 0，socket 文件清理。

### 3) Linux amd64 + Docker

`./smoke.sh docker` 覆盖：

- `file` 确认 linux 产物为 `ELF 64-bit LSB executable, x86-64, statically linked, stripped`；
- `docker pull --platform linux/amd64 debian:bookworm-slim`，挂载 `artifacts/` 只读运行
  `/art/hub-go-linux-amd64 --data-dir /tmp/s1-data --http-port 18992 --socket /tmp/s1-data/hub.sock`；
- `docker logs` 出现 `READY http://127.0.0.1:18992`；
- 容器内 `GET /api/health` → `{"ok":true}`；`GET /` → 嵌入页面；
- `docker stop`（SIGTERM）→ 容器退出码 0。

> 注：hub 按契约只绑 `127.0.0.1`，容器内监听的 127.0.0.1 无法用宿主机 `-p` 端口映射访问，
> 因此 health 用 `docker exec <ctr> bash -c '/dev/tcp/127.0.0.1/18992'` 在容器内验证。

### 4) 与 Node 版行为一致性（diff 抽查）

另做了一次 Node/Go 对照（同一套请求打到两个 hub，`ts` 归一化后比较响应）：

- 15 个 HTTP 用例（health、POST 合法/空/非法 body、数字 text、GET limit=10/0/abc/99999、`/`、app.js、404、PUT/DELETE 方法路由）状态码、content-type、body **完全一致**；
- SSE 首两帧（`: connected`、`data: {"topic":"message","id":1}`）**逐字节一致**；
- unix socket hello/ready 应答帧一致。

## 启动时间 / 内存（本机测量）

口径：全新 data-dir 每次 spawn（含建库建表），stdout 读到 `READY` 行耗时；RSS 用 `ps -o rss= -p`，READY 后约 1s 采样。

- 启动 spawn→READY（10 次）：**min 17.6 / median 20.8 / max 24.8 ms**
  - 逐次：17.6, 18.1, 18.6, 18.9, 20.3, 20.8, 21.1, 21.9, 22.6, 24.8 ms
- 空闲 RSS：**约 13.4–13.7 MB**（10 次；另一次 READY+1s 采样 13.9 MB）
- SIGTERM 退出码：10/10 为 0

复现：`./smoke.sh measure`。bench 的正式场景数据见 `../bench/` 与 `../artifacts/bench-results.json`（bench 已跑通 Go 侧：idle 13.6MB / startup 24ms 等）。

## 已知限制与坑

1. **modernc.org/sqlite 的虚拟地址空间很大**：本机空闲时 RSS ~13.5 MB，但 VSZ 可达数百 GB（libc 堆预留），
   这是纯 Go SQLite 的正常现象。bench 按契约只采样 RSS，**不要用 VSZ 判断内存**。
2. **Darwin 产物的动态依赖**：`otool -L` 只列出 macOS 自带系统库（libSystem / libresolv / CoreFoundation / Security），
   无第三方运行时依赖；Linux 产物 `file` 显示 fully static（`CGO_ENABLED=0`，无 cgo）。
3. **SSE 慢客户端会丢帧**：每连接 1024 缓冲，广播为非阻塞投递，缓冲满丢该帧；Node 版同步写不丢。
   10 SSE 连接 + 1000 消息场景下消费足够快，本次冒烟与 bench 未观察到丢帧（脚本无丢帧断言）。
   若要零丢失需做背压/阻塞写（spike 不要求）。
4. **SQLite 单连接**：`SetMaxOpenConns(1)` 刻意对齐 node:sqlite 同步单连接语义，开 WAL + `busy_timeout=5000`；
   高并发写会排队（spike 量级无影响）。
5. **POST body 无大小上限**（与 Node 版一致，spike 不做限制）。
6. `--socket` 父目录不自动创建（与 Node 版一致，失败即 stderr + 非 0）；启动时无条件 unlink 残留 socket 文件（同 Node 版）。
7. `--http-port 0` 时 READY 打印**实际**监听端口（Node 版打印传入的 0）；bench 传固定端口时无差异。
8. Docker 冒烟用 `--platform linux/amd64`（Apple Silicon 上经 Rosetta/QEMU 模拟），只验证启动/接口/SIGTERM，**不用于性能测量**。
9. unix socket 路径受 UDS 长度限制（macOS ~104B / Linux ~108B），临时目录过深会 listen 失败。
10. 未实现 hub→agent 的 `deliver` 帧主动发送（契约标注“bench 可选、不强制”）；收到 `deliver_result` 按契约不响应。
11. 单文件入口指 `main.go`；静态资源必须是真实文件才能被 `go:embed` 嵌入（构建期进二进制，运行时不落地）。
12. 构建需网络拉依赖（产物不需要）；`go.sum` 在目录内。
13. 未提交 git、未改 `mvp/`、`docs/`、node-hub、bench、plugin-form；只在 `go-hub/` 与 `artifacts/hub-go-*` 写入。

## 文件

| 文件 | 说明 |
|---|---|
| `main.go` | 全部实现（HTTP/SSE/SQLite/unix socket/信号/参数） |
| `assets/index.html`、`assets/app.js` | 嵌入静态资源（与 Node 版同内容） |
| `build.sh` | 构建 darwin-arm64 + linux-amd64 到 `../artifacts/` |
| `smoke.sh` | 四组冒烟（native/socket/measure/docker/all） |
| `smoke-all.log` | 本次完整冒烟日志 |
| `go.mod`、`go.sum` | 依赖（modernc.org/sqlite v1.64.0） |
