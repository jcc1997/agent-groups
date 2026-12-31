# 运维 runbook（安装、升级、备份恢复、凭据、卸载）

发布原则和检查表见 [release.md](release.md)，本地验证入口见 [ci.md](ci.md)，安全边界见 [SECURITY.md](../../SECURITY.md)。

本页命令与仓库现有脚本/配置一致：`scripts/deploy.sh`、`scripts/build-node-dist.sh`、`deploy/agent-groups-hub.service`、`deploy/Caddyfile`、`.github/workflows/release.yml`。任何一步都不能拿正式环境做试验；发布、回退和正式数据操作都要 Boss 另行授权。占位符：`<domain>`、`<version>`、`<sha>`、`<token>`、`<provider-key>`、`<host>`，不要写真实凭据。

## 1. 现状与待加固项（先读）

下表区分**仓库当前行为（as-is）**和**安全目标/待改进项**。未实现的不要当成已完成，也不要在操作中假设已经加固。

| 项 | 现状（as-is） | 安全目标 / 待改进（尚未实现） |
|---|---|---|
| 服务用户 | `deploy/agent-groups-hub.service` 是 `User=root`、`Group=root`、`Environment=HOME=/root`；`scripts/deploy.sh` 默认 `DEPLOY_USER=root`；本机自动 Node 和 runtime CLI 都以同一用户运行 | 官方默认即 root：已接受该部署方式，风险、边界与部署者责任见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策)（见 §5）。专用非 root 用户（如 `agentgroups`）+ systemd 隔离（`UMask=0077`、`NoNewPrivileges`、`ProtectSystem`、`PrivateTmp`、`ReadWritePaths`）仅作**可选**加固建议，不是默认要求，仓库未应用 |
| 凭据注入 | unit 已带 `EnvironmentFile=-/etc/agent-groups/env`（可选文件，不存在不报错）；文件本身、内容与轮换仍需人工维护（本页 §4、§8） | 自动生成/轮换计划任务未实现 |
| 主机安装 | 仓库只有 unit、Caddyfile、部署与构建脚本，没有 Hub 安装器；unit 需人工安装（§4.1），`scripts/deploy.sh` 假定 unit 已装好；评估结论与理由见 §4.5。远端 Node 另有用户级 `scripts/install-node.sh` / `scripts/uninstall-node.sh`（§9.1、§9.4） | Hub 一键安装器未实现（结论：暂不做，见 §4.5） |
| 部署前备份 | `scripts/deploy.sh` 切换二进制前经 `scripts/backup-data.sh`（stdin 传到主机）生成 `/var/backups/agent-groups/data-<UTC>.tgz`：`sqlite3` 在线 `.backup` 的一致 `hub.db` 快照（单文件，无 WAL/SHM）+ `config.toml`、`knowledge/`、`projects/`、`agents/`、`.git/` 等文件型数据 + `backup-manifest.txt`（含 `schema_user_version`）；明确排除 `workspaces/`、`node-dist/`、`obs/`、`images/`、`logs/`、`tmp/`、`cache/`、DB sidecar、socket/lock/tmp 文件；目录 0700、`.tgz`/`.sha256` 0600，保留最近 10 对，输出归档路径/sha256/schema 版本；**备份失败在切换前阻断部署** | 剩余缺口：同机保留、无周期/异地备份、无自动恢复演练；`workspaces/` 与 `images/` 不在部署备份内（需要时另行备份） |
| 健康检查失败 | `scripts/deploy.sh` 部署前记录 `PRAGMA user_version`，失败时重新读取：schema 未变则切回上一 release、重启并轮询验证旧版本健康；schema 已变（或无法读取）则**不自动回滚**，停止服务并输出备份路径、上一 release、`scripts/restore-backup.sh` 与 runbook 指引，非零退出 | — |
| 节点升级 | Hub 托管 `<dataDir>/node-dist/<version>/`，Boss 在界面点「更新」下发 `node.update`；节点校验 sha256/size + `version` 预检、保留 `.prev`、原地 re-exec，30s 未连上 Hub/启动失败/崩溃重启（有界）自动回退 `.prev`，并可用 `ag node update --rollback` 或 Hub rollback action 显式回退；早于 `node.update` 的旧节点需手工升级一次 | 首次从旧节点升级仍需手工一次；更早版本无 `.prev` 无法自动回退 |
| 发布门禁 | `.github/workflows/release.yml` 的 `v*` 标签/手动触发经 `ancestry`（发布提交须是 `origin/main` 的祖先）→ `verify`（同 SHA 完整 `make verify`）→ `build`（同 SHA 调 `make release VERSION=<version>`，产物含 checksum 与 `dist/build-info.json`）→ `deploy`（`environment: production`）；`deploy` 只使用 build 产物并校验 checksum 与同 SHA（仓库文件已实现） | `production` 的 required reviewers、分支保护与 required checks 仍需 GitHub 管理员在远端 Settings 配置（未配置时无审批/保护；当前 private 仓库，当前仓库为 private，这些远端配置暂不做，按本地同 SHA `make verify` 证据与 Boss 授权记录执行）；发布前同 SHA `make verify` 证据仍按 release.md 检查表人工留存 |
| Boss token 找回 | 首次启动只打印一次；设置页可「刷新 token」；**没有 CLI 找回/重置** | — |
| 监控/告警 | 无；看 `journalctl -u agent-groups-hub` 与 `<dataDir>/logs/hub.log` | 监控告警、周期健康检查未实现 |
| 工具依赖 | `scripts/deploy.sh` / `backup-data.sh` / `restore-backup.sh` 通过 `scripts/lib/sha256.sh` 计算 sha256（`sha256sum` → `shasum -a 256` → `openssl dgst -sha256`，macOS 无需 GNU coreutils）；需要 `ssh`、`scp`；Hub 主机需要 `sqlite3` CLI（缺失时 deploy preflight 直接失败并提示安装，不回退活 tar） | — |

## 2. 主机前置

### 2.1 三类机器

| 角色 | 需要 |
|---|---|
| 构建机（CI 或本地） | Go 1.27+（`go.mod`）、Node 24 + pnpm 10、git；发布用唯一入口 `make release VERSION=<version>`（显式 linux/amd64，产物 `bin/agent-groups`、`bin/agent-groups.sha256`、`dist/node/<version>/`、`dist/build-info.json`）；本地可 `make build`（本机架构），macOS 手工构建发往 Linux 用 `make build-linux`（`bin/agent-groups-linux-amd64`）；三者与 `make node-dist` 共用 `scripts/lib/gobuild.sh` 可复现 flags |
| 操作机（跑 `scripts/deploy.sh`） | bash、`ssh`、`scp`、`tar`、`mktemp`、任一 sha256 工具（优先 `sha256sum`，macOS 用 `shasum -a 256`，`openssl dgst -sha256` 兜底，由 `scripts/lib/sha256.sh` 选择）；到 Hub 主机的 SSH 私钥文件，且主机公钥已在 `~/.ssh/known_hosts`（脚本用 `StrictHostKeyChecking=yes`） |
| Hub 主机 | Linux + systemd、`bash`、`curl`、`tar`、`findutils`/`coreutils`、`sqlite3` CLI（一致备份与恢复校验必需，如 `apt-get install -y sqlite3`；缺失时部署在切换前中止）、`journalctl`、`systemctl`、SSH 服务、`git`（可选；缺失只让自动 git 记录错误，不影响 Hub）、Caddy v2（Caddyfile 反代 + 自动 TLS） |
| 远端 Node 主机（可选） | 同一版本的 `agent-groups` 二进制；systemd（Linux）或 launchd（macOS）；至少一个 runtime CLI 装在服务用户的 `PATH` 里；到 Hub 域名出站 443；无需入站端口 |

- 端口：只对公网开放 22/80/443（Caddy 用 80/443 做 ACME 与 HTTPS）；Hub 只监听 `127.0.0.1:4517`，**不要把 4517 暴露到公网**。
- 时钟：Hub/Node 需 NTP 同步（join token 15 分钟过期、心跳与心跳超时依赖时间）。
- 防火墙/反代不要记录 `Authorization` 头与 URL query（首次启动登录链接 `?token=<token>` 只在浏览器首屏使用一次，之后 API/SSE 只走 `Authorization: Bearer` 头）；Caddy 默认不记录请求头，若自行加访问日志请确认。
- `make verify` / `make check` 在构建/测试机执行时用 `umask 022`（见 [ci.md](ci.md) 的环境误报说明）。

## 3. 目录与文件布局（与脚本一致）

