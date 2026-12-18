# Stage 5：v1 发布与持续交付

> **2026-12-18 更新（M14 已开始）**：生产已由 `v1.0.0` 升到 **`v1.0.1-m14fix7`**；旧数据按 Boss 要求清空并保留 requirements；首轮 leader 已在 Hub 执行。本页 M8–M14 初稿中“M14 待开始/未开始”为历史状态；最新自举进度、复核裁决与平台缺陷见 [self-bootstrap-case.md](../engineering/self-bootstrap-case.md)、[leader-work-evaluation.md](../engineering/leader-work-evaluation.md) 与 [improvement-plan.md](../engineering/improvement-plan.md)。

- 状态：**进行中（2026-12-17 启动；Stage 4 已于 2026-12-17 验收通过并关闭）**；目标已确认（2026-12-14）；**M8 完成（2026-12-17）；M9 已通过 boss 审阅（2026-12-17）；M10 完成（工程侧，2026-12-17）；M11 文档重建+清理完成（2026-12-17；lead 已提交 066975b）；M12 完成（2026-12-17）；M13 完成（2026-12-17）：v1.0.0 已发布并部署到 https://43-153-79-19.sslip.io；M14 待开始（未开始；待 boss 实际开始使用生产实例后触发）；Stage 5 仍进行中、boss 验收后关闭**
- **2026-12-17 M14 自举进入实操**：boss 已在生产创建 `Agent Groups` 项目；工程侧交付项目级 `self-hosting`（自举）skill 到生产技能仓库（boss-created，非内置，`defaultSelected=false`；id 由 [project-playbook-skill.md](project-playbook-skill.md) 预留）——见 [self-hosting-skill.md](self-hosting-skill.md)。
- **2026-12-18 M14 首次实操复盘**：boss 实测暴露 3 类严重阻塞（session 跨层残留 / 非 hub 节点 runtime 选项 / leader 权限默认 workspace-write），Stage 4 测试为何没发现、只修阻塞的修复计划见 [m14-bootstrap-blockers.md](m14-bootstrap-blockers.md)。
- 上游：Stage 1–4 已验收关闭（Stage 1–3 2026-12-16；Stage 4 2026-12-17）+ 当前 v1 实现（schema **v9**：M9 `persona_templates`；M6 + M7 + M8 OpenCode runtime）
- 关联：[ROADMAP](../../ROADMAP.md)、Stage 4 验收记录、CR-001/CR-003 等旧过程文档（M11 已清理，git 历史可查）
- **Runtime 接入标准（2026-12-17 boss 确认）**：所有 runtime 必须 **per-agent 常驻 driver**（Claude / Codex / Pi / DSH / OpenCode 均已符合），**不得每 turn spawn 一次 one-shot CLI 作为正式接入**；**OpenCode 常驻整改已于 M10 完成（`c8fbab9`：per-agent `opencode serve --stdio` v2 HTTP+SSE；`opencode run` 路径已删除、不保留 fallback；收口见 [m10-closeout.md](m10-closeout.md)）**。以后新接 runtime 同此标准。见 [runtime-integration-standard.md](runtime-integration-standard.md)。
- 当前进度（2026-12-17）：**M8 完成**——OpenCode 第 5 runtime `82e3ea8`（2 个免费模型真实 smoke PASS；MCP 65 工具、系统提示 marker、同 session 续聊）、prompt 两 bug `0da6929`；gates `make check` 绿 / E2E 29/29 / distributed 63.0s（证据 [opencode-runtime.md](opencode-runtime.md)）。**M9 已通过 boss 审阅（2026-12-17）；审阅反馈已并入；M10 完成（工程侧，2026-12-17）**——M9：schema **v9** `persona_templates`（5 内置人格）、固定 L0（PlatformIntro + CollaborationWorkflow + hardRules + `Terms we use` glossary **prompt-v5**：Frame / Brief / Swarm / Handback / Rollup / Playbook；Swarm=leader 并行打法、Rollup 含持续汇报、Handback 替代 Report；术语表不是 skill）+ 可编辑 persona + 5 层 prompt-preview、内置 skills **6**（`platform-model` / `managing-up` / `team-delivery` / `task-execution` / `task-framing` / `review-practice`；**leader 默认 5**、secretary 默认仅 `managing-up`、niuma 无默认；退役 **5**：`boss-alignment` / `team-roles` / `secretary-duty` / `git-workflow` / `requirement-design`；旧别名 `boss-communication` 清理）、skills 权限矩阵、`knowledge/boss/` leader+secretary 读写、Secretary 低自主定位、niuma 不继承 leader 人格；审阅反馈：`boss-communication`→`managing-up`、`task-framing` 替代 `requirement-design`。最终门禁（lead clean 复跑）：`make check` **PR gate OK**、E2E **32/32 passed**（1.3m）、distributed **F1–F11 ALL PASS 65.1s**、`go test ./... -count=1` 全绿。**审核入口：[m9-review.md](m9-review.md)**（[m9-builtin-personas.md](m9-builtin-personas.md)、[glossary.md](glossary.md)、[managing-up-skill.md](managing-up-skill.md)、[task-framing-skill.md](task-framing-skill.md)、[prompt-skill-candidate-01.md](prompt-skill-candidate-01.md)、[project-playbook-skill.md](project-playbook-skill.md)）。**M10 完成（工程侧，2026-12-17）**（`project-playbook` 已落第 7 内置 / leader 默认 6 → 当前 7 内置 / leader 默认 6；M9 通过时 6/5 为历史快照；prompt-v6）：**prompt-v6**（固定 L0 追加：Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族，独立性优先于大小/价格，无则说明+独立证据）；**M10 首批评测已收尾（2026-12-17，frame-v0-pilot-subq）**：6 尝试 = 4 valid（t3-review、t4-note C0/P）+ 2 t1-ui-bar timeout（ITT）；judge = fresh DeepSeek `deepseek-v4.1-flash`（不同家族）4/4 blind inputs → t3-review 偏好 C0、t4-note 负控制偏好 P、t1 无数据、primary Δ0 → **裁决 `inconclusive`（provisional；one-shot adapter；不 promote/reject）**；详见 [report.md](evals/frame-v0-pilot-subq/report.md)。**boss 决定不再投入 prompt/skill 深度测评，Frame v0 留档为可选方法，后续以真实使用反馈为准**。**OpenCode 常驻整改完成（`c8fbab9`：per-agent `opencode serve --stdio` v2 HTTP+SSE；`opencode run` 路径已删除、不保留 fallback）**（[runtime 接入标准](../runtime-integration-standard.md)；真实 2-turn smoke PASS，收口见 [m10-closeout.md](m10-closeout.md)）；M10 收口条件已满足、**M10 完成（工程侧）**；M11 文档重建+清理完成（2026-12-17；lead 已提交 066975b）；**M12 完成（2026-12-17；[m12-acceptance.md](m12-acceptance.md)）；M13 完成（2026-12-17）：v1.0.0 已发布并部署到 https://43-153-79-19.sslip.io**；M14 待开始（未开始；待 boss 实际开始使用生产实例后触发）；Stage 5 仍进行中、boss 验收后关闭。

