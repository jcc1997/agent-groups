# Security

## 报告安全问题

请不要在公开 issue / PR / 聊天中贴出 token、provider key、`~/.agent-groups` 数据或完整日志。发现漏洞请通过仓库维护者提供的私下渠道（如 GitHub Security Advisory）报告，并说明影响版本、复现步骤与最小证据。

## 部署安全（当前）

- Hub 默认只监听 `127.0.0.1:4517`；**不要直接把 127.0.0.1 对外暴露**。v1 生产实例使用 Caddy + Let's Encrypt TLS；自建部署请参考 `scripts/deploy.sh`、`deploy/` 和 [运维 runbook](docs/engineering/runbook.md)。自动安装器、token 轮换计划任务与 HA 仍不在 v1。生产 hub/node 的 provider 凭据应经 `/etc/agent-groups/env`（0600）和 systemd `EnvironmentFile` 注入（hub unit 已带可选 `EnvironmentFile=-/etc/agent-groups/env`；文件与 node unit 仍需人工按 runbook 配置，没有自动安装器），注入与轮换步骤见 [runbook §4、§8](docs/engineering/runbook.md#4-干净主机首次安装)。
- Boss token 首次启动只显示一次；浏览器存 localStorage（跨标签页/重启保留，sessionStorage 仅作兼容回退），设置页可轮换。**当前没有 CLI 找回/重置 token**；换设备/清掉浏览器存储后需从仍登录的浏览器复制访问链接，或重置数据目录（会丢数据）。
- 数据目录：0700；`config.toml`/`hub.db`/凭据文件 0600；`agents/<id>.json` 为 agent token，不进日志、config 或自动 git。
- 自动 git 只覆盖文件型数据（`config.toml`、knowledge、projects 等），**不含 DB**。`scripts/deploy.sh` 每次切换前用 `scripts/backup-data.sh` 在 `/var/backups/agent-groups/` 生成一致备份（`sqlite3` 在线 `.backup` 快照 `hub.db` + `config.toml`/knowledge/projects/agents/.git 等文件型数据，排除 `workspaces/`、`node-dist/`、`obs/`、`images/`、`logs/`、`tmp/`；目录 0700、归档与 `.sha256` 0600，保留最近 10 对）；恢复用 `scripts/restore-backup.sh`（校验 sha256/DB 后离线恢复，运行中的服务默认拒绝覆盖）。仍只有同机备份，没有异地或周期备份，备份含敏感数据（DB 与 agent token）。请自行保护数据目录、`.git` 与备份目录。
- 外部访问时不要记录 `Authorization` 头，也不要记录 URL query（首次启动/预览的登录链接形如 `?token=<token>`，SPA 会立即把 token 移入存储并用 `history.replaceState` 从地址栏去掉）；反代请限制来源并开启 TLS。共享/多用户部署不在当前 v1 安全模型中（单 boss 安装）。
- 长期 Boss/agent/node token 只通过 `Authorization: Bearer <token>` 请求头认证，服务端不接受 `?token=` 查询参数（浏览器 SSE 走 `fetch` 流、图片走 `fetch` + blob，不用 EventSource/`<img src>`）。预览实例的 state 文件（含一次性预览 token）为 0600、目录 0700。

## Agent 与 runtime 隔离