| 路径 | 内容 | 权限/说明 |
|---|---|---|
| `/opt/agent-groups/releases/<UTC时间>-<version>/agent-groups` | 每次部署的 release 目录（`STAMP=%Y%m%dT%H%M%SZ`） | 二进制 0755；脚本保留 current + previous + 3 个较新 release |
| `/opt/agent-groups/current` | 指向当前 release 目录的符号链接，`deploy.sh` 原子切换 | — |
| `/var/lib/agent-groups`（默认 `DEPLOY_DATA_DIR`） | Hub 数据目录：`config.toml`、`hub.db`（SQLite WAL）、`.git/`、`knowledge/`、`projects/`、`agents/<id>.json`（agent token）、`logs/hub.log`、`obs/`、`tmp/`、`workspaces/`、`node-dist/`、`images/` 等 | 脚本 `chmod 700`；进程自身 `umask 077`，配置/DB/凭据 0600 |
| `/var/lib/agent-groups-node` | Hub 自动拉起的本机 Node 数据（`node.json` 含 node token、`agents/<id>/state.json`）；由 `localNodeDataDir` 定为 `<dataDir>-node` | **不在数据备份内**；丢失时 Hub 下次启动会重新注册本机 Node |
| `/var/lib/agent-groups/workspaces` | unit 里的 `AG_NODE_WORKSPACE_ROOT`（本机 Node 的 agent 工作区） | 在数据目录内，**不在部署备份内**（需单独备份或可重建） |
| `/var/lib/agent-groups/images` | Hub 图片池（`<data>/images/<sha 前两位>/<sha256>`） | **不在部署备份内**（需要时另行备份；恢复后 DB 引用可能缺图） |
| `/var/lib/agent-groups/node-dist/<version>/` | Hub 托管的 Node 更新产物（manifest + 各平台二进制） | `deploy.sh` 在 `dist/node/<version>/manifest.json` 存在时上传；**不在部署备份内** |
| `/var/backups/agent-groups/data-<UTC>.tgz` + `.tgz.sha256` | `deploy.sh` / `scripts/backup-data.sh` 的部署前一致快照（归档内 `backup-manifest.txt` + `data/…`） | 目录 **0700**，归档与 sha256 文件 **0600**；保留最近 10 对；不含 `workspaces/`、`node-dist/`、`obs/`、`images/`、`logs/`、`tmp/`、`cache/` |
| `/etc/systemd/system/agent-groups-hub.service` | Hub unit，来源 `deploy/agent-groups-hub.service` | 需人工安装；更新 unit 后 `systemctl daemon-reload` |
| `/etc/agent-groups/env` | 可选的 provider 凭据环境文件（`KEY=value`，systemd `EnvironmentFile`） | **0600 root:root**；不进仓库/日志/截图；见 §4 |
| `/etc/caddy/Caddyfile` | Caddy v2 配置，来源 `deploy/Caddyfile` | 反代 `127.0.0.1:4517`；证书由 Caddy 自动申请/续期 |

## 4. 干净主机首次安装

以下步骤在 Hub 主机上以 root（或等价 sudo）执行；`deploy/` 下的文件从仓库检出目录复制到主机，或在主机上检出仓库后执行。部署动作在操作机/CI 执行。

### 4.1 目录、unit 与 Caddy

```bash
# Hub 主机
install -d -m 0755 /opt/agent-groups/releases
install -d -m 0700 /var/lib/agent-groups
install -d -m 0700 /var/backups/agent-groups
# 一致备份/恢复校验必需：sqlite3 CLI（缺失时 deploy.sh preflight 会中止并提示）
apt-get install -y sqlite3   # 其他发行版用对应包管理器安装 sqlite3
install -m 0644 deploy/agent-groups-hub.service /etc/systemd/system/agent-groups-hub.service
# 新主机/新域名：改 /etc/systemd/system/agent-groups-hub.service 里的 --public-url
# 以及 /etc/caddy/Caddyfile 里的域名；其余路径与端口与脚本默认一致
systemctl daemon-reload
```

- 当前 unit 已包含 `EnvironmentFile=-/etc/agent-groups/env`（文件不存在不会报错）。如果主机上是旧版 unit，重新覆盖安装后再 `systemctl daemon-reload`。
- Hub 优雅关闭预算为 3s HTTP（先结束 SSE 再关 HTTP）+ 5s 应用关闭（持久化未 flush 的 delivery 批次并排空后台循环）+ 8s 本机 Node 优雅停止（SIGTERM 等待，超时才 SIGKILL）= 最坏 16s；unit 的 `TimeoutStopSec=20` 需保持大于 16s（留 systemd 强杀余量），不要把 `TimeoutStopSec` 调低到 16s 以下。
- `deploy/agent-groups-hub.service` 以 `User=root` / `Group=root` / `HOME=/root` 运行：这是官方已接受的部署方式，**root 运行的风险、爆炸半径与部署者责任见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策)**；非 root 用户与 systemd 加固只是可选建议，不是默认要求（见 §5）。

Caddy（v2）：

```bash
# 参考 deploy/Caddyfile：<domain> { encode zstd gzip; reverse_proxy 127.0.0.1:4517 }
install -m 0644 deploy/Caddyfile /etc/caddy/Caddyfile   # 先替换成真实 <domain>
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
systemctl enable --now caddy
systemctl reload caddy                                  # 后续改配置后用 reload
```

- `<domain>` 的 DNS A/AAAA 记录必须指向本机，80/443 入网可达，Let's Encrypt 才能签发/续期。
- 共享 Hub 主机上验收 preview 使用 `/etc/caddy/preview.caddy` 并由 `/etc/caddy/Caddyfile` 的 `import` 引入（见 `deploy/preview/preview.sh`）；不要用 preview 的命令覆盖生产 Caddyfile。
- 验证：`curl -fsS https://<domain>/api/v1/health` 应返回 `{"ok":true,"data":{"status":"ok","version":"...",...}}`。

### 4.2 凭据环境文件（0600，systemd EnvironmentFile）

只在需要真实 runtime 时才放对应 provider 凭据；没有用到的变量不要填。文件名固定 `/etc/agent-groups/env`，权限 0600、属主 root（systemd 以 root 读取该文件后再启动服务，因此文件本身不需要对服务用户可读）。**禁止**写进 unit 文件、仓库、聊天、issue、截屏或 shell 历史。

```bash
install -d -m 0700 /etc/agent-groups
# touch + chmod（不要用 install 覆盖已有文件，避免重跑时清空已有凭据）
umask 077
touch /etc/agent-groups/env && chmod 600 /etc/agent-groups/env && chown root:root /etc/agent-groups/env
# 用 root 编辑器编辑（如 vi），不要把密钥 echo 进 shell（会进历史）：
vi /etc/agent-groups/env
```

文件内容为 systemd EnvironmentFile 语法（`KEY=value`，每行一个，`#` 注释；不要 `export`、不要引号）：

```ini
# 仅示例变量名；值用真实凭据，绝不提交到仓库或粘贴到聊天
OPENCODE_API_KEY=<provider-key>
# DSH 的 opencode-go provider 读取这个变量（Pi/OpenCode 用 OPENCODE_API_KEY）：
# OPENCODE_GO_API_KEY=<provider-key>
# ANTHROPIC_API_KEY=<provider-key>
# OPENAI_API_KEY=<provider-key>
# DEEPSEEK_API_KEY=<provider-key>
```

- 变量名按 runtime/provider 实际需要设置（代码/文档中出现的有 `OPENCODE_API_KEY`、`OPENCODE_GO_API_KEY`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`、`DEEPSEEK_API_KEY`；DSH profile patch 中 `opencode-go` 的 `apiKeyEnv` 是 `OPENCODE_GO_API_KEY`，Pi/OpenCode 用 `OPENCODE_API_KEY`）。
- 不要在 `/etc/agent-groups/env` 或生产环境设置 `AG_E2E_FAKE_RUNTIME`、`AG_FAKE_SCRIPT` 等测试变量。
- 修改 env 文件后需要重启服务才会重新读取（§8）。**不要把 `systemctl show` 的 Environment 输出贴到日志/聊天**（可能包含环境变量值）。

### 4.3 首次部署与首次启动 token

**入口边界**：常规发布/首次部署只走 GitHub Actions 的 `.github/workflows/release.yml`（推 `v*` 标签或 `workflow_dispatch` 手动触发；`ancestry → verify → build → deploy`），它是唯一常规发布入口。本地 `scripts/deploy.sh` **仅作为紧急回退/事故路径**（需 Boss 授权），不在常规发布中使用，边界说明见 [release.md](release.md)「发布」。

常规发布：推送 `v*` 标签或手动触发 `.github/workflows/release.yml`。前提是主机已按 4.1 装好 unit。

紧急回退/事故时（需 Boss 授权）才在操作机本地执行：

```bash
# 构建机（Linux 或 macOS 均可）：单一发布入口，产出 bin/agent-groups（linux/amd64）、
# bin/agent-groups.sha256、dist/node/<version>/ 与 dist/build-info.json
make release VERSION=<version>
# 仅需手工 Linux 二进制（不生成 node-dist/metadata）时也可：
#   Linux: make build VERSION=<version>           -> bin/agent-groups
#   macOS: make build-linux VERSION=<version>     -> bin/agent-groups-linux-amd64