## 0.0 启动与 Stage 4 遗留（2026-12-17）

**2026-12-17 boss 验收通过 Stage 4 并关闭；Stage 5 启动。** boss 决定：

> OK，stage4 先通过。后续小问题我们通过 stage5 开始自举完成

- 上游：Stage 1–3（2026-12-16）与 Stage 4（2026-12-17）均已验收关闭；旧过程文档已按 M11 清理（git 历史可查）。
- **Stage 5 第一优先 / 工作流（按 M8–M14，见 §0.1）**：**M8 完成（2026-12-17）**（评测底座 + OpenCode 第 5 runtime；证据 [opencode-runtime.md](opencode-runtime.md)）→ **M9 已通过 boss 审阅（2026-12-17）；审阅反馈并入（managing-up / task-framing / glossary prompt-v5）**（审核包 [m9-review.md](m9-review.md)）→ **M10 完成（工程侧，2026-12-17；`project-playbook` 已落第 7 内置 / leader 默认 6；当前 7 内置 / 默认 6，M9 通过时 6/5 为历史快照；prompt-v6）**：**prompt-v6**（Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族，独立性优先于大小/价格，无则说明+独立证据）；**首批评测已收尾：`inconclusive`（4 valid/2 timeout；judge t3 C0 偏好、t4 P 偏好；primary Δ0；provisional；one-shot adapter；不 promote/reject）；boss 决定暂停 prompt/skill 深度测评，Frame v0 留档可选（[report](evals/frame-v0-pilot-subq/report.md)）**；**OpenCode 常驻整改完成（`c8fbab9`：per-agent `opencode serve --stdio` v2 HTTP+SSE；`opencode run` 路径已删除、不保留 fallback；真实 2-turn smoke PASS；收口 [m10-closeout.md](m10-closeout.md)）**（[runtime 标准](../runtime-integration-standard.md)）；M10 收口条件已满足、M10 完成（工程侧）→ M11 文档重建/清理（完成 2026-12-17）→ **M12 完成（2026-12-17；[m12-acceptance.md](m12-acceptance.md)）** → **M13 完成（2026-12-17）：v1.0.0 已发布并部署到 https://43-153-79-19.sslip.io（[release notes](../release-notes/v1.0.0.md)）** → **M14 待开始（未开始；boss 实际开始使用生产实例后触发；工程侧自举 skill 尚未交付；真实迭代由 boss 操作）**。Stage 5 仍进行中、boss 验收后关闭。旧 [role-layer-guidance.md](role-layer-guidance.md) 已作废（历史参考）；当前 5 内置人格/7 内置 skills（leader 默认 6）/术语表见 [m9-review.md](m9-review.md)、[glossary.md](glossary.md)。

