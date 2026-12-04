# ADR-0010：数据目录 / 备份 / 迁移（提议）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)

## 需要你拍板

**备份/迁移首版做到什么程度？**

建议：保持 `~/.agent-groups` 目录结构；提供手动 `backup/restore/export`；迁移事务化；不做自动定时备份。

## 参考

MVP 验证证据见 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](../../../mvp/docs/mvp-final/decisions/MVP-BASELINE.md)；本 ADR 只记录 Stage 2 决策，不复述 MVP 实现。

## 目标

- 数据可备份、可恢复、可迁移；
- 升级失败不能悄悄破坏数据；
- 用户能理解哪些目录不能手改。

## 提议

- 保持固定目录 + SQLite；新增 `backup`/`restore`/`export` 命令；
- 备份前做一致性快照（DB checkpoint + 文件清单）；
- schema 迁移事务化，失败回滚并保留旧 DB；
- 版本兼容策略：1.0 后只向前兼容，破坏性变更需显式迁移工具；
- 不默认上传云端。

## Spike 必须验证

1. 在线备份（WAL checkpoint）与恢复；
2. 大目录/附件/工作区的增量备份；
3. 迁移失败回滚；
4. 旧版本数据在新版本启动；
5. 备份文件校验与恢复演练。

## 未决

- 备份格式（目录/压缩包）；
- 是否支持自动定时备份；
- 工作区/容器数据是否进备份；
- 恢复时的 token/凭据处理。