# 操作机：先确认 ssh 连通与 known_hosts 已固定主机公钥
DEPLOY_HOST=<host> DEPLOY_USER=root \
DEPLOY_SSH_KEY="$HOME/.ssh/deploy_key" \
scripts/deploy.sh <version>          # 默认 DEPLOY_BIN=bin/agent-groups
```

CI 发布需要仓库 Secrets `DEPLOY_SSH_KEY`（部署私钥）与 `DEPLOY_KNOWN_HOSTS`（`ssh-keyscan -t ed25519 <host>` 的结果）；CI 在 Linux 上执行 `make release VERSION=<version>`，`DEPLOY_BIN` 用默认的 `bin/agent-groups`。

`scripts/deploy.sh` 做的事：校验 version 标签（`[A-Za-z0-9._-]`）与本地二进制（用可移植 sha256 helper `scripts/lib/sha256.sh` 打印哈希，支持 `sha256sum`/`shasum -a 256`/`openssl dgst -sha256`，macOS 无需 `sha256sum`）→ 远端 preflight 建目录、`chmod 700 DATA_DIR`/备份目录、检查 `sqlite3` CLI 可用（缺失即中止）、建新 release 目录 → scp 二进制到新 release（失败清理该目录）→ 在切换前经 stdin 把 `scripts/backup-data.sh` 传到主机生成一致备份（`sqlite3 .backup` 的 `hub.db` 快照 + 文件型数据 + manifest，目录 0700、文件 0600、sha256 sidecar、保留 10 对；失败即中止部署并清理未上线 release 目录，不切换 `current`）→ 原子切 `current` → `systemctl daemon-reload && systemctl enable agent-groups-hub && systemctl restart agent-groups-hub` → 每秒轮询 `http://127.0.0.1:4517/api/v1/health` 最多 45 次，响应里必须出现 `"version":"<version>"` → 失败打印最近 30 行 journal：若 DB `PRAGMA user_version` 未变，切回上一个 release、重启并轮询验证旧版本健康；若 schema 已变或无法读取，**停止服务、不自动回滚**并输出备份路径/上一 release/恢复指引，非零退出 → 成功后清理旧 release → 若本地有 `dist/node/<version>/manifest.json`，上传 `node-dist`（失败时明确输出主二进制已上线、node-dist 未上传及补偿指引，并保留非零退出）。

首次启动（空数据目录）时 Hub 会生成随机 boss token 并把一次性登录链接打到 stdout/journal：

```bash
# 在 Hub 主机本地执行；输出含 token，不要复制到聊天/issue/截图
journalctl -u agent-groups-hub --no-pager | grep -m1 'open:'
```

- 链接形如 `https://<domain>/?token=<token>`；只在首次启动且没有有效 boss token 时打印。
- 用它打开页面完成首次设置后，建议到设置页「刷新 token」让旧链接失效（见 §8）。
- 当前**没有 CLI 找回/重置 token**；丢失且没有已登录浏览器时，只能重置数据目录（会丢数据）——需 Boss 明确授权。

### 4.4 首次核对

```bash
# Hub 主机本地
curl -fsS http://127.0.0.1:4517/api/v1/health
journalctl -u agent-groups-hub -n 100 --no-pager
# 操作机
curl -fsS https://<domain>/api/v1/health
```

确认：`data.version` 等于 `<version>`；Hub 日志无启动错误；浏览器通过 HTTPS 登录；本机 Node 出现在设置 → 执行节点且在线；`agent-groups` 进程和本机 `node run` 子进程都在运行。

### 4.5 Hub 主机一键安装器：评估结论（暂不做）

**结论**：仓库不提供 Hub 主机的一键安装器（脚本或 `curl | bash` 之类）。Hub 主机仍按 §4.1–§4.4 装好（目录 + unit + Caddyfile + 凭据文件，共 4 条命令），再用 `release.yml`（紧急时 `scripts/deploy.sh`）部署。**远端 Node** 已有用户级一键脚本 `scripts/install-node.sh` / `scripts/uninstall-node.sh`（§9.1、§9.4）；Node 安装器不写 `/etc`、不碰 Hub，两者不混。

**理由**：

- Hub 主机数量少、首次安装是一次性低频动作；§4 的命令 + §12 的检查清单已经覆盖，维护一个安装器的成本高于照清单做一遍。
- Hub 主机是唯一持有正式数据、boss token 与 provider 凭据的机器。自动写 `/etc/systemd/system`、装包、改 `/etc/caddy/Caddyfile`、申请/续证书的爆炸半径大，还要处理发行版差异（apt/dnf/…）、已有 Caddy/端口占用、幂等与卸载；出错时比手工步骤更难看清。
- 部署侧已经自动化：`scripts/deploy.sh` 做 preflight（`sqlite3` 检查）、部署前一致备份、原子切 `current`、健康检查与回滚（schema 未变自动回滚，schema 变了停服并给恢复指引），`release.yml` 是唯一常规入口；安装器再包一层只会重复这套逻辑并产生漂移。
- 手工步骤可审、可回退：出问题时每一条都能在 §4 / §6.3 / §10 找到对应恢复动作。

**什么时候再考虑做**：需要重复开多套 Hub（多站点 / 托管 / 频繁重建），或要求「空白主机 → 可用」完全无人工步骤（例如 CI 里起完整的 Hub + Caddy + TLS）。届时代价：发行版矩阵、Caddy/DNS/证书校验、幂等与安全闸（不覆盖已有 `/etc/agent-groups/env`、不覆盖已有 Caddyfile）、卸载/升级路径、容器化测试；属于单独设计与授权项。

**现在就能用的替代**：Hub 主机按 §4.1–§4.4 + §12「Hub 主机（首次安装）」清单；卸载按 §10 + §12「Hub 主机（卸载）」；远端 Node 用 `scripts/install-node.sh` / `scripts/uninstall-node.sh` + §12 的 Node 清单。

## 5. 运行用户与权限（root 已接受；可选加固）

**现状（已接受决策）**：unit 以 `User=root`、`Group=root`、`HOME=/root` 运行；`scripts/deploy.sh` 默认 `DEPLOY_USER=root`；数据目录 `/var/lib/agent-groups` 和 `/var/lib/agent-groups-node` 实际由 root 拥有；本机自动 Node、所有 Agent runtime CLI（含 agent shell/工具调用）也以 root 运行；`HOME=/root` 会让 runtime 默认回退读取 root 全局凭据目录；systemd 隔离指令未设置。官方部署默认以 root 运行作为当前官方方式，不设非 root 强制要求，也不改 unit/deploy 脚本/代码；**风险、爆炸半径与部署者责任见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策)**。所有角色（CoS/Leader/Niuma）默认 `danger-full-access` 会放大风险；不建议把 root 实例共享给不受信任的用户/项目。

**可选加固（非默认要求；当前仓库未自动化，需部署者自行决定并单独授权）**：

- 建专用用户与组（如 `useradd --system --home-dir /var/lib/agent-groups --shell /usr/sbin/nologin agentgroups`），把它需要读写的目录改为该用户拥有：`/var/lib/agent-groups`（含 `workspaces/`）、`/var/lib/agent-groups-node`、`/opt/agent-groups/releases` 及父目录（发布由部署用户解包）；`/etc/agent-groups/env` 仍可保持 root:root 0600（systemd 先以 root 读取再降权）。
- 用 systemd drop-in（或改过的 unit）覆盖 `User=`、`Group=`、`Environment=HOME=...`，并补 `UMask=0077`、`NoNewPrivileges=true`、`ProtectSystem=strict`、`PrivateTmp=true`、`ReadWritePaths=/var/lib/agent-groups /var/lib/agent-groups-node` 等；`Environment=PATH=` 要包含 runtime CLI（`claude`/`codex`/`pi`/`dsh`/`opencode`）所在目录，且 CLI 的登录态要放在该用户的 HOME/配置下（否则会 `RUNTIME_UNAVAILABLE`）。
- 本机 Node 自更新会在当前可执行文件同目录写临时文件并 rename，因此该用户需要对 `/opt/agent-groups/releases/*/agent-groups` 所在目录有写权限（或将来改为禁用自更新、手工升级）。
- 验证：`systemctl cat agent-groups-hub` 确认 User/Group/drop-in；`ps -o user,cmd -C agent-groups` 确认进程与派生的 node/runtime 都跑在该用户下；确认数据目录和 `node-dist` 权限正确。

