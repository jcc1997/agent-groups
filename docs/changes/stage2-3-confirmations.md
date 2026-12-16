# Stage 2 / 3 待老板确认项（一页纸）

- 日期：2026-12-16
- 范围：仅 **Stage 2（架构与选型）** 与 **Stage 3（D1–D8 技术设计）**；Stage 1 原型已无疑问，不在本页。
- **结论：无待拍板项（仅需形式验收）。** ADR-0001–0013 全部已定，CR-003 A–G 已关闭、CR-004 方向已确认；文档已收敛，只差老板签字关闭。
- 另有 2 项**执行口径**请顺带一句话确认（非设计决策，不阻塞 Stage 2/3 关闭；无异议按“建议”执行）。

## 一、顺带确认：2 项执行口径

| # | 事项（背景） | 建议 | 不确认的影响 |
|---|---|---|---|
| 1 | **CR-004 后端 todos 清理排期**：CR-004 写明“待 boss 指定阶段执行”，目前未排入 M6/M7 | 排 **M7 之后、Stage 5 之前**，与 M7 的会议/卡片改造同批清理 | v1 会带 as-built `todos`（一人一待办、`TODO_EXISTS`、`todo.updated`）与“卡片即消息”目标并存的临时态进入 Stage 5 |
| 2 | **旧数据不保留**：D4 §9.9 要求 M7 前确认“旧 meeting / 旧 memory 无需保留”；D4 定旧单 leader 会议不做兼容迁移、`boss_memories` 不自动转 markdown | 确认**不保留、不转换**（Stage 4 未发布，仅 dev 数据，可重建） | 若要保留，M7 前需补一次性转换/迁移，否则按设计默认丢弃 |

## 二、仅需形式验收：逐项打勾即可关闭

- [ ] **Stage 2 关闭**：ADR-0001–0013 已定；ADR-0011 + S4/S5 证据（2026-12-15）；ADR-0012（CR-003）与 ADR-0013（CR-004）已定。
- [ ] **Stage 3 关闭**：D1–D8 的 CR-003 增量已收敛（D1/D2/D3 §13/D4 §9/D5 §14/D6 §15/D7 §14/D8 §17）；D8 设计完成（S4/S5 通过，D7 §13.4）；CR-004 target 已在 D3/D4 标注。
- [ ] 认可 D7 §14.3 的 8 项 CR-003 checklist（site 定义与切换触发、room kinds/成员、全局会议、`agent_sites` + `meeting_participants`、secretary prompt-only residual risk、知识目录权限、D6 §15 测试计划、M6→M7 顺序）。
- [ ] 确认顺序：**M6 分布式 → M7 SECRETARY → Stage 5**；Stage 4 在 M7 完成前不关闭。

**建议**：无异议 → 本轮同时关闭 Stage 2 与 Stage 3（状态标注另改），M6 完成后进 M7。

## 三、不需要再确认（已定 / 已排除）

- ADR-0001–0011、ADR-0012、ADR-0013 均已定，不重开；CR-003 A–G 已关闭；CR-004 方向已确认。
- ADR-0007 的签名 / 分发渠道等发布前事项：已归发布前 checklist（Stage 5），不阻塞设计；S3 安装升级验证随对外前。
- D7 §10 的真机资源、ready-to-use 验收方式、发布前事项：2026-12-09 已确认（ROADMAP 决策日志）。
- 外部阻塞不是决策项：Pi 余额 / 凭据、S5 中 DSH/Codex/Pi 真实模型回合受限 → M7 手工 smoke 补。
- D6 §15 的 M7 E2E 是计划、未运行 → 属 M7 实施验收。
- 其余 M7 实施细节（`role_secretary` / `secretary-duty` 默认选中、白板路径迁移、表数回写、大目录搜索）按 D2 §15.5 / D4 §9.9 在 M7 落定。

依据：[CR-003](CR-003-secretary-role.md) · [CR-004](CR-004-cards-as-messages.md) · [ADR 索引](../stage2/decisions/README.md) · [Stage 2 计划](../stage2/plan.md) · [Stage 3 计划](../stage3/plan.md) · [D7 §13–14](../stage3/D7-review-summary.md)