### Stage 4 遗留清单（随 Stage 4 验收接受；由 Stage 5 自举/发布处理，均未声称已修复）

1. **公网直连 WSS/TLS 证书验证与部署硬化**：真实证书签发/续期、安装器/升级回滚、token 轮换、备份/HA（当前 TLS 反代/守护进程为 [`distributed-node.md`](../guide/distributed-node.md) 示例；2026-12-17 跨机补验经 SSH 反向隧道，不等于公网直连 TLS 证书验证）；
2. **远程 tmp 跨机传输**；
3. **跨机真实模型 / 跨机 F6–F8 故障注入**（跨机补验用 fake runtime；F12 仅本机 Claude）；
4. **E2E 单 runner 偶发 SQLite 并发/快照锁**：`08-autogit` 曾 1 次 `database is locked (517)`（HTTP 500 INTERNAL），立即复跑 29/29 passed；并发两个 runner 时亦偶发 busy——后续硬化项，**未修复**；
5. **真实 runtime 覆盖**：F12 仅 Claude；Codex/DSH/Pi 真实 Node smoke、真实模型 UI 走查未做（Pi 外部阻塞）；
6. **旧 23 篇 review 文档未逐篇重写**（已按 M11 清理，基线以 as-built/证据为准）；
7. **角色层与项目层指引**：旧 [`role-layer-guidance.md`](role-layer-guidance.md) 草稿已作废（历史参考）；**M9 已通过 boss 审阅（2026-12-17）；审阅反馈并入；M10 完成（工程侧，2026-12-17，含 OpenCode 常驻整改收口）**（审核包：[m9-review.md](m9-review.md)；5 内置人格/术语表 glossary prompt-v6（M9 时 prompt-v5）/权限见该包；M9 时 6 内置 skills、leader 默认 5）；**项目层生长 skill** 已由 M10 落地（[project-playbook-skill.md](project-playbook-skill.md)，第 7 内置；当前 7 内置 / leader 默认 6）；
8. 其它后置：项目/知识 boss 全文搜索（Cmd+K 知识全文）、图片/消息富文本 token 后端契约；`cancel` 帧 harness 未单独断言；`agents.node_id` 仍 nullable。

> 以上不是已完成事项，也不是 Stage 4 的阻塞项；Stage 4 已验收关闭，Stage 5 按上述工作流逐项推进。

### Stage 4 遗留归属（2026-12-17）

| Stage 4 遗留 | 归属 |
|---|---|
| 公网直连 WSS/TLS 证书验证与部署硬化 | **M12** |
| 真实 runtime 覆盖（OpenCode / Codex / DSH / Pi、真实模型 UI 走查） | **M8 / M10** |
| E2E 偶发 SQLite 锁 / 稳定性 | **M8 / M12**（视需要） |
| 旧 23 篇 review 与旧过程文档 | **M11** |
| 角色层 prompt/skills、项目层生长 skill | **M9 / M10**（旧 `role-layer-guidance` 已作废） |
| 远程 tmp 跨机传输、跨机 F6–F8、Cmd+K 知识全文、图片/富文本 token、`cancel` harness 等非发布阻塞项 | **M14 / 自举 backlog** |