**当前不推荐的替代**：不要直接改 `/etc/passwd` 或无故 `chown` 生产目录来“看起来像已加固”；改用户前先按 §7 备份，并安排停服窗口（切换属主期间服务需重启）。

## 6. 日常升级与回滚决策树

### 6.1 发布前（与 release.md 检查表一致）

1. 固定候选完整 SHA，在**同一 SHA**、干净检出上跑 `make verify`（`umask 022`），保存日志与 SHA；`release.yml` 的 `verify` job 也会在同一 SHA 自动跑完整 `make verify` 并留存 `release-verify-log` artifact，但同 SHA 证据仍须按 release.md 检查表人工留存/核对，且部署需经过 `production` environment 审批（required reviewers 需管理员在 GitHub 远端配置；当前 private 仓库 当前仓库为 private，这些远端配置暂不做，不能依赖远端审批/保护）。
2. 判断候选是否包含 SQLite schema migration：看 diff 是否改了 `internal/infra/sqlite/schema.sql` 或向 `internal/infra/sqlite/db.go` 的 `migrations` 追加了迁移（发布前改 `schema.sql`，发布后只追加 `db.go` 迁移；当前 `user_version = 104` = base v100 + 迁移 v101/v102/v103/v104）。有迁移时旧二进制打开新库会被拒绝。
3. 确认退路：按 §7 校验备份可读，必要时另做一份一致快照；明确回退人和停止条件。
4. 取得 Boss 对版本、环境和回退边界的授权；不能拿正式标签演练。
5. 记录：版本标签、SHA、上一稳定版本、操作者、回退人、备份文件路径/sha256、已知未验证项。

### 6.2 升级

**常规升级只走 Actions**：推送 `v*` 标签或手动触发 `.github/workflows/release.yml`（唯一常规发布入口；两者都会在 ancestry 与同 SHA verify 通过后进入 `production` environment 再部署到默认主机；需要 `DEPLOY_SSH_KEY`/`DEPLOY_KNOWN_HOSTS` secrets，且管理员已在 GitHub 远端配置 `production` 的 required reviewers；当前 private 仓库 当前仓库为 private，这些远端配置暂不做，此时以 Actions 同 SHA `make verify` 证据 + Boss 授权为准，**不因此改用本地 deploy.sh 做常规发布**）。本地 `scripts/deploy.sh` **仅作为紧急回退/事故路径**（需 Boss 授权，不用于常规发布，边界见 [release.md](release.md)「发布」）。紧急回退/事故时的本地命令（保留作为应急依据）：

**发布火车（main 不等发布）**：main 持续合并 PR，不被候选发布测试阻塞；授权后在合适节点对 main 的一个 SHA 打**不可变** `v*` tag（用户可见批次先过 preview / Boss 验收；infra/内部修复由 CoS 按同 SHA 证据验收），`release.yml` 自动 `ancestry → verify → build → deploy`，通过即自动发布。tag 失败或部署异常即**放弃该 tag**（不部署/不自动回滚、不复用：不重跑、不重打同名 tag）；修复合入 main 后对新 SHA 打新 tag。tag 与 `workflow_dispatch` 共用 `concurrency: agent-groups-deploy`（`cancel-in-progress: false`）并发锁，一次只允许一个生产部署。详见 [release.md](release.md)「发布火车」与 [ci.md](ci.md)「发布火车语义」。

```bash
# 构建机（Linux 或 macOS 均可）：同时生成 bin/agent-groups、node-dist（manifest + 4 平台）、
# checksum 与 dist/build-info.json
make release VERSION=<version>
# 操作机（在仓库检出目录，包含 dist/node/<version>/ 时 deploy.sh 会自动上传 node-dist）
DEPLOY_HOST=<host> DEPLOY_USER=root DEPLOY_SSH_KEY="$HOME/.ssh/deploy_key" \
scripts/deploy.sh <version>
```

`deploy.sh` 成功后：

- 核对 `curl -fsS https://<domain>/api/v1/health` 的 `data.version` 等于 `<version>`。
- 看 `journalctl -u agent-groups-hub -n 100 --no-pager` 与 `<dataDir>/logs/hub.log` 无迁移/启动错误。
- 在页面/API 确认执行节点重新连接并在线；按 release.md 走一遍「请求 → 验收」最短路径，记录时间、版本与脱敏证据。
- 若脚本在 `node-dist` 上传/安装阶段失败：**主二进制已切到新版本且健康检查已通过**，脚本会明确输出「main Hub binary is already live at <release>（version <version>），但 node-dist 未上传/未发布」及补偿指引并保留非零退出；流水线会红但生产主服务已是新版本，检查远端 `DATA_DIR/node-dist/`，按指引手工补上传，不要以为整个发布已回滚。

### 6.3 回滚决策树

出现版本不符、主路径失败、重复副作用、异常写入、健康检查失败时，按下表判断：

```
部署后 /api/v1/health 的 version == <version>？
├─ 是 → 核对节点在线与最短路径；异常按业务回退（下一行）
└─ 否（或部署后主路径失败）
   ├─ 部署前/后 PRAGMA user_version 相同（未迁移）
   │   ├─ 健康检查失败：deploy.sh 已切回上一个 release、重启并轮询验证旧版本健康（输出 `schema unchanged … rolled back binary to …` 与 `health OK: version=<prev>`，验证失败会警告）；确认 `/api/v1/health` 回到上一版本，看日志定位原因
   │   └─ 健康通过但业务需回滚：手工切回上一个 release（下面命令），旧版可读旧数据
   └─ 部署后 user_version 与部署前不同（已前向迁移）或无法读取
       ├─ deploy.sh 不会自动回滚：输出 `DATA MIGRATED`，执行 `systemctl stop agent-groups-hub` 停止写入/重启循环，并打印新 release、上一 release、部署前备份路径与恢复指引
       ├─ 旧二进制可能起不来：journal 出现 `database schema vN is newer than supported vN` 或反复重启；不要切回旧二进制，也不要直接覆盖数据库
       └─ 交 Boss 决定（见下）
```

- **数据兼容（无迁移，schema 未变）**：健康检查失败时 `deploy.sh` 已自动回滚并验证健康；健康通过但业务需回滚时手工切回上一 release 并重启，再重跑核对：

  ```bash
  ls -1dt /opt/agent-groups/releases/* | head
  ln -sfn /opt/agent-groups/releases/<上一个release> /opt/agent-groups/current
  systemctl restart agent-groups-hub
  curl -fsS http://127.0.0.1:4517/api/v1/health
  ```

- **数据不兼容（已迁移）**：`deploy.sh` **不会**自动切回旧二进制，也不会自动恢复/覆盖数据；`current` 留在新 release、服务被停止，避免旧二进制打开新 schema 后反复重启。按 release.md「数据不兼容：先停止写入，交 Boss 决定，不直接覆盖数据库」，在 Boss 明确授权后二选一（脚本打印的指引会带上本次备份路径、sha256 与上一 release 路径）：
  - **向前修复**：部署修复后的兼容版本（或直接把 `current` 指回新 release），`systemctl start agent-groups-hub`，恢复服务后核对；
  - **恢复备份 + 旧二进制**：用部署前快照按 §7.4 执行 `scripts/restore-backup.sh <备份归档> /var/lib/agent-groups --force`（会丢失快照之后写入的数据），再 `ln -sfn <上一release> /opt/agent-groups/current` 并 `systemctl start agent-groups-hub` 核对。
- **代码回退**：代码可以单独回退，已合入的回归测试保留（release.md）。
- **回退后的发布入口**：回滚属于事故处理；修复版本仍按常规走 Actions（`.github/workflows/release.yml`）。本地 `scripts/deploy.sh` 只在事故止损/紧急回退且获 Boss 授权时使用，不作为常规发布（见 [release.md](release.md)「发布」）。

## 7. 备份、校验与恢复

### 7.1 现有机制（如实）

