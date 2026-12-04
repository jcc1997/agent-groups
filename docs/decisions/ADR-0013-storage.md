# ADR-0013：存储（提议：继续 SQLite）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](MVP-BASELINE.md)

## 需要你拍板

**v2 是否继续 SQLite？**

建议继续 SQLite，按新对象模型重做 schema；不把 MVP 的表结构当产品 schema。

## MVP 实现事实

- 单文件 SQLite：`<AG_HOME>/hub.db`（默认 `~/.agent-groups/hub.db`）；
- 驱动：Node `node:sqlite` `DatabaseSync`；
- WAL、`user_version` 迁移、事务、索引；
- 已有 10 版迁移，覆盖 project/requirement/task/room/member/message/thread/cursor/agent/todo/delivery/approval/acceptance/image/container/worktree/audit/workspace_repo/subscription/meeting/boss_memory/agent_health/curator_job 等表；
- ID 为 `前缀_时间base36+随机hex`；时间戳 ISO-8601 UTC。

证据：`platform/store.ts`、`platform/config.ts`、`docs/decisions/ADR-0005-persistence.md`。

## 选项

1. **继续 SQLite**（推荐）
   - 单文件、事务、WAL、查询能力足够；MVP 已验证迁移/写入；
   - 与 hub 语言无关（Node/Go 都可接 SQLite）。
2. 文件 + 事件日志
   - 易备份、可读；但查询/索引/事务需要自己实现，房间/线程/未读查询会变重。
3. 嵌入式 KV
   - 读写简单；复杂查询和关系约束不适合当前对象模型。

## 提议

- 新实现继续 SQLite，但 schema 按新对象模型重做，不直接沿用 MVP 表；
- 迁移只追加、事务执行、失败回滚；
- 事件/审计与业务投影分开；
- 草稿、thread、board node、token reference、attachment 必须进入 schema 设计。

## Spike 必须验证

1. 目标 hub 语言下的 SQLite 驱动/WAL/迁移；
2. 房间、线程、未读、草稿、白板节点引用的查询；
3. 事件追加 + 投影的一致性与崩溃恢复；
4. 备份/恢复和 schema 升级；
5. 单文件锁与并发写行为。

## 未决

- 驱动与 hub 语言绑定；
- 是否保留事件表作为审计/重放；
- 附件文件存目录还是对象存储（首版本地目录）。
