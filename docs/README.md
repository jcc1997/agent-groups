# 文档目录

使用文档 + 按 stage 组织的设计/交付文档：

- [`guide/`](guide/operator.md)：使用与运维（boss 使用手册 / 安装运维 / 排障）
- [`stage1/`](stage1/README.md)：产品定义、交互规范、Vue 原型（已验收关闭，2026-12-16）
- [`stage2/`](stage2/plan.md)：架构与选型计划、当前 ADR（ADR-0001–0013；已验收关闭，2026-12-16）
- [`stage3/`](stage3/README.md)：Stage 3 技术方案与工程架构设计（D1–D8 已验收关闭，2026-12-16）
- [`stage4/`](stage4/README.md)：Stage 4 按里程碑重建（**已验收关闭，2026-12-17**；M0–M5 + Stage 4 重构（M7 SECRETARY + CR-004 + 前端还原）+ M6.3b–M6.7，schema v8；E2E 29/29、distributed F1–F11 本地/远程 ALL PASS、F12 真实 Claude PASS、跨机 C1–C5 ALL PASS）；验收记录见 [`stage4/acceptance.md`](stage4/acceptance.md)；代码 review 材料见 [`stage4/review/`](stage4/review/README.md)
- [`changes/`](changes/README.md)：跨 stage 变更请求（CR-001–004）
- [`stage5/`](stage5/README.md)：v1 发布与持续交付（**进行中，2026-12-17 启动**；**M8 完成**：[OpenCode 第 5 runtime](stage5/opencode-runtime.md) + 免费模型真实 smoke；**M9 已通过 boss 审阅（2026-12-17）；M10 进行中（2026-12-17 开始）**——schema v9、5 内置人格、glossary **prompt-v6**（M9 时 prompt-v5；当前 v6 加 trust/cross-family reviewer；Frame / Brief / Swarm / Handback / Rollup / Playbook）、**当前 7 内置 skills（leader 默认 6；`project-playbook` 已落；M9 时 6/5）**；`managing-up` / `task-framing` 替代 `requirement-design` /权限、`knowledge/boss/` leader+secretary 读写；最终门禁 make check OK / E2E 32/32 / distributed 65.1s / Go tests 全绿；审核包 [m9-review](stage5/m9-review.md)、[m9-builtin-personas](stage5/m9-builtin-personas.md)、[glossary](stage5/glossary.md)、[managing-up](stage5/managing-up-skill.md)、[task-framing](stage5/task-framing-skill.md)、[project-playbook](stage5/project-playbook-skill.md)；M10 进行中（首批评测收尾 inconclusive、暂停深评；OpenCode 常驻整改进行中；M10 未完成）、M11–M14 后续；[report](stage5/evals/frame-v0-pilot-subq/report.md)、[runtime 标准](stage5/runtime-integration-standard.md)；含 §0.1 里程碑与 Stage 4 遗留归属）
- [`stage-extra/`](stage-extra/README.md)：延后能力（容器/镜像交付、能力插件研究；不属于 v1）

阶段进度和 handoff 见根目录 [`ROADMAP.md`](../ROADMAP.md)。

MVP 文档在 [`../mvp/docs/`](../mvp/docs/README.md)，不属于当前产品文档。
