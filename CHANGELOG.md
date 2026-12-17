# Changelog

## v1.0.0 — 2026-12-17

Agent Groups 首个正式版本（tag `v1.0.0`）已于 2026-12-17 发布并部署到 https://43-153-79-19.sslip.io 。主要变化如下；完整里程碑与证据在 [docs/stage5/](docs/stage5/README.md) 与 [ROADMAP.md](ROADMAP.md)，发布摘要见 [docs/release-notes/v1.0.0.md](docs/release-notes/v1.0.0.md)。

### 发布与部署

- **M12 发布流水线 + 公网部署硬化**：GitHub Actions `v*` 流水线（PR gate → Linux 构建 → 版本校验 → SSH 部署）、systemd、Caddy + Let's Encrypt TLS（`43-153-79-19.sslip.io`）、健康版本检查与自动回滚、部署前数据快照；修复反代场景 Host/Origin 守卫（`78f9446`）；新增 `make build-linux` 手工部署辅助；验收证据见 [M12 验收记录](docs/stage5/m12-acceptance.md)。
- **M13 v1 发布**：`v1.0.0` tag + [release notes](docs/release-notes/v1.0.0.md)；生产部署于 `43.153.79.19`，公网 health 返回 `version=v1.0.0`；生产数据从干净初始状态开始（M12 验收探针已清理）。

### 平台与协作

- Hub + Node 架构：单机 Hub 自动拉起本机 Node；独立 Node 可 join / 撤销；WSS、schema 迁移、节点放置与 seq 持久投递/离线 replay。
- 多 runtime：Claude Code、Codex、Pi、DSH、OpenCode（第 5 个）。**OpenCode 已于 M10 完成常驻整改（`c8fbab9`）：per-agent 常驻 `opencode serve --stdio`（v2 HTTP+SSE）；`opencode run` one-shot 路径已删除、不保留 fallback**；标准为 per-agent 常驻 driver。
- M10 收口：OpenCode 常驻 driver 通过真实 2-turn smoke（单常驻 server、同 session、`whoami`/`room_say` MCP、instructions marker、stop→start 恢复）；证据、已知边界与完成判定见 [docs/stage5/m10-closeout.md](docs/stage5/m10-closeout.md)。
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

- M10 首轮 prompt/skill 评测（frame-v0-pilot-subq）收尾：4 valid / 2 timeout；裁决 `inconclusive`（provisional；评测在整改前的 one-shot adapter 上进行，该 adapter 已由 M10 常驻 driver 替换）；boss 决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法。
- **M11 v1 文档重建**：新增 [README](README.md)、[docs/architecture.md](docs/architecture.md)、[docs/collaboration.md](docs/collaboration.md)、[docs/runtime.md](docs/runtime.md)、[docs/glossary.md](docs/glossary.md)、[docs/runtime-integration-standard.md](docs/runtime-integration-standard.md)、[CONTRIBUTING](CONTRIBUTING.md)、[SECURITY](SECURITY.md)、本 CHANGELOG 与 [docs/future](docs/future/README.md)；旧 `mvp/`、`docs/stage1–4/`、`docs/changes/` 清理，`docs/stage-extra/` 迁 `docs/future/`。

## 已知限制

见 [README.md](README.md)「当前状态与已知限制」与 [SECURITY.md](SECURITY.md)。v1.0.0 已发布；M14 自举待 boss 实际开始使用生产实例后启动。