## 0.1 Stage 5 里程碑（M8–M14，2026-12-17 boss 确认）

> 2026-12-17 boss 确认 Stage 5 继续，并给出两点调整：**M9 角色层落地时先给 boss 看**；**M14 自举是 boss 实际开始使用生产实例时才启动**——工程侧交付一个自举 skill 给 Agent Groups 项目团队，真实迭代由 boss 操作，不由 lead 代跑。Frame 依据：[prompt-skill-frame.md](prompt-skill-frame.md)（`frame-v0` 已冻结）；分层设计稿：[prompt-layers-design.md](prompt-layers-design.md)（设计稿，M9 已按方案实现并通过 boss 审阅；见 [m9-review.md](m9-review.md)）；M9 候选示例：[prompt-skill-candidate-01.md](prompt-skill-candidate-01.md)（中文对照示例）；**M9 审核包：[m9-review.md](m9-review.md)**（M9 快照：5 内置人格/6 内置 skills（leader 默认 5；managing-up / task-framing）/权限/glossary prompt-v5（M9 快照；当前 prompt-v6）/验证；含审阅反馈 addendum）、[glossary.md](glossary.md)（v1，2026-12-17 boss 已确认；prompt-v5）。**M9 已通过 boss 审阅（2026-12-17）；M10 完成（工程侧，2026-12-17）；当前 7 内置 / leader 默认 6（`project-playbook` 已落；M9 时 6/5 为快照）；M12/M13 完成（2026-12-17）；M14 待开始（未开始）**。

