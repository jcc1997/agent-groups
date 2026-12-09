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
