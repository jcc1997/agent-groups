# Stage 4 按里程碑重建

设计依据：[`docs/stage3/D7-review-summary.md`](../stage3/D7-review-summary.md)（D1–D7 已确认）+ ADR-0001–0010。
仓库根目录即产品代码目录（不另起仓库、不建 `app/`）。

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 工程底座：hub 可启动、`/health`、`/meta`、SQLite 迁移、`config.toml`、boss token、MCP endpoint 骨架 | ✅ 2026-12-09 |
| M1 | 引导/设置 + DSH 路径首条真实回合（runtime 检测、agents 领域、DSH 插件控制面） | 下一步 |
| M2 | 直聊 + 审批/知会卡 + 通知 inbox | 未开始 |
| M3 | 验收闭环 | 未开始 |
| M4 | 项目/需求/任务/知识库/白板/容器 + Codex/Claude/Pi adapter | 未开始 |
| M5 | 会议 + 细节收尾 | 未开始 |

当前质量门槛：`make test`（单元测试）绿；main 端到端测试（E1–E10）随 M2+ 逐步建立。

里程碑记录：

- [M0-engineering-foundation.md](M0-engineering-foundation.md)
