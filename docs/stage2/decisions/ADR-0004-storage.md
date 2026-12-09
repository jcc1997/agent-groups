# ADR-0004：存储（提议）

- 日期：2026-12-04 · 状态：**已定（boss，2026-12-07）：继续 SQLite + schema 重做**
- 决策人：boss
- 依据：MVP `platform/store.ts`（SQLite / WAL / migration 已验证）；Stage 1 `16-object-model-and-lifecycle.md`、`18-system-capabilities.md`

## 决策问题

v2 是否继续 SQLite；schema 怎么重做。

## 方案对比

### 方案 A（推荐）：继续 SQLite

- WAL、单文件、事务；MVP 已实测迁移（append-only、事务、user_version、失败回滚）；
- schema 按 Stage 1 对象模型重做：room / message / thread / cursor / draft / board page+block / token reference / attachment / acceptance / audit 等，不沿用 MVP 表；
- 事件表保留（审计 + 重放），业务投影同步维护；
- 附件首版本地目录。

好处：单文件好备份；查询够用；与 hub 语言无关（Node / Go 都可接）。
代价/问题：schema 从零设计；SQLite 并发写受限（单进程 hub 可接受）；附件 / 备份另做。

### 方案 B：文件 + 事件日志 / 嵌入式 KV

- 好处：可读、易备份。
- 问题：查询 / 索引 / 事务要自己实现；房间 / 未读 / 线程查询变重。

## 已确认口径

- 数据目录固定；备份 = 目录；1.0 后向前兼容；
- 平台可选 git 托管（C1）。

## 尚不明确

- 是否把事件表作为唯一审计源；
- 附件 / 工作区是否进备份与 git。

## 需要 spike

不单独立项：SQLite / WAL / 迁移已被 MVP 验证；schema 设计原型进 Stage 3。

## 已随 ADR-0001 确定

- ADR-0001 已定 Go：SQLite 用 Go 驱动；S1 已验证 `modernc.org/sqlite`（CGO_ENABLED=0）可跑，生产选型（pure-Go vs cgo）Stage 3 定。

## 确认规则

你确认"继续 SQLite + schema 重做"即可；实现细节 Stage 3 落。

## 决策

已定（boss，2026-12-07）：继续 SQLite（WAL、单文件），schema 按 Stage 1 对象模型重做，不沿用 MVP 表。

- 驱动：ADR-0001 已定 Go；S1 已验证 `modernc.org/sqlite`（CGO_ENABLED=0）可跑，生产选型（pure-Go vs cgo）Stage 3 定；
- 事件表保留（审计 + 重放），业务投影同步维护；
- 附件首版本地目录；
- 迁移沿用 MVP 机制：append-only、事务、user_version、失败回滚。