- `scripts/deploy.sh` 在切换 `current` 前把 `scripts/backup-data.sh`（含 `scripts/lib/sha256.sh`）经 stdin 传到 Hub 主机执行，备份失败直接中止部署（不切二进制）；手工等价命令见 7.2。
- `hub.db` 用 `sqlite3 <db> ".backup '<snapshot>'"` 在线备份得到一致快照（不是活 tar），快照随后切到单文件 `journal_mode=DELETE`，不含 `-wal`/`-shm`；Hub 打开数据目录时按 `db.go` 重新启用 WAL。
- 文件型数据（`config.toml`、`knowledge/`、`projects/`、`agents/`（含 agent token 与运行态元数据）、`.git/`、`.gitignore` 及其他非排除项）在 Hub 运行中复制，不是停写原子快照；需要严格一致时先停服再按 7.2 备份。
- 明确排除（不进归档）：`workspaces/`、`node-dist/`、`obs/`、`images/`、`logs/`、`tmp/`、`cache/`、`hub.db-wal`/`hub.db-shm`/`hub.db-journal`、`hub.sock`、`.lock`、`*.sock`、`*.tmp`。因此 `workspaces/` 与图片池文件不随部署备份恢复（需要时另行备份/重建）；`/var/lib/agent-groups-node` 也不在归档内。
- 归档布局：`backup-manifest.txt`（`format=agent-groups-backup-v1`、`created_at`、`schema_user_version`、`excluded`）+ `data/…`（恢复时 `data/` 就是数据目录内容）。归档为 `/var/backups/agent-groups/data-<UTC>.tgz` 与 `.tgz.sha256`；`backup-data.sh` 以 `umask 077` 运行，备份目录 **0700**、归档与 sha256 文件 **0600**，保留最近 10 对（`BACKUP_KEEP` 可调）并清理旧 pair 与孤立 `.sha256`。
- 备份输出与部署日志打印 `backup_archive`、`backup_sha256`、`schema_user_version`，不打印任何 token。**备份包含敏感数据（DB、agent token、config）**，等同数据目录保护。
- 恢复用 `scripts/restore-backup.sh <archive.tgz> <target-data-dir> [--force]`：先校验 `.sha256`，再校验归档布局（拒绝绝对路径、`..`、意外成员与 DB sidecar）、manifest 格式/schema、`PRAGMA integrity_check` 与 `user_version`；`agent-groups-hub` 运行中默认拒绝（仅 `--force` 明确确认用于隔离目标时放行并警告）；非空目标需 `--force` 且旧目录移到 `<target>.pre-restore-<UTC>` 不删除；在目标同父目录暂存区解包后 rename，失败不改目标。
- **剩余缺口**：备份同机保留、无周期/异地备份、无自动恢复演练；`workspaces/`、`images/` 等排除项需另行备份；非 DB 文件为运行中复制。

### 7.2 备份（deploy 自动 / 手工一致快照）

- 部署时自动执行（见 §4.3、§6.2）。手工补一份一致快照（需要仓库的 `scripts/backup-data.sh` 与 `scripts/lib/sha256.sh` 在主机可用：拷脚本或在主机检出仓库）：

```bash
# Hub 主机；严格停写时先停服（会中断运行中的 turn 与自动 Node，需维护窗口和 Boss 授权）
systemctl stop agent-groups-hub
umask 077
scripts/backup-data.sh /var/lib/agent-groups /var/backups/agent-groups
systemctl start agent-groups-hub
curl -fsS http://127.0.0.1:4517/api/v1/health
```

- 脚本输出 `backup_archive=…`、`backup_sha256=…`、`schema_user_version=…`；记录备份文件名、sha256 与 schema 版本。不停服也可运行（DB 走在线备份，文件为运行中复制）。
- 异地副本需在主机外另行加密保存（当前没有自动流程，且备份含凭据）。
- `deploy.sh` 已自动备份时无需重复；重要发布前按 7.3 校验其可读。

### 7.3 校验（不改生产数据）

```bash
# 1) 哈希一致（sidecar 记录备份时的绝对路径；归档移动过则手动比对 sha256）
sha256sum -c /var/backups/agent-groups/data-<STAMP>.tgz.sha256
# 2) 归档可读且结构完整（应看到 backup-manifest.txt、data/hub.db、data/config.toml 等）
tar -tzf /var/backups/agent-groups/data-<STAMP>.tgz | head -40
tar -xOzf /var/backups/agent-groups/data-<STAMP>.tgz backup-manifest.txt
# 3) 隔离恢复演练：只解到隔离目录（绝不覆盖生产数据目录）
rm -rf /var/tmp/ag-restore-check
scripts/restore-backup.sh /var/backups/agent-groups/data-<STAMP>.tgz /var/tmp/ag-restore-check --force
# restore 已校验 sha256、manifest、integrity_check 与 user_version；也可再查：
sqlite3 /var/tmp/ag-restore-check/hub.db 'PRAGMA integrity_check; PRAGMA user_version;'
rm -rf /var/tmp/ag-restore-check
```

- 隔离目标且服务仍在运行时需 `--force`（脚本会警告）；在隔离主机可再用 `--data-dir /var/tmp/ag-restore-check` 起临时 Hub 验证（不同端口，不碰生产目录与端口）。

### 7.4 恢复

仅在 Boss 授权且已停写后执行；恢复会覆盖 `/var/lib/agent-groups` 并丢失快照之后写入的数据。`scripts/restore-backup.sh` 需要与 `scripts/lib/sha256.sh` 一起在主机上（仓库检出或保持相对路径复制）。

```bash
# Hub 主机
systemctl stop agent-groups-hub
scripts/restore-backup.sh /var/backups/agent-groups/data-<STAMP>.tgz /var/lib/agent-groups --force
# 脚本会：校验 .sha256 与 manifest；校验 hub.db 的 integrity_check / user_version；
# 把旧数据目录移到 /var/lib/agent-groups.pre-restore-<UTC>；把归档 data/ 解到 /var/lib/agent-groups 并 chmod 700
# 3) 确认要运行的二进制与备份数据兼容（旧备份配旧或更新的二进制；新二进制会按 db.go 迁移向前升级）
readlink -f /opt/agent-groups/current
systemctl start agent-groups-hub
curl -fsS http://127.0.0.1:4517/api/v1/health
journalctl -u agent-groups-hub -n 100 --no-pager
```

- 归档不含 `workspaces/`、`images/`、`node-dist/`、`obs/`、`logs/`、`tmp/`：恢复后这些目录为空/缺失（Hub 启动会重建 `logs/`、`obs/`、`tmp/` 等；图片池文件与 workspace 需要时另行恢复/重建；要下发 Node 更新需重新上传 `node-dist`）。
- `/var/lib/agent-groups-node` 不在归档中、恢复脚本也不会触碰：若该目录仍在，保留即可（node.json 与 DB 里的 node 记录匹配即可重连）；若丢失，Hub 启动会自动重新注册本机 Node。
- 数据兼容：旧格式（v1–99）数据目录启动时会被直接拒绝且不改动任何文件；更新版本的库被旧二进制打开会报 `database schema vN is newer than supported vN`。恢复旧备份后用**同代或更新的**二进制启动，不要用比备份 schema 更旧的二进制。
- 恢复后核对：版本、健康、节点在线、主要数据（项目/issue/消息）与最短路径；保留的 `<target>.pre-restore-*` 含敏感数据，按保留策略处理。

## 8. 凭据与 token 轮换

- **Provider key（runtime 凭据）**：只放 `/etc/agent-groups/env`（0600 root:root），通过 unit 的 `EnvironmentFile=-/etc/agent-groups/env` 注入 Hub 及其本机 Node；远端 Node 用各自主机上的 `/etc/agent-groups/env`（或同名 0600 文件）注入其 Node 服务。轮换步骤：用 root 编辑器改 `/etc/agent-groups/env` 替换值 → 安排维护窗口（重启会中断运行中的 turn）→ `systemctl restart agent-groups-hub`（远端主机 `systemctl restart <node 服务>`）→ 跑一轮真实对话或看日志确认凭据生效 → 到 provider 侧吊销旧 key。不要把 key 写进 unit 的 `Environment=`、`ExecStart`、仓库或 shell 历史；不要执行会输出变量的调试命令。
- **Boss token**：设置页「刷新 token」（`POST /api/v1/token/rotate`，需当前 boss token；旧 token 立即失效，响应里只返回一次新 token，页面自动切换）。没有 CLI 找回/重置；浏览器里还有已登录会话时可在设置页复制访问链接；都没有时只能重置数据目录（会丢数据，需 Boss 授权）。
- **Node token**：没有独立轮换接口；轮换 = 在 Hub「设置 → 执行节点」撤销该节点（或 `DELETE /api/v1/nodes/<node-id>`，带 boss token），撤销会立即让该 node token 失效、停止该节点上的运行中 agent，并让未投递 delivery 失败；然后在该机器停用旧 node 服务并重新 `node join` 注册新节点。
- **Agent token**：存于 `<dataDir>/agents/<agentId>.json`（0600），不进日志、config 或自动 git；不要复制到仓库/截图/聊天。Agent 归档/删除走正常生命周期。
- **join token**：一次性、15 分钟内有效，只在界面显示一次（服务端只存哈希）；不写进 shell 历史/日志/截图。
- **上线前/清理后**：`/etc/agent-groups/env` 不进备份（备份只打 `/var/lib/agent-groups`），也不会被 `deploy.sh` 触碰；卸载时按 §10 处理。

