# Agent Groups

[从愿景到自举 · Bible](BIBLE.md) · 新 Leader 从这里接手。

一个人管理一支 AI 团队的自托管平台：你是 **boss**，通过浏览器给 leader 派活、看汇报、做决定；平台把 **Hub（控制面）+ Node（执行面）+ 多种 runtime** 组织在一起，让 leader、secretary 和 niuma 像团队一样协作。数据、日志和自动 git 默认都在本机，不依赖云服务。

> **当前状态**：生产已部署 **`v1.0.1-m14fix13`（2026-12-19）**，地址 `https://43-153-79-19.sslip.io`；此前 `v1.0.0` 于 2026-12-17 发布。M8–M13 已完成；**M14 自举已开始（2026-12-18，首轮 leader 正在执行）**。已上线 node 内置 keep-awake、delivery auto-drain、node-local tool output、SQLite 517 修复；生产旧 leader/聊天已清理并保留 requirements。详见 [CHANGELOG.md](CHANGELOG.md)、[自举工作模式案例](docs/engineering/self-bootstrap-case.md)、[Leader 工作评价 Frame](docs/engineering/leader-work-evaluation.md)；历史过程资料见 [docs/history.md](docs/history.md)。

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
| **Glossary** | Agent 共用术语：Frame / Brief / Swarm / Handback / Rollup / Playbook（固定 L0 `Terms we use`，prompt-v8） |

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
make check       # gofmt / go vet / Go 全测 / 前端 typecheck / Web 单测（64 tests）/ preview 脚本回归（PR gate）
make test-web    # 仅 Web Vitest 单测（G3 起已含于 make check）
make test-preview  # 仅 deploy/preview/preview.sh 回归（本地 stub；LEAD-20261220-07 起已含于 make check）
make test-contract   # G2 架构边界 + R1 runtime conformance ×3 + A1 验收契约
make test-race   # Node + runtime -race
make test-distributed  # 构建后跑 F1–F11 分布式严格模式
make e2e         # 构建后跑 45 个 Playwright 测试（含 E1 隔离；单 runner）
make verify      # 完整本地回归：check → contract → race → distributed → e2e（同一 SHA）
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
- 默认只监听 `127.0.0.1`；不要直接把本机端口暴露公网。v1 生产部署由 Caddy 做 TLS 反代（见 [docs/guide/deploy.md](docs/guide/deploy.md)）；本机开发仍用 loopback。

## 文档

| 入口 | 内容 |
|---|---|
| [docs/guide/boss-usage.md](docs/guide/boss-usage.md) | Boss 使用手册：界面、团队、对话、卡片、验收、项目与知识库、设置 |
| [docs/guide/operator.md](docs/guide/operator.md) | 安装、配置、数据目录、token、runtime、自动 git、升级与日志 |
| [docs/guide/deploy.md](docs/guide/deploy.md) | v1 生产部署：43.153.79.19、Caddy TLS、GitHub Actions、备份/回滚与公网 Node 验收 |
| [docs/guide/distributed-node.md](docs/guide/distributed-node.md) | Node 部署、TLS 反代、systemd/launchd、升级与撤销 |
| [docs/guide/node-keep-awake.md](docs/guide/node-keep-awake.md) | macOS Node 内置 keep-awake（`caffeinate -i -s -w <pid>`）与验证 |
| [docs/guide/troubleshooting.md](docs/guide/troubleshooting.md) | 常见故障与排障入口 |
| [docs/engineering/playbook.md](docs/engineering/playbook.md) | 项目运行手册：Frame / Brief / Handback / Rollup、合并与发布门禁 |
| [docs/engineering/ci.md](docs/engineering/ci.md) | 本地验证入口（check / test-web / test-preview / test-contract / test-race / test-distributed / e2e / verify）：覆盖、依赖、耗时、跳过语义；G1 自动 CI 仍待做 |
| [docs/engineering/leader-work-evaluation.md](docs/engineering/leader-work-evaluation.md) | 如何判断 Hub 上 leader 是否在期望中、归因规则与首轮观察 |
| [docs/engineering/improvement-plan.md](docs/engineering/improvement-plan.md) | 整改计划、2026-12-18 执行状态与 follow-ups |
| [docs/engineering/self-bootstrap-case.md](docs/engineering/self-bootstrap-case.md) | 自举工作模式案例、平台缺陷清单与复核裁决 |
| [docs/architecture.md](docs/architecture.md) | 系统架构、领域模型、SQLite v9、MCP 69 工具、安全与观测 |
| [docs/collaboration.md](docs/collaboration.md) | 角色层/prompt-v8、Persona 模板、内置 skills 7/6、权限与知识边界 |
| [docs/runtime.md](docs/runtime.md) | 5 个 runtime 矩阵、隔离与现状（OpenCode 常驻整改已完成） |
| [docs/glossary.md](docs/glossary.md) | Agent 协作术语（Frame / Brief / Swarm / Handback / Rollup / Playbook） |
| [docs/future/README.md](docs/future/README.md) | 延后能力（容器/镜像交付、能力插件系统） |
| [docs/README.md](docs/README.md) | 完整 v1 文档索引 |

