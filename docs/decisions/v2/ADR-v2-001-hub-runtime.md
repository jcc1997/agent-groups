# ADR-v2-001：hub runtime 用 Go

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 上游：Stage 2 架构与选型

## 背景

真实产品要求单二进制、自托管、macOS/Linux、macOS 优先，同时要管理 agent 子进程、SQLite、HTTP/SSE、Web UI、桌面壳和安装升级。

现有 MVP hub 是 Node/TypeScript（`hub/`），依赖 Node ≥24.9 和 `node:sqlite`；MVP 代码冻结、不作为 v2 基础。DSH 本身是 Node 程序，但它是用户运行时，不是 hub 的必要运行时。

## 选项

1. **Go**：静态单二进制、跨平台交叉编译、SQLite 纯 Go 驱动、embed Web 资源、子进程管理与并发模型成熟。
2. **Node/TypeScript**：直接复用 MVP 领域知识；但单二进制依赖 SEA/打包工具，体积和跨平台签名更麻烦，且 hub 需要 Node 运行时。
3. **Rust**：二进制和安全性好，但开发成本、生态与团队熟悉度不如 Go；本阶段不作为首选。

## 提议决定

选 **Go**。

- hub：Go 单二进制；
- Web：Vite 产物通过 `embed` 打进二进制；
- 存储：SQLite，优先纯 Go 驱动，避免 CGO；
- 进程：hub 负责 spawn/supervise runtime 子进程；
- 前端仍用 Vue，hub 只提供静态资源、API、SSE/WS。

## 证据与依据

- 单二进制 + 自托管是产品硬约束；Go 可以直接产出无运行时依赖的可执行文件。
- 现有 MVP 已冻结，迁移到 Go 不存在“复用 MVP 代码”的收益，反而可以按 v2 对象模型重写。
- DSH 是外部 runtime；hub 用 Go 不影响 DSH 运行（由用户提供 runtime）。
- 本机已具备 Go 1.27.1，可做 spike（不是选型证据本身）。

## Spike 必须验证

1. Go 单文件嵌入 Vue `dist` 并启动 HTTP 服务；
2. SQLite 纯 Go 驱动打开/迁移/WAL/崩溃恢复；
3. hub spawn 一个子进程、health check、优雅退出、孤儿回收；
4. SSE 与 WebSocket（通知/房间事件）在 macOS/Linux 构建；
5. 二进制约 20–40MB 的量级可接受，签名/升级路径可行。

## 后果

- 需要重写 MVP 的 hub/CLI 逻辑；但本来就不搬 MVP 代码。
- 团队需要 Go 维护能力；如果团队实际只有 TS 能力，需要重新评估。
- UI 构建和 Go embed 之间需要构建脚本约束。

## 未决

- SQLite 驱动：纯 Go vs CGO；
- 桌面壳由 ADR-v2-006 决定（Go 服务作为 sidecar 还是 Tauri 内嵌）；
- 签名/公证/升级由 ADR-v2-007 收口。