## 9. Node 部署与升级

### 9.1 接入远端 Node

Hub「设置 → 执行节点 → 添加节点」生成一次性 join token 与命令（界面与 Hub 都写 `ag node join ...`）。`ag` 与 `agent-groups` 是同一个二进制，`ag` 是它的 symlink；本地 `make build` 同时产出 `bin/agent-groups` 与 `bin/ag`，安装脚本把两个名字装到 `~/.local/bin`。

**安装脚本（用户级：macOS launchd / Linux systemd --user）**

`scripts/install-node.sh` 一次做完：安装 `~/.local/bin/{agent-groups,ag}` → 写服务文件并加载 → 把 `~/.local/bin` 幂等加进 shell rc → 按需执行一次 `ag node join`，服务以 `ag node run --data-dir <dir>` 启动。非交互（不提问，合理默认值），可重复执行：已 join 的 `node.json`、内容相同的服务文件和已存在的 PATH 块都不动；内容不同的服务文件默认保留并告警（`--force` 才覆盖）；不删除任何节点数据。

```bash
# 新机器：用发布产物 dist/node/<version>/agent-groups-<platform>（或本机 make build 的 bin/agent-groups）
scripts/install-node.sh \
  --binary /path/to/agent-groups-darwin-arm64 \
  --hub-url https://<domain> --join-token '<join-token>' --node-name '<node-name>'

# 已 join 过的节点可从 Hub 的 node-dist 取同版本产物（用 --data-dir 下 node.json 里的 node token）
scripts/install-node.sh --version <version> --hub-url https://<domain>
```

- 产物：macOS 写 `~/Library/LaunchAgents/com.agent-groups.node.plist`（`RunAtLoad`/`KeepAlive`，日志 `<data-dir>/logs/node.{out,err}.log`）并 `launchctl bootstrap`；Linux 默认写 `~/.config/systemd/user/agent-groups-node.service` 并 `systemctl --user enable --now`，`--system` 时改 `/etc/systemd/system/agent-groups-node.service`（需 root，`multi-user.target`）。服务环境 PATH 已含 `~/.local/bin`。
- 数据目录默认 `$AG_NODE_HOME` 或 `~/.agent-groups-node`，工作区默认 `$AG_NODE_WORKSPACE_ROOT` 或 `~/.agent-groups-workspace`（`--data-dir`/`--workspace-root` 可改）。`--join-token` 只在 `node.json` 不存在（或 `--rejoin`）时 join 一次；不给 `--join-token` 就只装服务，之后再执行 `ag node join ...`。
- 其它开关：`--install-dir`、`--no-path`（不改 shell rc，只打印 PATH 提示）、`--dry-run`（只打印计划，不落盘）、`--force`、`--yes`（脚本从不提问，接受该参数便于复制命令）。
- `--version` 走 Hub 的 `GET /api/v1/node-dist/<version>/<platform>`，该端点要求 node bearer token：脚本优先用 `--node-token`，否则读 `<data-dir>/node.json` 的 `token`；全新机器还没有 node token 时请先用 `--binary`。
- 服务启动只带 `--data-dir`：`ag node run` 从 `node.json` 读取 join 时写入的 `workspaceRoot`，所以 unit/plist 里不必再写 `--workspace-root`（要改工作区就重新 `ag node join ... --workspace-root <dir>`）。
- 自测：`bash scripts/test-install-node.sh`（临时 HOME + stub，不碰真实系统；已接入 `make test-helpers`）。
- 端到端演练（可选）：`bash scripts/test-node-install-drill.sh` 起一个临时 Hub（临时数据目录 + 空闲端口）+ 临时 HOME，按本页跑 install（join → online → `ag node status`）→ uninstall（默认保留数据）→ 重装 → `--purge-data` → 再重装；不写真实 `~/.local/bin` / launchd / systemd，也不进 `make test-helpers`（它会起真 Hub）。
- 卸载 / 重装见 §9.4；逐项检查清单见 §12。

**手工方式（root/systemd 系统级或自定义路径）**

1. 在 Node 主机（以将来要运行它的同一用户，或当前默认 root）执行：

   ```bash
   install -d -m 0700 /var/lib/agent-groups-node /var/lib/agent-groups-workspace
   ag node join --hub https://<domain> --token '<join-token>' \
     --name '<node-name>' --data-dir /var/lib/agent-groups-node \
     --workspace-root /var/lib/agent-groups-workspace
   ag node status --data-dir /var/lib/agent-groups-node   # 不打印 token
   ```

   `node join` 写入 `/var/lib/agent-groups-node/node.json`（0600，含长期 node token），只做注册；实际连接由 `ag node run` 建立（`wss(s)://<domain>/api/v1/nodes/ws`，Node 只出站，无入站端口）。同一台机器再次 join 会注册新节点，旧节点需撤销。
2. 参考 Node systemd unit（按本机用户/路径/运行时调整；用户级 unit 可由上面的 `scripts/install-node.sh` 生成）：

   ```ini
   [Unit]
   Description=Agent Groups Node
   After=network-online.target
   Wants=network-online.target

   [Service]
   Type=simple
   User=root
   Group=root
   WorkingDirectory=/opt/agent-groups
   Environment=HOME=/root
   Environment=AG_NODE_WORKSPACE_ROOT=/var/lib/agent-groups-workspace
   Environment=PATH=/usr/local/bin:/usr/bin:/bin
   EnvironmentFile=-/etc/agent-groups/env
   ExecStart=/opt/agent-groups/bin/agent-groups node run --data-dir /var/lib/agent-groups-node
   Restart=on-failure
   RestartSec=5
   TimeoutStopSec=60
   KillMode=mixed
   UMask=0077
   NoNewPrivileges=true

   [Install]
   WantedBy=multi-user.target
   ```

   - 示例与 Hub 一样当前是 `User=root`（已接受决策，见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策)）；专用非 root 用户、`HOME`/`PATH` 与目录属主的收紧只是可选加固，同 §5。
   - `PATH` 与 `HOME` 必须能看见已安装并登录的 runtime CLI（`claude`、`codex`、`pi`、`dsh`、`opencode`），且 CLI 的登录态属于运行服务的同一用户，否则 Hub 报 `RUNTIME_UNAVAILABLE`。
   - 远端 Node 的 provider 凭据也通过本机 `/etc/agent-groups/env`（0600）注入；修改后重启该 Node 服务。
   - 日志：`journalctl -u <node-service> -f`；Node 状态页应显示在线并上报 runtime/模型。

### 9.2 节点升级

