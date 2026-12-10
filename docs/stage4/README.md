# Stage 4 按里程碑重建

设计依据：[`docs/stage3/D7-review-summary.md`](../stage3/D7-review-summary.md)（D1–D7 已确认）+ ADR-0001–0010。
仓库根目录即产品代码目录（不另起仓库、不建 `app/`）。

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 工程底座：hub 可启动、`/health`、`/meta`、SQLite 迁移、`config.toml`、boss token、MCP endpoint 骨架 | ✅ 2026-12-09 |
| M1 | 引导/设置 + runtime 检测 + agents/rooms/delivery 底座 + DSH 控制面（真实 Host/插件/MCP 已验证；模型回合待凭据手工 smoke） | ✅ 2026-12-09 |
| M2 | 直聊 + 审批/知会卡 + 通知 inbox + SSE（E2E E1/E2/E4 绿） | ✅ 2026-12-09 |
| M3 | 验收闭环（E2E E5 绿：验收房间 + 图 board/approval + 需求关闭） | ✅ 2026-12-09 |
| M4 | 项目/需求/任务/知识库/白板/容器 + Codex/Claude/Pi adapter（DSH/Claude/Codex 真机单回合 smoke PASS；Pi 待凭据） | ✅ 2026-12-09 |
| M5 | 会议 + 自动 git + tmp 输出策略 + SPA 内嵌 + 设置收尾（E2E E6–E10 绿） | ✅ 2026-12-09 |

当前质量门槛：`make test`（单元测试）绿；main 端到端测试 **E1–E10 全绿**（setup/chat/notice/approval/acceptance/tmp 输出/容器/会议/自动 git/重启迁移）→ ready to use。

里程碑记录：

- [M0-engineering-foundation.md](M0-engineering-foundation.md)

## 代码 review 材料（review/）

Stage 4 = 实现 + boss 代码 review。review 导航见 [`review/README.md`](review/README.md)：项目结构/文件覆盖索引、工程架构（含设计 vs 实现偏差）、构建与交付、共享底座、9 个业务域、8 条运行流程、文档与测试覆盖。对应提交 `beedc49`。

## 进程模型变更（2026-12-09，v0.3）

- 取消 adapter 子进程与 `agent-groups adapter` 子命令；进程只剩两类：**hub 进程 + agent 进程**（dsh / codex / claude / pi 本体）。
- codex/claude/pi 的协议 driver 在 hub 进程内（每 agent 一个 goroutine，manager↔driver 走进程内 io.Pipe 帧）；DSH 仍是 hub 内控制面 + dsh 进程内插件。
- 设计披露：D2 v0.3 §1.1/§1.1.1（三方案对比与结论）、ADR-0003 修订记录（含原决策缺口与回退条件）。
- 验证：`go test ./...` 绿、`go test -race ./internal/runtime/...` 绿；E2E E1–E10 全绿；真实 Claude/Codex 单回合经 in-process driver 通过；真实 DSH+插件+HTTP MCP 回归通过。真实 Pi 仍待凭据。

## 已知限制（ready to use 后、Stage 5 前 hardening）

1. 单实例数据目录锁（D1 §5.2）未实现——两个 hub 可同时打开同一数据目录；打包前补启动文件锁。
2. 自动 git 依赖 host 的 `git` 二进制；缺失时只记 status.LastError，不影响业务；仓库无 `git gc`/体积保留策略。
3. tmp 输出目录（7 天/200MB）与 `<data>/logs/{images,execs}` 清理任务未实现；workspace 的 `.git/info/exclude` 写入策略待补。
4. 容器真实 docker 路径只在 fake runner 下验证；mount/clone 语义只记录未实现；exec 无取消/流式；无 docker 时已有 CONTAINER_UNAVAILABLE。
5. 知识库 FTS 搜索新鲜度 = 上次 `kb_index`；kb_write 无后台增量索引（agent 需在批量写后调 kb_index）。
6. MCP 硬化未做：无 30s sync-tool 超时强制、无每 agent QPS 限制；audit_log 覆盖业务操作但非每次工具调用。
7. 4 runtime 真机矩阵未在本轮全跑：DSH 控制面/HTTP MCP、Claude、Codex 真机单回合 PASS；Pi 待凭据；/meta 检测为 PATH 基（缓存 30s）。
8. SSE Last-Event-ID 超出 1024 事件环形缓冲时无显式 resync 信号（前端需补拉消息）；本地单用户风险低。
9. `make build` 才会把 SPA 构建产物复制进 `internal/hub/webdist/files`（已 gitignore）；裸 `go build` 的二进制会返回 503 WEB_NOT_BUILT。
10. token 丢失无 CLI 找回/重置（DB 只存哈希），只能重置数据目录；Stage 5 补 `agent-groups token` 类命令。
11. D5 设计的 OTel trace / turn 记录 / 指标未在 Stage 4 落地（当前排障依赖结构化日志 + DB 状态 + `/meta`），列入 Stage 5 hardening。
