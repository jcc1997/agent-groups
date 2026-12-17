# Agent Groups

一个人管理一支 AI 团队的自托管平台：你是 **boss**，通过浏览器给 leader 派活、看汇报、做决定；平台把 **Hub（控制面）+ Node（执行面）+ 多种 runtime** 组织在一起，让 leader、secretary 和 niuma 像团队一样协作。数据、日志和自动 git 默认都在本机，不依赖云服务。

> **当前状态**：v1 仍在开发收尾，尚未发布 v1 正式版。里程碑 M8/M9 已完成；M10（OpenCode 常驻整改）进行中；M12 发布流水线与公网部署硬化、M13 发布尚未开始。详见 [ROADMAP.md](ROADMAP.md) 与 [docs/stage5/README.md](docs/stage5/README.md)（内部过程与证据）。

## 它是什么

- **Boss**：在 Web UI 里与 secretary / leader 对话、审批、看验收与知识库，不必盯着 agent 的每一步。
- **团队**：全局 Secretary（低自主助理，做传话、纪要、归档）、多个 Leader（各自带 niuma 团队）、房间（boss / leader / office / meeting / acceptance）。
- **5 个 runtime**：Claude Code、Codex、Pi、DSH、OpenCode，按 agent 选择。
- **可单机也可分布式**：Hub 做控制面；Node 负责执行 agent 进程。单机模式下 Hub 会自动拉起一个本机 Node。
- **可生长的协作指引**：固定 L0（平台介绍 + 协作流程 + 术语 + hardRules）→ 可编辑 Persona 模板 → Skills（含 `project-playbook`，让团队从真实工作长出项目自己的 playbook）。

## 核心概念

| 概念 | 说明 |
|---|---|
| **Room / 房间** | 协作发生的空间：`boss`（秘书）、`leader`（leader 直聊）、`office`（leader 与 niuma 共享）、`meeting`、`acceptance` |
| **Card / 卡片** | 审批、知会、会议请求、验收、裁决等以卡片消息出现在房间时间线（卡片即消息） |
| **Task / Requirement / Acceptance** | 任务、需求与验收；需求只能通过验收关闭，不直接改终态 |
| **Knowledge** | `knowledge/agents/<id>/`（个人）、`knowledge/boss/`（boss 偏好；leader+secretary 读写）、项目知识库（FTS）与白板 |
| **Skill** | 7 个内置 skill（leader 默认 6 个），可按权限自建/编辑；`project-playbook` 用于生长项目 playbook |
| **Persona 模板** | 5 个内置模板（默认 `leader-design-veteran`），创建 leader 时可复制/另存；内置只读 |
| **Node** | 执行节点：per-agent 常驻 runtime driver、工作区、session 与运行时隔离；节点可 join / 撤销 |
| **Glossary** | Agent 共用术语：Frame / Brief / Swarm / Handback / Rollup / Playbook（固定 L0 `Terms we use`，prompt-v6） |

## 快速开始

环境：Go 1.27+、Node 24 + pnpm、git；至少安装并登录/配置一个 runtime（OpenCode 免费模型可免登录）。各 runtime 安装方式见 [docs/runtime.md](docs/runtime.md)。

```bash
make build                              # 构建前端 + Go 单二进制 -> bin/agent-groups
./bin/agent-groups --data-dir ./data    # 启动 Hub（默认子命令 hub）
# 首次启动会打印地址与一次性 token：http://127.0.0.1:4517/?token=agb_xxx
```

1. 打开打印的 URL，按 `/setup` 8 步引导创建秘书、可选首个 leader 与项目；
2. 进入 boss room / leader room 发消息，审批和验收以卡片出现；
3. 左侧导航进入会议、项目、知识库、白板；`/settings` 管理 runtime、数据、提示词与 skills。

没有可用 runtime 时可做界面/流程演示（**仅开发/测试**）：

```bash
AG_E2E_FAKE_RUNTIME=1 ./bin/agent-groups --data-dir ./data
```

## 常用命令

```bash
make build       # 构建前端并内嵌，生成 bin/agent-groups
make test        # go test ./...
make check       # gofmt / go vet / 单元测试 / 前端 typecheck
make e2e         # 构建后跑 Playwright E2E（单 runner）
make run         # 构建后以 ./data 启动
make dev         # Vite HMR + hub 热重载（.dev/data，仅开发）
make dev-hub     # 只起 hub 热重载
./bin/agent-groups version
./bin/agent-groups hub --data-dir <dir> --host 127.0.0.1 --port 4517
```

更完整的安装、配置、节点部署与排障见 [docs/README.md](docs/README.md)。

## 数据与配置

