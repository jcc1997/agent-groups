# ADR-0010：hub runtime 选型（未决）

- 日期：2026-12-04 · 状态：未决（待 spike + boss 确认）
- 先读：[MVP 技术基线](MVP-BASELINE.md)

## 需要你拍板

**hub 用 Node/TypeScript 继续，还是用 Go/Rust 重写？**

- Node：复用 MVP 领域代码/测试，最快；风险是单二进制与分发。
- Go：单二进制和进程管理更自然；需要重写 hub。
- Rust：收益不确定，成本最高。

建议：先做 Node 单二进制 spike；如果 Node SEA 不能接受，再迁 Go。不要在没有打包证据前直接重写。

## MVP 实现事实

- hub 是 Node.js + TypeScript ESM，Node `>=24.9`；
- 使用 Node `http` 提供 JSON API、静态资源和 SSE；
- 使用 Node `node:sqlite`（`DatabaseSync`，WAL）持久化；
- 通过 unix socket 与 DSH Host-only 插件通信；
- 启动/停止由 `hub/main.ts` 管理，`scripts/run-node.sh` 解析 Node；
- 没有单二进制、没有桌面壳、没有签名/自动更新。

证据：`package.json`、`hub/main.ts`、`hub/server.ts`、`platform/store.ts`、`platform/runtime-client.ts`、`scripts/run-node.sh`。

## 选项（必须对照 MVP）

1. **继续 Node/TypeScript**
   - 直接复用 MVP 的领域模型、SQLite、SSE、DSH 插件链路和测试；
   - 风险：单二进制/SES 打包、Node 运行时依赖、跨平台签名更重；当前 Node 版本要求较高。
2. **Go**
   - 静态单二进制、跨平台、进程管理成熟；
   - 但 SQLite 驱动、DSH 插件/socket 协议、SSE、Web 嵌入都要重写；MVP 领域实现不能直接复用。
3. **Rust**
   - 二进制/安全性好；迁移成本最高，团队熟悉度未知。

## 当前状态

不预设选 Go。先做 spike 对比 Node 打包 vs Go 重写的实际成本，再决定。

## Spike 必须验证

1. Node 方案：SEA/打包方案能否产出可接受体积的单文件，SQLite/静态资源/子进程是否正常；
2. Go 方案：最小 hub 能否复刻 unix socket 帧协议、SQLite、SSE、DSH 插件握手；
3. 两条方案各自对 MVP 领域测试的复用程度；
4. macOS 签名/公证、Linux 分发、升级路径；
5. 启动时间、内存、二进制体积。

## 未决

- hub 语言；
- 单二进制打包方案；
- 是否继续使用 Node `node:sqlite`；
- 桌面壳与 hub 进程关系（见 ADR-0015）。