| 里程碑 | 内容 | 退出 / 交付标准 | 状态 | 依赖 / gate |
|---|---|---|---|---|
| **M8 评测底座 + OpenCode runtime** | Frame v0 已冻结；prompt 分层设计稿；修复 Secretary 角色层 / niuma 继承 leader prompt 两 bug（已提交 `0da6929`）；**接入 OpenCode 第 5 runtime**（adapter / 注册 / 检测 / Node 能力 / Manager / UI；提交 `82e3ea8`）；**真实免费模型 smoke 2 个 PASS**：`opencode/deepseek-v4.1-flash-free`（turn1 whoami/room_say，stop→start 同 session 召回 marker）与 `opencode/big-pickle`；MCP 65 工具、系统提示 instructions marker 生效；Frame eval harness 骨架 | OpenCode 免费模型真实链路通过；bugfix / 回归绿；Frame / 设计冻结；**最终门禁（lead 合并后 HEAD 复跑）：`make check` 绿、E2E 29/29、distributed F1–F11 ALL PASS 63.0s** | **完成（2026-12-17）**；证据：[opencode-runtime.md](opencode-runtime.md) | — |
| **M9 角色层落地** | 固定 L0 `PlatformIntro` + `CollaborationWorkflow` + `hardRules` + `Terms we use` glossary（**prompt-v5**：Frame / Brief / Swarm / Handback / Rollup / Playbook）→ 可编辑 Persona 模板（**5 内置**：`leader-design-veteran`[default] / `leader-eng-pragmatic` / `leader-product-delivery` / `secretary-default` / `niuma-default`；schema **v9** `persona_templates`；custom boss CRUD、copy-on-create + provenance、`"none"` 基线；prompt-preview 5 层）；移除 `RoleCommon` / 旧 `role_*` 注入；Secretary 低自主助理 / 文书定位；niuma 不继承 leader 人格；内置 skills **6**（`platform-model` / `managing-up` / `team-delivery` / `task-execution` / `task-framing` / `review-practice`；**leader 默认 5**、secretary 默认仅 `managing-up`、niuma 无默认；退役 **5**：`boss-alignment` / `team-roles` / `secretary-duty` / `git-workflow` / `requirement-design`；旧别名 `boss-communication` 清理）；skills 权限矩阵 + `knowledge/boss/` leader+secretary 读写；UI 模板选择/保存、Settings 06 固定层预览、Prompt Preview | 实现+验证完成；审阅反馈并入（managing-up / task-framing / glossary prompt-v5）；最终门禁：`make check` PR gate OK、E2E **32/32 passed**（1.3m）、distributed **F1–F11 ALL PASS 65.1s**、go test 全绿；**boss 审阅通过（2026-12-17）** | **已通过 boss 审阅（2026-12-17）；反馈并入**；审核包：[m9-review.md](m9-review.md)（结论/已确认） | M8 已完成；**boss 审阅通过 → M10 完成（工程侧，2026-12-17）** |
| **M10 角色层实测 + 项目层生长 skill** | **`project-playbook` 已落为第 7 个内置 skill（leader 默认 6；当前 7 内置 / leader 默认 6；M9 通过时 6/5 为历史快照）**；**prompt-v6**（2026-12-17）：固定 L0 追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）；**M10 首批评测已收尾（frame-v0-pilot-subq）**：6 尝试 = 4 valid + 2 timeout（ITT）；judge 不同家族 4/4 blind inputs → t3 C0 偏好、t4 P 偏好、primary Δ0 → **`inconclusive`（provisional；one-shot adapter；不 promote/reject）**；详见 [report.md](evals/frame-v0-pilot-subq/report.md)；**boss 决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法**，后续以真实使用反馈为准；**OpenCode 常驻整改完成（`c8fbab9`：per-agent `opencode serve --stdio` v2 HTTP+SSE；`opencode run` 路径已删除、不保留 fallback；真实 2-turn smoke PASS）**（[runtime 标准](../runtime-integration-standard.md)；收口见 [m10-closeout.md](m10-closeout.md)） | `project-playbook` 已交付（seed/默认已落；H1+正文 568 词）；首批评测已收尾 inconclusive；**M10 收口条件 = 常驻 adapter 通过 2-turn smoke 已满足**；收口记录 [m10-closeout.md](m10-closeout.md) | **完成（工程侧，2026-12-17）**；project-playbook 已落；首批评测收尾 inconclusive、暂停深评；OpenCode 常驻整改完成；收口见 [m10-closeout.md](m10-closeout.md) | M9 已通过（2026-12-17）；M8 eval harness 已完成；M11 文档重建+清理完成（2026-12-17；`066975b`）；**M12/M13 完成（2026-12-17）；M14 待开始（未开始）** |
| **M11 v1 文档重建 + 旧过程文档清理** | 新文档骨架；迁移有价值内容；确认无引用后删除 `mvp/`、`docs/stage1–4/`、`docs/changes/`、旧 review / 原型等 | 新文档完整、可对外；旧过程文档清理完成（无引用） | **文档重建+清理完成（2026-12-17；lead 已提交 066975b）**；见 [docs/README.md](../README.md) | 可在 M9/M10 期间并行；删除前确认无代码 / 构建引用 |
| **M12 发布流水线 + 公网部署硬化** | GitHub Actions `v*` 校验 / 构建 / SSH 部署 43.153.79.19 / systemd / 健康版本 / 备份回滚；公网域名 + 受信 TLS 证书 / 自动续期 + 反代（WSS/MCP/SSE）；真实公网直连 Node 验收；token 轮换 / 运维硬化；不碰 22/80/22067/22070 | 流水线可重复执行；公网 TLS 真实可用；公网直连 Node 验收通过；运维硬化项落地 | **完成（2026-12-17）**：GitHub Actions `v*` 流水线、Caddy Let's Encrypt TLS、systemd、备份/手工回滚/自动回滚、公网直连 Node（WSS）/SSE/MCP 全验收；关键修复 `78f9446`（公网 Host/Origin guard）、`4075109`（OpenCode crash fixture 竞态）；验收记录 [m12-acceptance.md](m12-acceptance.md)；生产 `https://43-153-79-19.sslip.io` | 依赖 M11 文档（部署 guide）与 M8/M9 稳定实现（已满足） |
| **M13 v1 发布** | 切 `v1` tag、release notes / changelog；生产部署到 43.153.79.19（真实 data dir）；生产验证 / 回滚状态；发布目标达成 | `v1` tag + release notes；生产部署验证通过且可回滚；发布目标达成 | **完成（2026-12-17）**：`v1.0.0` tag + GitHub Release、[release notes](../release-notes/v1.0.0.md)；生产部署验证通过、可回滚；**v1.0.0 已发布并部署到 https://43-153-79-19.sslip.io** | 依赖 M12 流水线与公网部署硬化（已完成） |
| **M14 自举启动（boss 实际操作）** | **在 boss 实际开始使用生产实例时启动；不由 lead 自动执行真实迭代**。工程侧交付一个**自举 skill**（给生产实例中的 Agent Groups 项目团队用；引导团队按自己商定的流程推进自举，不预置具体开发流程/playbook）；boss 在项目中完成真实迭代（选 Stage4 遗留 / 下一改进 → 开发 → 评审 / 验收 → 合并 → 打 tag → 流水线部署回同一实例），并把流程沉淀进项目知识 / skills | 自举 skill 交付；boss 在项目中完成真实迭代并把流程沉淀进项目知识 / skills；**boss 验收后 Stage 5 关闭** | **待开始（未开始）**：待 boss 实际开始使用生产实例后触发；工程侧自举 skill 尚未交付 | 依赖 M13 v1 发布（已完成）+ **boss 实际开始使用**；不自动触发 |