历史里程碑、审阅与评测归档已移出当前工作树（Git 历史仍可查，见 [docs/history.md](docs/history.md)）；当前操作文档以本页与 [docs/README.md](docs/README.md) 为准。

## 当前状态与已知限制

- **当前生产（2026-12-19）**：`v1.0.1-m14fix13`，Hub 与 VM/Jinchao-Mac 节点已更新；旧数据清空并保留 requirements（28 条）；**M14 自举已开始**，首轮 leader 正在 Hub 执行。复核裁决/平台缺陷/清理记录见 [self-bootstrap-case.md](docs/engineering/self-bootstrap-case.md) 与 [leader-work-evaluation.md](docs/engineering/leader-work-evaluation.md)。
- Runtime：Claude Code / Codex / Pi / DSH / OpenCode 均已接入 per-agent 常驻 driver（OpenCode 于 M10 完成常驻整改，`opencode serve --stdio`，`opencode run` 路径已删除、不保留 fallback）；Pi 真机回合尚未补齐验收。
- 已知边界：token 丢失暂无 CLI 找回/重置；无桌面端/安装包；容器/镜像/exec 不在 v1（见 [docs/future](docs/future/README.md)）；图片上送/富文本 token、boss 全文搜索等后置；无成本统计面板；OpenCode 规则层已有真实 v2.6.0 测试，**真实 Mac 的 `permission.asked→reply→ReadTool`、own-tmp 读取与 symlink 拒绝仍待真机验收**；node-local tmp 默认按写触发 7 天/200 MiB/512 dirs 清理、单帧上限 4 MiB、旧节点需升级；G3 本地验证入口已落地（`make check` 含 `pnpm test:unit`，`make verify` 串联 check → contract → race → distributed → E2E，见 [docs/engineering/ci.md](docs/engineering/ci.md)），但仍无 PR/main 自动 CI（G1 待做）；生产为单机部署（无 HA/异地备份），Caddy 负责 TLS 自动续期。
- 许可证：仓库当前**没有 LICENSE 文件**，待 boss 决定；在添加前请勿假定可用许可（见 [CONTRIBUTING.md](CONTRIBUTING.md)）。

## 参与与安全

- 贡献与开发约定：[CONTRIBUTING.md](CONTRIBUTING.md)
- 安全报告与部署安全：[SECURITY.md](SECURITY.md)
- 变更记录：[CHANGELOG.md](CHANGELOG.md)
- 仓库内约定（架构分层、数据目录、runtime 标准）：[AGENTS.md](AGENTS.md)
- 历史资料：[docs/history.md](docs/history.md)（旧 ROADMAP、Stage 5 过程/评测、架构评审初稿、v1.0.0 release notes 已移出工作树，保留在 git 历史）
