# Stage 2 技术 ADR 的 MVP 实现基线

- 日期：2026-12-04
- 用途：所有 Stage 2 技术 ADR 必须先对照本文件；不得凭空提出与 MVP 实现无关的“理想方案”。
- 注意：MVP 是**验证产物**，不是完整产品，也不是 v2 功能清单。MVP 没做的功能是预期内的，不是“发现”；ADR 要决定产品需要什么，而不是复刻 MVP 或把 MVP 的缺口当结论。

## 1. 运行时与进程

| 项 | MVP 实际实现 | 证据 |
|---|---|---|
| hub 语言 | Node.js + TypeScript ESM | `package.json`、`hub/main.ts` |
| Node 版本要求 | `>=24.9`；`scripts/run-node.sh` 解析 Node | `package.json`、`scripts/lib/node.sh` |
| HTTP 服务 | Node `http.createServer`，静态资源 + JSON API + SSE | `hub/server.ts` |
| SSE | `/api/events`，bus 订阅，15s ping | `hub/server.ts` |
| hub 进程信号 | SIGINT/SIGTERM 优雅关闭；pid 文件 | `hub/main.ts` |
| 数据目录 | `~/.agent-groups`，`AG_HOME` 可覆盖 | `platform/config.ts` |
| unix socket | hub 监听 `<home>/hub.sock`；agent 插件主动连接 | `platform/runtime-client.ts` |

## 2. agent/runtime 接入

| 项 | MVP 实际实现 | 证据 |
|---|---|---|
| DSH 接入 | Host-only DSH plugin，不是 Web 网关、不是 ACP | `driver/plugin/`、`docs/validation.md` |
| 启动 | 每个 agent 独立 `DSH_HOME` + profile `ag`；detached spawn `dsh --profile ag` | `driver/launch.ts` |
| 通道 | unix socket + JSONL 自定义帧（hello/ready/deliver/tool_call/tool_result/event） | `platform/runtime-client.ts`、`hub/agent-manager.ts` |
| ready | 插件收到 hub `ready_result{ok:true}` 后写 `ready.json`；launcher 等它 | `driver/launch.ts`、`driver/plugin/index.js` |
| 投递 | `deliver` 帧带 `mode: steer|followup`；插件调 `agent.steer()/followup()` | `hub/agent-manager.ts`、`driver/plugin/index.js` |
| 恢复 | 同 `DSH_HOME`/profile/patch 重放，按 `AG_SESSION_ID` resume | `driver/launch.ts`、`docs/validation-recovery.md` |
| 审批 | 插件把工具调用转 hub；审批桥接 | `hub/agent-manager.ts`、`hub/tools.ts` |
| Web 网关 | **已否决**，不作为实现 | `docs/validation.md` |

## 3. 存储

| 项 | MVP 实际实现 | 证据 |
|---|---|---|
| DB | SQLite，`node:sqlite` `DatabaseSync`，WAL | `platform/store.ts` |
| DB 文件 | `<home>/hub.db` | `platform/config.ts` |
| 迁移 | `MIGRATIONS` 数组 + `user_version` | `platform/store.ts` |
| ID | 前缀 + base36 时间 + 随机 hex | `platform/store.ts` |
| 主要实体 | project/requirement/task/room/member/message/thread/agent/todo/delivery/approval/audit... | `platform/store.ts` `ID_PREFIX` |

## 4. 可观测与配置

| 项 | MVP 实际实现 | 证据 |
|---|---|---|
| trace | `Trace` 追加 `trace.jsonl`，密钥字段脱敏 | `platform/trace.ts` |
| HTTP trace | 每个 `/api` 记录 method/path/status/ms | `hub/server.ts` |
| 配置 | `AG_*` 环境变量；无配置文件热加载 | `platform/config.ts` |
| UI | Vue + Vite，构建到 `web/dist`，hub 静态服务 | `web/`、`hub/server.ts` |

## 5. 打包/安装现状（与产品要求的差距）

- 无单二进制：需要用户准备 Node ≥24.9，`scripts/run-node.sh` 启动；
- 无桌面壳：浏览器访问本地 HTTP；
- 无签名/公证/自动更新；
- CLI 为 `cli/ag.ts`，用 Node 运行，不是独立二进制；
- Web 是独立构建产物，hub 从磁盘 `web/dist` 读取。

## 6. 约束 ADR 的结论

- MVP 只证明机制可行，不等于产品完备；ADR 的起点是产品要求，不是 MVP 的未完成项。
- ADR 不能提出“换语言/换协议”而不先解释 MVP 现实验证过什么、为什么现有方案不够。
- 任何替代方案必须提供：迁移成本、与 DSH 插件路径的兼容性、已有验证是否可复用、失效边界。
- 已知不可直接复用的 MVP 选择：Web 网关（已否决）、ACP（无 steer）、单文件 HTML 原型（不是产品代码）。