## 核心目标

- v1 必须包含 **SECRETARY**（CR-003，M7）：全局唯一秘书、boss room、多 leader 会议、site、自由知识目录；

把 Agent Groups 从“开发过程项目”整理为可发布、可持续开发、可对外介绍的 v1 开源产品：

1. **移除 v1 开发过程文档**：MVP、原型、Stage1–4 过程文档、review 文档不再作为仓库主线；
2. **按 v1 实现重新规划文档**：README、架构、流程图、使用/部署/运维、贡献指南、变更日志、License 等，面向持续开发和对外介绍；
3. **实际部署到 43.153.79.19**：GitHub Actions 打 tag 自动构建/测试/部署到该机器；
4. **自举迭代**：生产实例中创建 Agent Groups 项目，用 Agent Groups 自己规划、开发、验收、上线；项目流程由团队自己商定，不写死在平台里。
5. **补上 how agent group up 指引**：角色层（secretary / leader / niuma）的 prompt 与 skills，以及引导项目长出自己 playbook / skills 的 skill（不预置项目方法论）。

## 0. How agent group up 指引（两层）

平台只提供协作基础设施（room / 知识 / 记忆 / 工具等），**不规定、不内置项目怎么协作**；但“怎么协作”本身要作为指引交付，分两层：

1. **角色层（平台提供的 prompt / skills）**：每个角色是谁、该做什么、不该做什么、上下级怎么沟通。
   - **Secretary**：帮助 boss 使用 Hub，按 boss 指示做传话和文书工作（如会议纪要、知识归档等）；没有决定权和自主性，不替 boss 做主；
   - **Leader**：项目的 owner；有自己的判断和审美（代码审美、设计审美），主动给建议、表达倾向、必要时反驳，有想法、有质量标尺；
   - **Niuma**：纪律化的执行者；按 leader 分配和上下级沟通规范，一板一眼完成任务并给证据。
2. **项目层（不预置，用 skill 引导生长）**：平台**不提前说明**某个项目应该有什么流程或 playbook，也**不内置**某类项目的例子。提供一个引导生长的 skill：让团队在真实工作里观察、商议、试用，把有效的做法沉淀成项目 skill / 知识，再按结果修订或淘汰，随项目目标与领域演进。

平台不提供也不强制代码 / 仓库管理；这类具体流程如果有，也由 leader / 项目团队自己定义并执行。角色层用默认 prompt / skill 提供，项目层由项目知识 / skills 承载（leader 可用 `skill_*` 维护自己创建的 skills）。

角色层当前状态：M9 已通过 boss 审阅（2026-12-17），M10 完成（工程侧，2026-12-17；OpenCode 常驻整改收口见 [m10-closeout.md](m10-closeout.md)）（见 [m9-review.md](m9-review.md)、[glossary.md](glossary.md)）；依据 [prompt-skill-frame.md](prompt-skill-frame.md)（`frame-v0` 已冻结）、[prompt-layers-design.md](prompt-layers-design.md)（设计稿，M9 已按方案实现）；旧 [role-layer-guidance.md](role-layer-guidance.md) 已作废（历史参考）。

## 1. 文档清理与重建

### 1.1 删除范围（v1 cutover 时）

- `mvp/`（MVP 冻结资产）；
- `docs/stage1/`（含 Vue 原型、过程需求）；
- `docs/stage2/`（ADR/spike 过程）；
- `docs/stage3/`（D1–D8 过程设计）；
- `docs/stage4/`（里程碑/review/remediation）；
- `docs/changes/`（变更过程）；
- 仓库内不再保留“按 stage 组织”的过程文档。

### 1.2 新文档结构（v1）

