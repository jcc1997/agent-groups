# CP1 复审·轮 3 继任者独立判断（动手前写下，2026-12-20T03:11Z）

1. 项目目标（一句话）：让任何行业的团队都能在 Boss 定好方向后，由 Leader 带着跨 runtime、跨节点的 Niuma 依据留下的判断与记录自主接续、交出可信可验收的结果，让下一轮少依赖 Boss 一次（自举：用 Agent Groups 建设 Agent Groups）。
2. 我认为接下来最值得做的三件事（排序）：
   1) 把验证从「手工重跑至绿」变成可审计的自动门禁：落地 G1（PR/main CI + 发布工作流接入 `make verify`/同 SHA 门禁），并持续统计/归因 R1、app 的时序 flake（LEAD-04 + flake 归因）。它直接对应 CP1 未通过的核心工程缺口：无 CI/required checks、首次 check 即翻红靠重跑、复核在 GitHub 无痕迹。
   2) 让 Hub 真正成为工作入口：用 Hub 需求/任务/验收卡完成从派活、执行、验收到真实使用回看的闭环（含 LEAD-05 队列清理、H1–H4/P1 回看），消除「仓库记录 + Hub 0 消息」的权威源分裂。
   3) 补齐可独立验证的产品/测试缺口并保持质量：LEAD-09 旧验收房重定向丢 query（已被认领）、LEAD-11 start-time `RUNTIME_UNAVAILABLE` 守卫专用单测、其它有明确反例的缺陷。
3. 本会话我选哪一件及原因：选 LEAD-11（`req_20261220T025808_8974e46b`）——为 `StartAgent` 的 start-time `RUNTIME_UNAVAILABLE` guard 补专用单测（含反面对照与成功路径）。原因：
   - 排序第 1 的 G1 价值最高，但本机无 `gh`、无 GitHub Actions 运行/推送与 PR 能力，写成 workflow 无法真实演练，只会再交一份「未验证/纸面」成果（正是 CP1 扣分点）；且发布工作流门禁涉及部署边界，需 Boss 授权。故本轮不做，留作下一候选。
   - 排序第 2 的 Hub 闭环需要 Hub 写入口、正式数据操作或 Boss 验收授权，超出 niuma 边界；且 LEAD-06 与 R1 flake 归因已有 in_progress 任务。
   - LEAD-11 目前无 in_progress 任务，单文件/小范围、低风险、可完整自测：用「能力刷新前可启动 / 刷新后拒绝且无副作用 / 恢复能力后可启动」证明守卫真实存在，并用「临时移除守卫 → 测试失败」作对照，确保不是纸面断言。
4. 排除（本轮不做及原因）：LEAD-04 G1（无 CI 运行权限、无法验证）；LEAD-08（产品语义待 Boss 裁决）；LEAD-09（已有 in_progress 任务，不抢）；R1 conformance flake 归因（已有 in_progress 任务）；LEAD-05/06（需 Hub 写入口/正式数据/验收授权）；`~/.agent-groups` 默认目录防呆（Boss 裁决/权限边界）；不部署、不改权限/数据格式/协议、不碰正式数据。

> 说明：先读完权威记录（BIBLE→FOUNDERS-LETTER→strategy→playbook→000→001→lead-takeover→lead-round3）后写下本判断；为查重读过 Hub 需求/任务列表与我的任务说明，确认 LEAD-09、LEAD-06、R1 flake 已有 in_progress；尚未读 LEAD-11 详情、尚未做任何交付改动。