- **Hub 托管产物**：`scripts/deploy.sh <version>` 在本地存在 `dist/node/<version>/manifest.json` 时上传到 `<dataDir>/node-dist/<version>/`（平台：linux-amd64、linux-arm64、darwin-amd64、darwin-arm64；`make release VERSION=<version>`（含主二进制）或 `make node-dist VERSION=<version>` / `scripts/build-node-dist.sh <version>` 生成；与主二进制共用 `scripts/lib/gobuild.sh` 可复现 flags；manifest 记录 size/sha256）。
- **Boss 下发自更新**：在 Hub「设置 → 执行节点」里对显示「更新」的在线节点点「更新」（`POST /api/v1/nodes/<id>/update`）。节点用自己的 node token 从 `/api/v1/node-dist/<version>/<platform>` 下载，校验 size 与 sha256、chmod 0755、在可执行文件同目录写临时文件；替换前先运行一次有界的 `<artifact> version` 预检，确认能执行且上报目标版本；然后把当前可执行文件原子备份为 `<exe>.prev`、写入待健康状态 `<exe>.update.json`，再原子 rename 覆盖可执行文件并 `syscall.Exec` 原地重启（PID 不变，systemd/launchd 无需改配置）。
  - **启动健康检查与自动回退**：新版本启动后必须在 30s 内完成 `node.hello`/`node.welcome` 握手才算健康；启动返回错误、超时未连上 Hub、或崩溃后由 systemd `Restart=on-failure` 重启（尝试次数有上限，不会对坏版本无限重启）会自动把 `.prev` 原子换回、清掉待健康状态并 re-exec 旧版本。旧版本重连后补发 `UPDATE_FAILED` ack（针对原 update commandId），Hub 记录日志并写失败审计。健康更新保留 `.prev` 供手动回退。回退成功后 `.prev` 被消费；下一次更新会重新备份当前版本。
  - **手动/远程回退**：节点本地执行 `ag node update --rollback`（恢复 `<exe>.prev` 并清理状态；无 `.prev` 返回清晰错误；随后按需重启 Node 服务）；或 Boss 调 `POST /api/v1/nodes/<id>/update`，body `{"action":"rollback"}` 向在线节点下发 `node.update` rollback 帧（节点恢复 `.prev` 并 re-exec；无 `.prev` 时 ack `UPDATE_FAILED`）。旧版 Hub 没有 rollback action，旧版 Node 会把 rollback 帧当无效 update 拒绝，均不影响当前二进制。
  - 前提：Node 服务用户对可执行文件所在目录有写权限（二进制、`.prev`、`.update.json`、临时文件）；下载/校验/预检失败会保留旧二进制并报 `UPDATE_FAILED`；systemd 参考 unit 的 `Restart=on-failure` 让崩溃后的下一次启动触发有界回退。
  - 早于 `node.update` 的旧节点不认识该帧，需手工升级一次：停服务 → 替换 `/opt/agent-groups/bin/agent-groups` 为同版本构建产物 → 启动。升级到本版本后，后续更新才带 `.prev`/健康检查/回退。
  - 兼容范围：`internal/version/compat.go` 当前声明 Hub 兼容 Node `>=0.2.0 <0.3.0`（同构建标签兼容）；不兼容节点仍可连接但禁止创建/启动新 agent（`NODE_VERSION_INCOMPATIBLE`）。升级 Hub 后应尽快升级 Node；协议不匹配会以 `PROTOCOL_MISMATCH` 断开。
- **撤销节点**：见 §8（Node token 轮换）；撤销后记得 `systemctl disable --now <node-service>`，否则旧服务可能反复重连失败；要再当节点就重新 join。

### 9.3 macOS：仓库路径与 TCC 授权

如果仓库放在 macOS 的 `~/Desktop` 等 TCC 受保护目录，而构建出的二进制是 adhoc 签名，每次重新构建 CDHash 都会变，系统会反复询问对该目录的访问授权（`launchd` 拉起的 Node 与它启动的 shell/git 都会触发）。

建议：把仓库与 worktree 移到非受保护目录（如 `~/agent-group`），数据目录与二进制不用动。迁移后需要修复 worktree 的双向指针（在仓库根跑一次 `git worktree repair`）、重建指向绝对路径的 `node_modules` 软链（优先用相对软链）、并更新各 worktree 的 `.dev/env.sh`。`scripts/dev/migrate-repo.sh` 可以先 dry-run 清点再 `--apply` 统一处理。迁移完成前不删除旧目录；需要时可先做一份 APFS clone 备份，并在低负载窗口进行。

### 9.4 卸载与重装

`scripts/uninstall-node.sh` 是 `scripts/install-node.sh` 的对口卸载（用户级，非交互、幂等）：停用并删除服务（macOS LaunchAgent plist / Linux systemd `--user` 或 `--system` unit）、删除 `~/.local/bin/{ag,agent-groups}`、清掉安装脚本写进 shell rc 的 PATH 块。**节点数据默认保留**。

```bash
# 1) 先在 Hub 撤销该节点：设置 → 执行节点 → 撤销（或 DELETE /api/v1/nodes/<node-id>，带 boss token）。
#    脚本不自己调 Hub，只打印提示（有 node.json 时带上 nodeId / hubUrl，不打印 token）。
# 2) 在 Node 主机卸载（默认保留 <data-dir> 与 workspace root）：
scripts/uninstall-node.sh
# 只留二进制或只留 PATH 块：
scripts/uninstall-node.sh --keep-binary --keep-path
# 真的要清数据（删除前会打印将删的路径；--dry-run 只打印不删）：
scripts/uninstall-node.sh --purge-data
# 只看计划：
scripts/uninstall-node.sh --dry-run
```

- 默认数据目录 `$AG_NODE_HOME` 或 `~/.agent-groups-node`（`node.json` 里有 node token）、工作区 `$AG_NODE_WORKSPACE_ROOT` 或 `~/.agent-groups-workspace`；`--data-dir` / `--workspace-root` / `--install-dir` 可改（与安装脚本同一默认值）。只有 `--purge-data` 会删这两个目录；它拒绝 `/`、`$HOME` 或空路径，且在任何改动之前先校验。
- 幂等：服务文件、二进制、PATH 块本来就不在时照常 exit 0；没有可停的服务也不会报错。
- 重装 = 重新跑 `scripts/install-node.sh`（`--binary` 或 `--version`，见 §9.1）。若卸载时保留了数据（`node.json` 还在），重装不要带 `--join-token`（带了也只会提示 already joined，除非 `--rejoin`）；服务继续用原 node token 连接，无需重新在 Hub 注册。
- 自测：`bash scripts/test-uninstall-node.sh`（临时 HOME + stub `uname`/`launchctl`/`systemctl`，不碰真实系统；已接入 `make test-helpers`）。
- 手工方式（root/systemd 系统级、`/opt/agent-groups` 等自定义路径）与 Hub 侧卸载见 §10。
- 逐项检查清单见 §12。

## 10. 卸载与数据保留

先明确要保留什么；**未经 Boss 明确确认，不删除正式数据、备份和凭据**。

```bash
# 1) 停止并禁用服务
systemctl disable --now agent-groups-hub
# 共享主机上 Caddy 可能还服务 previews/其他站点，确认后再决定是否停：
# systemctl disable --now caddy

# 2) 移除 unit（以及自定义 drop-in）
rm -f /etc/systemd/system/agent-groups-hub.service
systemctl daemon-reload

# 3) 移除程序与 release（只含二进制，不含数据）
rm -rf /opt/agent-groups

# 4) 凭据文件按需保留或安全删除（不在备份内，删除前确认没有其他服务使用）
# rm -f /etc/agent-groups/env
```

保留项（默认保留，直到 Boss 明确批准清理）：

| 路径 | 内容 | 说明 |
|---|---|---|
| `/var/lib/agent-groups` | Hub 数据目录（DB、消息、知识、项目、agent token、workspaces、node-dist、logs） | 正式数据；包含敏感信息 |
| `/var/lib/agent-groups-node` | 本机自动 Node 的 `node.json`/状态 | 含 node token |
| `/var/backups/agent-groups/` | 部署前/手工一致快照（`data-<UTC>.tgz` + `.sha256`，最近 10 对 + 手工快照） | 目录 0700、文件 0600；含敏感数据；不含 workspaces/node-dist/obs/images/logs/tmp（§7） |
| `<dataDir>/workspaces` | agent 工作区（在数据目录内） | 随数据目录保留；**不在部署备份内** |

- 远端 Node：先在 Hub 撤销节点（否则 Hub 侧留一条离线节点记录）；用户级安装（§9.1）直接跑 `scripts/uninstall-node.sh`，一次完成停服务、删二进制、清 PATH 块（数据默认保留，见 §9.4）。手工 / 系统级 unit 按上表逐项：停用并删除 node unit、二进制、`/var/lib/agent-groups-node`（含 node token）和 workspace 根（按需）。被撤销节点的 pending delivery 已失败，agent 状态为 stopped（session 保留在 Hub 侧）。
- 备份保留：仓库没有自动清理/异地流程；清理备份前确认至少保留一份可恢复副本并记为脱敏记录。
- Caddy：`/etc/caddy/Caddyfile` 若还服务 preview，不要直接删；删除生产域名块后 `caddy validate` + `systemctl reload caddy`。

## 11. 已知缺口与后续项