- 每个 agent 独立 workspace、HOME/XDG、runtime home；provider key / agent token 只经 env 或 0600 文件注入；不读用户全局 auth（OpenCode 明确不读 `opencode auth login` 的全局登录态）。
- Runtime 必须按 [docs/runtime-integration-standard.md](docs/runtime-integration-standard.md) 接入：per-agent 常驻 driver，不接受 one-shot CLI / fallback；权限不能无脑全开，除下文 leader/niuma 的 `danger-full-access` 产品决策外，默认应限制 workspace 外读写与敏感文件（hub.log、DB、env token 等）。
- 团队权限：leader 可管理自己创建且属于自己的 skills；cos 可改/删 platform 固定项之外的 skills；niuma 不可读写 skill 仓库；`knowledge/boss/` 仅 leader+cos 可读写删（niuma 不可）。详见 [docs/collaboration.md](docs/collaboration.md)。
- **权限模式与主机级 bypass（2026-12-18 产品决策）**：leader/niuma 默认 `danger-full-access`（需直接 shell/git/测试，无需逐次审批），cos 默认 `workspace-write`；`workspace-write`/`read-only` 保持受限。Claude 将 `danger-full-access` 映射为 `--permission-mode bypassPermissions` + `--allow-dangerously-skip-permissions`（`workspace-write` → `acceptEdits`、`read-only` → `plan`，不传 bypass flag）；Codex thread `sandbox` 跟随 `PermissionMode`（`danger-full-access` / `read-only` / `workspace-write`，显式 `Sandbox` 优先）。**leader/niuma 的主机级 bypass 风险是有意取舍**：Claude 跳过 CLI 权限确认、Codex 无沙箱运行（可读写主机文件、执行 shell），不是越权缺陷；不得让 cos 或显式降级为 `workspace-write`/`read-only` 的 agent 进入该模式。OpenCode 的 `danger-full-access` 仍由 session ruleset 拒绝敏感读取（见下）。细节与 fake CLI 参数级测试证据见 [docs/runtime.md](docs/runtime.md)；未做真实 Claude/Codex CLI 真机验收。
- **OpenCode 已于 M10 完成常驻整改**（`opencode serve --stdio`；`opencode run` 路径已删除）：不再使用 `--auto`，改用显式 permission ruleset + `permission.asked` 审批；默认 `workspace-write` 允许平台 MCP 与 workspace 内读写，拒绝 hub.log / hub-data / 凭据等敏感读取与 workspace 外写入，并拒绝 bash/shell（OpenCode v2 bash 无 OS sandbox；`danger-full-access` 为显式 opt-in，敏感读取仍拒绝）。Node 本地工具 tmp：本 agent 自己 workspace 的 `<cwd>/.agent-groups/tmp/**` 读取规则为 `ask`（不是 allow），强制经 driver 的 `permissionDecision` 解析 symlink/真实路径，仅在该 agent 自己的 tmp 根内放行；symlink 逃逸/符号链接 tmp 根等一律 reject（含 `danger-full-access`）；其他 `.agent-groups`（绝对路径与相对路径）规则层 deny，其他 workspace tmp、Hub/Node 数据与敏感读取仍拒绝。OpenCode 规则匹配本身按字面路径（最后匹配生效），其他普通 workspace 路径的既有 symlink 行为不在本改动范围。真实 mid-turn steer/cancel、`permission.asked` 与敏感文件读取尚未真机实测（fake server 单测 + 真实 v2.6.0 规则层 permission 端点测试覆盖），见 [docs/runtime.md](docs/runtime.md)；历史 M10 记录见 [docs/history.md](docs/history.md)；真实 Mac 的 `permission.asked→reply→ReadTool` 端到端与 symlink 拒绝仍待现场验收。

## 数据与凭据卫生

- 不要把 token / key 字面量写入 config、日志、manifest、截图或仓库。
- provider key 只放 `/etc/agent-groups/env`（0600）或各主机 0600 文件，经 systemd `EnvironmentFile` 注入；轮换与凭据卫生见 [运维 runbook](docs/engineering/runbook.md) §4、§8。
- DSH 等 runtime 的 `.credentials.yaml` 等凭据文件不得进入 git / 日志 / 截图。
- 测试/开发只能用 `.dev/data`、`./data`、E2E 临时目录；**`~/.agent-groups` 是正式数据目录，未经 boss 确认不得删除/覆盖**。

## 已知边界

- M12 发布流水线、公网部署硬化、证书自动化、真实公网直连 Node 验收已完成（2026-12-17；历史记录见 [docs/history.md](docs/history.md)）；M14 自举已于 2026-12-18 开始。
- 无审计/日志完整性签名；无多租户隔离；无细粒度 RBAC（按现有角色与 ownership 约束）。
- 本地数据目录足以读 DB 的人可读到平台数据；请用操作系统权限与整机加固保护。
