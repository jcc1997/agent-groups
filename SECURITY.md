# Security

## 报告安全问题

请不要在公开 issue / PR / 聊天中贴出 token、provider key、`~/.agent-groups` 数据或完整日志。发现漏洞请通过仓库维护者提供的私下渠道（如 GitHub Security Advisory）报告，并说明影响版本、复现步骤与最小证据。

## 部署安全（当前）

- Hub 默认只监听 `127.0.0.1:4517`；**不要直接把 127.0.0.1 对外暴露**。公网访问请自行反代 + HTTPS（TLS 证书自动化、systemd/launchd 安装器、token 轮换、HA 属于规划中的部署硬化，尚未完成；见 [guide/distributed-node.md](docs/guide/distributed-node.md)）。
- Boss token 首次启动只显示一次；浏览器存 sessionStorage，设置页可轮换。**当前没有 CLI 找回/重置 token**；丢失只能重置数据目录（会丢数据）。
- 数据目录：0700；`config.toml`/`hub.db`/凭据文件 0600；`agents/<id>.json` 为 agent token，不进日志、config 或自动 git。
- 自动 git 只覆盖文件型数据（`config.toml`、knowledge、projects 等），**不含 DB**；没有备份功能。请自行保护数据目录与 `.git`。
- 外部访问时不要记录 `Authorization` 头；反代请限制来源并开启 TLS。共享/多用户部署不在当前 v1 安全模型中（单 boss 安装）。

## Agent 与 runtime 隔离

- 每个 agent 独立 workspace、HOME/XDG、runtime home；provider key / agent token 只经 env 或 0600 文件注入；不读用户全局 auth（OpenCode 明确不读 `opencode auth login` 的全局登录态）。
- Runtime 必须按 [docs/runtime-integration-standard.md](docs/runtime-integration-standard.md) 接入：per-agent 常驻 driver，不接受 one-shot CLI / fallback；权限不能无脑全开，需限制 workspace 外读取与敏感文件（hub.log、DB、env token 等）。
- 团队权限：leader 可管理自己创建且属于自己的 skills；secretary 可改/删 platform 固定项之外的 skills；niuma 不可读写 skill 仓库；`knowledge/boss/` 仅 leader+secretary 可读写删（niuma 不可）。详见 [docs/collaboration.md](docs/collaboration.md)。
- **OpenCode 当前仍处于常驻整改期**（task-121，`serve --stdio`）；在常驻 adapter 通过 2-turn smoke 前不得作为合规正式接入。已知 one-shot 版本的 `--auto` 权限过宽、每轮冷启动、无法 steer 等问题见 [docs/runtime.md](docs/runtime.md)。

## 数据与凭据卫生

- 不要把 token / key 字面量写入 config、日志、manifest、截图或仓库。
- DSH 等 runtime 的 `.credentials.yaml` 等凭据文件不得进入 git / 日志 / 截图。
- 测试/开发只能用 `.dev/data`、`./data`、E2E 临时目录；**`~/.agent-groups` 是正式数据目录，未经 boss 确认不得删除/覆盖**。

## 已知边界（v1 未完成安全硬化）

- M12 发布流水线、公网部署硬化、证书自动化、真实公网直连 Node 验收尚未完成。
- 无审计/日志完整性签名；无多租户隔离；无细粒度 RBAC（按现有角色与 ownership 约束）。
- 本地数据目录足以读 DB 的人可读到平台数据；请用操作系统权限与整机加固保护。
