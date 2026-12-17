# Changelog

Agent Groups 尚未发布正式 v1（无 v1 tag / 日期）。以下为当前开发版（2026-12-17）面向用户与贡献者的主要变化；完整里程碑与证据在 [docs/stage5/](docs/stage5/README.md) 与 [ROADMAP.md](ROADMAP.md)。

## Unreleased — v1 开发版（2026-12-17）

### 平台与协作

- Hub + Node 架构：单机 Hub 自动拉起本机 Node；独立 Node 可 join / 撤销；WSS、schema 迁移、节点放置与 seq 持久投递/离线 replay。
- 多 runtime：Claude Code、Codex、Pi、DSH、OpenCode（第 5 个）。**OpenCode 常驻整改进行中（task-121，`serve --stdio`）**；标准为 per-agent 常驻 driver，不接受 one-shot CLI / fallback。
- 协作层：固定 L0（PlatformIntro + CollaborationWorkflow + hardRules + `Terms we use` 术语）+ 可编辑 Persona 模板（**5 内置**，默认 `leader-design-veteran`；copy-on-create）+ Skills（**7 内置**、leader 默认 6、secretary 默认仅 `managing-up`、niuma 无默认）。
- **prompt-v6**：Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。
- 术语表（Frame / Brief / Swarm / Handback / Rollup / Playbook）嵌入固定 L0；`project-playbook` 为第 7 个内置 skill（leader 默认）。
- `knowledge/boss/`：leader + secretary 可读/写/删（旧仅 secretary 可写已废弃）；`managing-up`、（原 `boss-communication`）、`task-framing`（替代 `requirement-design`）落地。
- Secretary 低自主助理 / 文书定位；niuma 不继承 leader 人格或 skills。

### 产品体验

- Web UI：8 步 onboarding、Boss/Leader/Office/Meeting/Acceptance 房间、卡片即消息、审批/验收/裁决、项目/需求/知识库/白板、会议、全局搜索、`@`/skill composer、Settings 11 节。
- 权限与审计：boss/agent token、角色权限、agent config 审计、knowledge 权限、skills 权限。
- 数据：自动 git（文件型数据）、SQLite schema **v9** `persona_templates`、schema 迁移与 checkpoint。
- 工具：**65 个 MCP 工具**（room、agent/worker、task/requirement/acceptance、knowledge/kb/board、meeting、skill、settings 等）。

### 评测与文档

- M10 首轮 prompt/skill 评测（frame-v0-pilot-subq）收尾：4 valid / 2 timeout；裁决 `inconclusive`（provisional；one-shot adapter）；boss 决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法。
- **M11 v1 文档重建**：新增 [README](README.md)、[docs/architecture.md](docs/architecture.md)、[docs/collaboration.md](docs/collaboration.md)、[docs/runtime.md](docs/runtime.md)、[docs/glossary.md](docs/glossary.md)、[docs/runtime-integration-standard.md](docs/runtime-integration-standard.md)、[CONTRIBUTING](CONTRIBUTING.md)、[SECURITY](SECURITY.md)、本 CHANGELOG 与 [docs/future](docs/future/README.md)；旧 `mvp/`、`docs/stage1–4/`、`docs/changes/` 清理，`docs/stage-extra/` 迁 `docs/future/`。

## 已知限制

见 [README.md](README.md)「当前状态与已知限制」与 [SECURITY.md](SECURITY.md)。v1 尚未发布；M12 发布流水线/公网部署硬化、M13 发布、M14 自举未开始。