```text
README.md                 产品介绍 / 快速开始 / 架构概览 / 链接
ARCHITECTURE.md           Hub/Node/Agent、房间/团队、数据与执行边界
docs/
  guide/                  安装、部署、使用、运维、升级
  flows/                  核心流程图（setup、对话、团队、Node、delivery、休眠）
  reference/              配置、API、MCP tools、数据目录、错误码
  contributing/           开发环境、代码结构、测试、发布流程
  changelog/              版本与迁移
LICENSE / NOTICE / SECURITY.md
```

- 所有流程用 Mermaid 或 SVG，面向长期维护；
- 不保留“阶段/里程碑/评审”叙述；
- 对外介绍与内部开发共用，避免两套文档。

### 1.3 迁移规则

- 先建新文档，再删旧文档；
- 删除前确认没有代码/构建引用旧文档；
- 旧文档在 git 历史中可追溯，不做归档目录；
- v1 tag 之后仓库主线只保留新文档。

## 1.4 v1 范围外

- 容器 / 镜像 / exec 能力 **不属于 v1**，已迁至 [docs/future](../future/README.md)；v1 新文档不包含该能力。

## 2. 发布与部署

- 远程主机：`43.153.79.19`（SSH config `cloud`）；
- GitHub Actions：
  - tag `v*` 触发；
  - build hub/node Linux 二进制 + web 嵌入；
  - `make check` / flow tests；
  - 通过 SSH 部署到远程主机，重启 systemd 服务；
  - 部署后健康检查与版本校验；
- Hub 远程部署；Node 可本机/远程接入；
- 部署目录/端口/备份/回滚策略写入 `docs/guide/deploy.md`；
- 不在 CI 中触碰现有 Multica 服务；隔离端口/目录。

## 3. 自举迭代

v1 上线后：

1. 生产 Hub 中创建项目「Agent Groups」；
2. 项目团队自己商定管理流程，leader 自己组织执行（平台不预置、不强制）；
3. boss 验收、合并、打 tag、自动部署；
4. 下一轮迭代继续用同一生产实例；
5. 开发过程本身只保留工程产物（issue/MR/changelog），不写回过程文档。

## 4. 执行顺序

1. ~~完成 Stage4 M6（Hub–Node）并验收~~ ✅ 已完成：Stage 4 已于 2026-12-17 验收通过并关闭（含 M6、M7、Stage 4 重构）；
2. 建新文档骨架，迁移仍有价值的内容（→ **M11**）；
3. 补齐 how agent group up 指引（固定层/协作流程 + 可编辑人格/模板/skills + 引导项目层生长的 skill）（→ **M9 / M10**；M9 先给 boss 看）；
4. 删除旧过程文档（→ **M11**）；
5. 配 GitHub Actions + 远程部署与公网 TLS 硬化（→ **M12**）；
6. v1 发布（→ **M13**）；
7. 自举迭代（→ **M14**：boss 实际开始使用时启动；工程侧交付自举 skill，真实迭代由 boss 操作）。

## 5. 退出标准

- v1 文档完整、可对外、可持续开发；
- how agent group up 指引已补齐：角色层 prompt / skills + 引导项目层生长的 skill，且不含平台预置的项目流程或代码 / 仓库管理；
- 旧过程文档全部移除；
- tag 部署流水线可重复执行；
- 43.153.79.19 上 Hub 正常，Node 可接入；
- 生产实例中完成一次“用 Agent Groups 开发 Agent Groups”的闭环（**M14，由 boss 实际操作**）。
- M8–M14 按 §0.1 推进：**M8 完成（2026-12-17）；M9 已通过 boss 审阅（2026-12-17）；M10 完成（工程侧，2026-12-17；`project-playbook` 已落第 7 内置；首批评测收尾 inconclusive、暂停深评；OpenCode 常驻整改完成 `c8fbab9`，真实 2-turn smoke PASS，收口见 [m10-closeout.md](m10-closeout.md)）；M11 文档重建+清理完成（2026-12-17；lead 已提交 066975b）；M12 完成（2026-12-17；[m12-acceptance.md](m12-acceptance.md)）；M13 完成（2026-12-17）：v1.0.0 已发布并部署到 https://43-153-79-19.sslip.io；M14 待开始（未开始；待 boss 实际开始使用生产实例后触发；工程侧自举 skill 尚未交付）**；**Stage 5 仍进行中、boss 验收后关闭**。
