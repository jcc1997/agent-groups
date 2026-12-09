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