- 已修核心项：一致 SQLite 备份（`sqlite3 .backup`）、备份权限 0700/0600 与 sha256、恢复脚本 `scripts/restore-backup.sh` 与隔离回归测试 `scripts/test-deploy-backup.sh`、健康检查失败时按 schema 版本决定自动回滚或停止并给人工指引（§1、§6.3、§7）。
- 仍待补：周期/异地备份与自动恢复演练；`workspaces/`、`images/` 的单独备份策略（§7.1）。
- SEC-1：官方部署以 root 运行已接受（风险与限制见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策)；runbook §1、§5 已对齐）；非 root 专用用户与 systemd 加固仅作可选运维缓解建议，未纳入默认部署。
- 监控告警、日志轮转配置说明仍待补（§1、§5）。
- CI/发布门禁：仓库文件已补 `.github/workflows/ci.yml`（PR/main CI）与 `release.yml` 门禁（ancestry → 同 SHA verify → build → deploy，`environment: production`）；仍需 GitHub 管理员在远端配置 `production` required reviewers、分支保护与 required checks，并完成首次运行及失败阻断演练（当前 private 仓库，当前仓库为 private，这些远端配置暂不做）；同 SHA 证据仍按 release.md 检查表人工留存。
- 真实 runtime 证据：真实 runtime smoke 默认 skip；受影响 runtime 的真实两轮+重启恢复证据按 [release.md](release.md) 检查表逐条记录，不能拿 fake runtime（e2e/distributed）代替。
- Node 自更新已修核心项：Node 自更新保留 `.prev`、替换前 `version` 预检、30s 健康检查与自动回退（启动失败/超时/崩溃重启有界重试，避免坏版本循环）、`ag node update --rollback` 与 Hub rollback action、失败 ack 日志/审计（§9.2）；首次从旧节点升级仍需手工一次、旧版本无 `.prev` 时无法自动回退。
- 发布构建：已收敛为单一发布入口 `make release VERSION=<version>`（显式 linux/amd64、`CGO_ENABLED=0`、`-trimpath`、`-buildvcs=false`，与 `make build`/`build-linux`/`node-dist` 共用 `scripts/lib/gobuild.sh`；产出 checksum 与确定性 `dist/build-info.json`）；workflow actions 固定 commit SHA，Node/pnpm 版本取 `.nvmrc`/`packageManager`；`deploy.sh`/`preview.sh` 复用 `scripts/lib/sha256.sh`（macOS 无 `sha256sum` 可用 `shasum`/`openssl`）。
- LICENSE 等（单独决策）：、版本来源单一化、CHANGELOG；本页不涉及。

## 12. 安装 / 卸载检查清单（可复制）

按角色照抄勾选；命令与 §4 / §9 / §10 一致，细节与回滚见对应小节。

### Hub 主机：首次安装（§4）

- [ ] 主机前置：Linux + systemd、`bash`/`curl`/`tar`/`sqlite3`/`journalctl`、SSH、Caddy v2；放行 22/80/443，`4517` 不对外；时钟已 NTP 同步（§2）
- [ ] 备份：已有数据先留一份一致快照（`scripts/backup-data.sh` 或 `deploy.sh` 自动），确认 `/var/backups/agent-groups/` 有最新 `.tgz` + `.tgz.sha256`（§7）
- [ ] 目录：`/opt/agent-groups/releases`、`/var/lib/agent-groups`、`/var/backups/agent-groups`（§4.1）
- [ ] unit：`install -m 0644 deploy/agent-groups-hub.service /etc/systemd/system/` → 改 `--public-url` → `systemctl daemon-reload`
- [ ] Caddy：`deploy/Caddyfile` 改成真实 `<domain>` → `install` → `caddy validate` → `systemctl enable --now caddy`（改配置用 `reload`）
- [ ] 凭据：`/etc/agent-groups/env` 0600 root:root，只放用到的 provider key；不写进 unit / 仓库 / 聊天（§4.2）
- [ ] 首次部署：`release.yml`（常规）或紧急时 `scripts/deploy.sh <version>`；输出含备份路径与健康检查结果
- [ ] 首次登录：`journalctl -u agent-groups-hub --no-pager | grep -m1 'open:'` 拿一次性链接，完成后到设置页「刷新 token」（§4.3、§8）
- [ ] 验证：本机 `curl -fsS http://127.0.0.1:4517/api/v1/health` 与 `https://<domain>/api/v1/health` 的 `data.version` 对得上；`systemctl is-active agent-groups-hub`；日志无启动错误；设置 → 执行节点里本机 Node 在线（§4.4）
- [ ] 回滚准备：记下上一 release 与最新备份路径（§6.3）

### Hub 主机：升级 / 回滚（§6）

- [ ] 升级前：同 SHA `make verify` 证据按 [release.md](release.md) 检查表留存
- [ ] 升级：`release.yml`（常规）或 `scripts/deploy.sh <version>`（紧急）；确认 `data.version` 与日志
- [ ] 健康失败：按 §6.3 决策树——DB schema 未变可自动回滚到上一 release；schema 已变不自动回滚，停服并按输出用 `scripts/restore-backup.sh`（§7.4）
- [ ] 回滚后复核：`/api/v1/health`、`journalctl -u agent-groups-hub -n 100`、数据目录权限 0700

### Hub 主机：卸载（§10）

- [ ] 先确认保留什么：`/var/lib/agent-groups`、`/var/backups/agent-groups`、`/etc/agent-groups/env` 默认保留
- [ ] 停用并删 unit：`systemctl disable --now agent-groups-hub` → 删 `/etc/systemd/system/agent-groups-hub.service` → `systemctl daemon-reload`；Caddy 按需（共享主机先确认不影响其他站点）
- [ ] `/opt/agent-groups` 可删（只有二进制/release，不含数据）
- [ ] 本机 Node：先在 Hub 撤销节点，再按 §9.4 / `scripts/uninstall-node.sh` 清理

### 远端 Node：安装（§9.1）

- [ ] Hub「设置 → 执行节点 → 添加节点」生成一次性 join token 与 `ag node join ...` 命令（15 分钟内有效、只显示一次）
- [ ] 目标机上有同版本产物：`dist/node/<version>/agent-groups-<platform>`（`make release` / `make node-dist`）或本机 `make build` 的 `bin/agent-groups`
- [ ] 先看计划：`scripts/install-node.sh --binary <path> --hub-url https://<domain> --join-token '<token>' --node-name '<name>' --dry-run`
- [ ] 正式执行（去掉 `--dry-run`）：装 `~/.local/bin/{agent-groups,ag}`、写并加载用户服务（macOS LaunchAgent / Linux systemd `--user`）、幂等加 PATH、跑一次 `ag node join`
- [ ] 需要系统级 unit（root，如 `/var/lib/agent-groups-node`）：用 `--system`，或按 §9.1 手工 unit
- [ ] 验证：`ag node status --data-dir ~/.agent-groups-node`；Hub 设置 → 执行节点里新节点在线；服务日志 `<data-dir>/logs/node.out.log` / `node.err.log`（或 `journalctl --user -u agent-groups-node -f`）；新开终端 `command -v ag` 指向 `~/.local/bin/ag`（`--no-path` 时自行加 PATH）
- [ ] 节点主机 `PATH`/`HOME` 能看见已登录的 runtime CLI，否则 Hub 报 `RUNTIME_UNAVAILABLE`（§9.1）

### 远端 Node：升级 / 回滚（§9.2）

- [ ] Boss 在 Hub 设置 → 执行节点点「更新」；节点自己下载并校验 sha256/size、预检 `version`、保留 `.prev`、30s 健康检查失败自动回退
- [ ] 手工回退：节点主机 `ag node update --rollback`（或 Hub rollback action）；随后按需重启 Node 服务
- [ ] 旧节点（早于 `node.update`）需手工升级一次

### 远端 Node：卸载 / 重装（§9.4）

- [ ] 先在 Hub 撤销节点：设置 → 执行节点 → 撤销（`DELETE /api/v1/nodes/<node-id>` 带 boss token）；否则 Hub 侧留离线节点、pending delivery 会失败
- [ ] 看计划：`scripts/uninstall-node.sh --dry-run`，再执行 `scripts/uninstall-node.sh`（默认停/删服务、删 `ag`+`agent-groups`、清 shell rc 的 PATH 块，**数据保留**）
- [ ] 只留二进制 / 只留 PATH 块：`--keep-binary` / `--keep-path`
- [ ] 真的要清数据才 `--purge-data`（会打印将删的 `<data-dir>` 与 workspace root；不会删 `/`、`$HOME` 或空路径）
- [ ] 验证：服务文件不在（`~/Library/LaunchAgents/com.agent-groups.node.plist` 或 `~/.config/systemd/user/agent-groups-node.service`）、`~/.local/bin/{ag,agent-groups}` 已删、shell rc 里没有 `agent-groups node installer: PATH` 行、Hub 节点列表已撤销
- [ ] 重装 = 重新跑 `scripts/install-node.sh`：保留 `node.json`（旧 node token 仍有效）时不要带 `--join-token`；已在 Hub 撤销、要重新注册时，从 Hub 重新生成 join token 并加 `--rejoin`