- 数据目录优先级：`--data-dir` > `$AG_HOME` > `~/.agent-groups`；目录 0700、配置/DB 0600。**`~/.agent-groups` 是正式数据目录，不要拿测试数据覆盖它。**
- 关键内容：`config.toml`（唯一配置源）、`hub.db`（SQLite，schema **v9**）、`.git/`（文件型数据自动 commit）、`knowledge/`、`projects/`、`agents/`（token 文件）、`logs/`、`obs/`。
- 自动 git 只覆盖文件型数据；DB 不在 git 中、无备份功能。详见 [docs/guide/operator.md](docs/guide/operator.md)。
- 默认只监听 `127.0.0.1`；不要直接把本机端口暴露公网。公网 TLS / 部署硬化仍在 M12 规划内。

## 文档

| 入口 | 内容 |
|---|---|
| [docs/guide/boss-usage.md](docs/guide/boss-usage.md) | Boss 使用手册：界面、团队、对话、卡片、验收、项目与知识库、设置 |
| [docs/guide/operator.md](docs/guide/operator.md) | 安装、配置、数据目录、token、runtime、自动 git、升级与日志 |
| [docs/guide/deploy.md](docs/guide/deploy.md) | v1 生产部署：43.153.79.19、Caddy TLS、GitHub Actions、备份/回滚与公网 Node 验收 |
| [docs/guide/distributed-node.md](docs/guide/distributed-node.md) | Node 部署、TLS 反代、systemd/launchd、升级与撤销 |
| [docs/guide/troubleshooting.md](docs/guide/troubleshooting.md) | 常见故障与排障入口 |
| [docs/architecture.md](docs/architecture.md) | 系统架构、领域模型、SQLite v9、MCP 65 工具、安全与观测 |
| [docs/collaboration.md](docs/collaboration.md) | 角色层/prompt-v6、Persona 模板、内置 skills 7/6、权限与知识边界 |
| [docs/runtime.md](docs/runtime.md) | 5 个 runtime 矩阵、隔离与现状（含 OpenCode 常驻整改） |
| [docs/glossary.md](docs/glossary.md) | Agent 协作术语（Frame / Brief / Swarm / Handback / Rollup / Playbook） |
| [docs/future/README.md](docs/future/README.md) | 延后能力（容器/镜像交付、能力插件系统） |
| [docs/README.md](docs/README.md) | 完整 v1 文档索引 |

内部过程、里程碑证据与评测归档在 [docs/stage5/README.md](docs/stage5/README.md)（不属于对外主文档）。

## 当前状态与已知限制

- **M9 已通过 boss 审阅**（2026-12-17）：schema v9 `persona_templates`（5 内置模板）；固定 L0 + glossary（Frame / Brief / Swarm / Handback / Rollup / Playbook）；**prompt-v6**（Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族，独立性优先于大小/价格，无则说明+独立证据）；**7 内置 skills / leader 默认 6**；`knowledge/boss/` leader+secretary 读写。
- **M10 进行中**：`project-playbook` 已落为第 7 个内置 skill；首轮 prompt/skill 评测已收尾，裁决 **`inconclusive`**（4 valid / 2 timeout；one-shot adapter provisional；不 promote/reject），boss 已决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法；**OpenCode 常驻整改实现中（task-121，`serve --stdio`）**——只接受 per-agent 常驻 driver，**`opencode run` one-shot 路径删除、不保留 fallback**；完成前不算合规正式接入（标准见 [docs/runtime-integration-standard.md](docs/runtime-integration-standard.md)）；M10 收口条件为常驻 adapter 通过 2-turn smoke。
- **M11**：v1 文档重建与旧过程文档清理已完成（2026-12-17）；**M12** 发布流水线 + 公网部署硬化、**M13** v1 发布、**M14** 自举尚未开始。
- Runtime：Claude Code / Codex / Pi / DSH 符合常驻标准；OpenCode 正在常驻整改（task-121，`serve --stdio`），完成前不算合规正式接入；Pi 真机回合尚未补齐验收。
- 已知边界：token 丢失暂无 CLI 找回/重置；无桌面端/安装包；容器/镜像/exec 不在 v1（见 [docs/future](docs/future/README.md)）；图片上送/富文本 token、boss 全文搜索等后置；无成本统计面板；公网直连 TLS 证书/自动部署硬化尚未完成。
- 许可证：仓库当前**没有 LICENSE 文件**，待 boss 决定；在添加前请勿假定可用许可（见 [CONTRIBUTING.md](CONTRIBUTING.md)）。

## 参与与安全

- 贡献与开发约定：[CONTRIBUTING.md](CONTRIBUTING.md)
- 安全报告与部署安全：[SECURITY.md](SECURITY.md)
- 变更记录：[CHANGELOG.md](CHANGELOG.md)
- 仓库内约定（架构分层、数据目录、runtime 标准）：[AGENTS.md](AGENTS.md)
- 路线与历史：[ROADMAP.md](ROADMAP.md)（Stage 1–4 过程文档已按 M11 清理，历史可从 git 恢复）
