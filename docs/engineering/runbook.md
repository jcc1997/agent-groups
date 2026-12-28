# 运维 runbook（安装、升级、备份恢复、凭据、卸载）

2026-12-28 · 对应全局静态 review ENG-05（runbook）与 ENG-06（真实 runtime 证据检查表，见 [release.md](release.md)）。发布原则和检查表见 [release.md](release.md)，本地验证入口见 [ci.md](ci.md)，安全边界见 [SECURITY.md](../../SECURITY.md)。

本页命令与仓库现有脚本/配置一致：`scripts/deploy.sh`、`scripts/build-node-dist.sh`、`deploy/agent-groups-hub.service`、`deploy/Caddyfile`、`.github/workflows/release.yml`。任何一步都不能拿正式环境做试验；发布、回退和正式数据操作都要 Boss 另行授权。占位符：`<domain>`、`<version>`、`<sha>`、`<token>`、`<provider-key>`、`<host>`，不要写真实凭据。

## 1. 现状与待加固项（先读）

下表区分**仓库当前行为（as-is）**和**安全目标/待改进项**。未实现的不要当成已完成，也不要在操作中假设已经加固。

| 项 | 现状（as-is） | 安全目标 / 待改进（尚未实现） |
|---|---|---|
| 服务用户 | `deploy/agent-groups-hub.service` 是 `User=root`、`Group=root`、`Environment=HOME=/root`；`scripts/deploy.sh` 默认 `DEPLOY_USER=root`；本机自动 Node 和 runtime CLI 都以同一用户运行 | 专用非 root 用户（如 `agentgroups`）+ systemd 隔离（`UMask=0077`、`NoNewPrivileges`、`ProtectSystem`、`PrivateTmp`、`ReadWritePaths`）属 SEC-1 / ENG-15 后续项，仓库未应用（见 §5） |
| 凭据注入 | unit 已带 `EnvironmentFile=-/etc/agent-groups/env`（可选文件，不存在不报错）；文件本身、内容与轮换仍需人工维护（本页 §4、§8） | 自动生成/轮换计划任务未实现 |
| 主机安装 | 仓库只有 unit、Caddyfile、部署与构建脚本，没有安装器；unit 需人工安装，`scripts/deploy.sh` 假定 unit 已装好 | 自动安装器未实现 |
| 部署前备份 | `scripts/deploy.sh` 在主机上把整个 `DATA_DIR` 打成 `/var/backups/agent-groups/data-<UTC>.tgz`，保留最近 10 份；备份时 Hub 仍在运行（SQLite WAL 的在线 tar，不保证一致性），脚本不写 sha256、不收紧备份目录/文件权限 | 一致性备份（停写或 SQLite 备份 API）、备份 0600/目录 0700、sha256、周期/异地备份和恢复脚本属 ENG-04 / REL-2 后续项 |
| 健康检查失败 | `scripts/deploy.sh` 只把 `current` 切回上一个 release 并重启，**不回滚数据**；如果新版本已跑过 DB migration，旧二进制打开新库会被拒绝（`database schema vN is newer than supported`） | 脚本判断 schema 后再决定是否自动回滚属 ENG-03 后续项；当前按 §6 决策树人工处理 |
| 节点升级 | Hub 托管 `<dataDir>/node-dist/<version>/`，Boss 在界面点「更新」下发 `node.update`；节点自更新成功后原地 re-exec，**没有自动回滚**（REL-4）；早于 `node.update` 的旧节点需手工升级一次 | 节点自更新回滚未实现 |
| 发布门禁 | `.github/workflows/release.yml` 的 `v*` 标签/手动触发经 `ancestry`（发布提交须是 `origin/main` 与 `origin/restart` 的祖先）→ `verify`（同 SHA 完整 `make verify`）→ `build` → `deploy`（`environment: production`）；`deploy` 只使用 build 产物并校验 checksum 与同 SHA（ENG-02，仓库文件已实现） | `production` 的 required reviewers、分支保护与 required checks 仍需 GitHub 管理员在远端 Settings 配置（未配置时无审批/保护）；发布前同 SHA `make verify` 证据仍按 release.md 检查表人工留存 |
| Boss token 找回 | 首次启动只打印一次；设置页可「刷新 token」；**没有 CLI 找回/重置** | — |
| 监控/告警 | 无；看 `journalctl -u agent-groups-hub` 与 `<dataDir>/logs/hub.log` | 监控告警、周期健康检查未实现（ENG-15） |
| 工具依赖 | `scripts/deploy.sh` 在操作机调用 `sha256sum`（macOS 默认没有）；需要 `ssh`、`scp` | 兼容 `shasum` 的单一 helper 属 ENG-07 后续项 |

## 2. 主机前置

### 2.1 三类机器

| 角色 | 需要 |
|---|---|
| 构建机（CI 或本地） | Go 1.27+（`go.mod`）、Node 24 + pnpm 10、git；Linux 上可用 `make build`，macOS 构建发往 Linux 的二进制用 `make build-linux` |
| 操作机（跑 `scripts/deploy.sh`） | bash、`ssh`、`scp`、`tar`、`mktemp`、GNU `sha256sum`（Linux；macOS 缺 `sha256sum` 是已知限制）；到 Hub 主机的 SSH 私钥文件，且主机公钥已在 `~/.ssh/known_hosts`（脚本用 `StrictHostKeyChecking=yes`） |
| Hub 主机 | Linux + systemd、`bash`、`curl`、`tar`、`findutils`/`coreutils`、`journalctl`、`systemctl`、SSH 服务、`git`（可选；缺失只让自动 git 记录错误，不影响 Hub）、Caddy v2（Caddyfile 反代 + 自动 TLS） |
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
| `/var/lib/agent-groups/workspaces` | unit 里的 `AG_NODE_WORKSPACE_ROOT`（本机 Node 的 agent 工作区） | 在数据目录内，随备份覆盖 |
| `/var/lib/agent-groups/node-dist/<version>/` | Hub 托管的 Node 更新产物（manifest + 各平台二进制） | `deploy.sh` 在 `dist/node/<version>/manifest.json` 存在时上传 |
| `/var/backups/agent-groups/data-<UTC>.tgz` | `deploy.sh` 部署前快照 | 保留最近 10 份；当前不写 sha256、不收紧权限（§1） |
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
install -m 0644 deploy/agent-groups-hub.service /etc/systemd/system/agent-groups-hub.service
# 新主机/新域名：改 /etc/systemd/system/agent-groups-hub.service 里的 --public-url
# 以及 /etc/caddy/Caddyfile 里的域名；其余路径与端口与脚本默认一致
systemctl daemon-reload
```

- 当前 unit 已包含 `EnvironmentFile=-/etc/agent-groups/env`（文件不存在不会报错）。如果主机上是旧版 unit，重新覆盖安装后再 `systemctl daemon-reload`。
- `deploy/agent-groups-hub.service` 目前仍是 `User=root` / `Group=root` / `HOME=/root`；收紧到非 root 用户是 §5 的后续项，不是现状。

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
# ANTHROPIC_API_KEY=<provider-key>
# OPENAI_API_KEY=<provider-key>
# DEEPSEEK_API_KEY=<provider-key>
```

- 变量名按 runtime/provider 实际需要设置（代码/文档中出现的有 `OPENCODE_API_KEY`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`、`DEEPSEEK_API_KEY`；T3 真实试跑记录见 [2026-12-27-t3.md](../project/trials/2026-12-27-t3.md)）。
- 不要在 `/etc/agent-groups/env` 或生产环境设置 `AG_E2E_FAKE_RUNTIME`、`AG_FAKE_SCRIPT` 等测试变量。
- 修改 env 文件后需要重启服务才会重新读取（§8）。**不要把 `systemctl show` 的 Environment 输出贴到日志/聊天**（可能包含环境变量值）。

### 4.3 首次部署与首次启动 token

在操作机（或由推送 `v*` 标签 / 手动触发 `.github/workflows/release.yml`）执行，前提是主机已按 4.1 装好 unit：

```bash
# Linux 构建机：
make build VERSION=<version>
# 或 macOS 构建机（产物 bin/agent-groups-linux-amd64）：
make build-linux VERSION=<version>

# 操作机：先确认 ssh 连通与 known_hosts 已固定主机公钥
DEPLOY_HOST=<host> DEPLOY_USER=root \
DEPLOY_SSH_KEY="$HOME/.ssh/deploy_key" \
DEPLOY_BIN=bin/agent-groups-linux-amd64 \
scripts/deploy.sh <version>          # Linux 上用 make build 时 DEPLOY_BIN 可省略
```

CI 发布需要仓库 Secrets `DEPLOY_SSH_KEY`（部署私钥）与 `DEPLOY_KNOWN_HOSTS`（`ssh-keyscan -t ed25519 <host>` 的结果）；CI 在 Linux 上执行 `make build`，`DEPLOY_BIN` 用默认的 `bin/agent-groups`。

`scripts/deploy.sh` 做的事：校验 version 标签（`[A-Za-z0-9._-]`）与本地二进制 → 远端建目录、`chmod 700 DATA_DIR`、对非空数据目录做 `data-<STAMP>.tgz` 快照（保留 10 份）→ scp 二进制到新 release → 原子切 `current` → `systemctl daemon-reload && systemctl enable agent-groups-hub && systemctl restart agent-groups-hub` → 每秒轮询 `http://127.0.0.1:4517/api/v1/health` 最多 45 次，响应里必须出现 `"version":"<version>"` → 失败打印最近 30 行 journal 并（仅）把 `current` 切回上一个 release 再重启 → 成功后清理旧 release → 若本地有 `dist/node/<version>/manifest.json`，上传 `node-dist`。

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

## 5. 专用非 root 用户（现状 vs 推荐配置）

**现状**：unit 以 `User=root`、`Group=root`、`HOME=/root` 运行；`scripts/deploy.sh` 默认 `DEPLOY_USER=root`；数据目录 `/var/lib/agent-groups` 和 `/var/lib/agent-groups-node` 实际由 root 拥有；systemd 隔离指令未设置。SEC-1 / ENG-15 尚未落地，本 runbook 不假装它已完成。

**推荐目标（未来 SEC-1 落地时采用；当前仓库未自动化，需人工并单独授权）**：

- 建专用用户与组（如 `useradd --system --home-dir /var/lib/agent-groups --shell /usr/sbin/nologin agentgroups`），把它需要读写的目录改为该用户拥有：`/var/lib/agent-groups`（含 `workspaces/`）、`/var/lib/agent-groups-node`、`/opt/agent-groups/releases` 及父目录（发布由部署用户解包）；`/etc/agent-groups/env` 仍可保持 root:root 0600（systemd 先以 root 读取再降权）。
- 用 systemd drop-in（或改过的 unit）覆盖 `User=`、`Group=`、`Environment=HOME=...`，并补 `UMask=0077`、`NoNewPrivileges=true`、`ProtectSystem=strict`、`PrivateTmp=true`、`ReadWritePaths=/var/lib/agent-groups /var/lib/agent-groups-node` 等；`Environment=PATH=` 要包含 runtime CLI（`claude`/`codex`/`pi`/`dsh`/`opencode`）所在目录，且 CLI 的登录态要放在该用户的 HOME/配置下（否则会 `RUNTIME_UNAVAILABLE`）。
- 本机 Node 自更新会在当前可执行文件同目录写临时文件并 rename，因此该用户需要对 `/opt/agent-groups/releases/*/agent-groups` 所在目录有写权限（或将来改为禁用自更新、手工升级）。
- 验证：`systemctl cat agent-groups-hub` 确认 User/Group/drop-in；`ps -o user,cmd -C agent-groups` 确认进程与派生的 node/runtime 都跑在该用户下；确认数据目录和 `node-dist` 权限正确。

**当前不推荐的替代**：不要直接改 `/etc/passwd` 或无故 `chown` 生产目录来“看起来像已加固”；改用户前先按 §7 备份，并安排停服窗口（切换属主期间服务需重启）。

## 6. 日常升级与回滚决策树

### 6.1 发布前（与 release.md 检查表一致）

1. 固定候选完整 SHA，在**同一 SHA**、干净检出上跑 `make verify`（`umask 022`），保存日志与 SHA；`release.yml` 的 `verify` job 也会在同一 SHA 自动跑完整 `make verify` 并留存 `release-verify-log` artifact，但同 SHA 证据仍须按 release.md 检查表人工留存/核对，且部署需经过 `production` environment 审批（required reviewers 需管理员在 GitHub 远端配置）。
2. 判断候选是否包含 SQLite schema migration：看 diff 是否改了 `internal/infra/sqlite/schema.sql` 或向 `internal/infra/sqlite/db.go` 的 `migrations` 追加了迁移（发布前改 `schema.sql`，发布后只追加 `db.go` 迁移；当前 `user_version = 100`）。有迁移时旧二进制打开新库会被拒绝。
3. 确认退路：按 §7 校验备份可读，必要时另做一份一致快照；明确回退人和停止条件。
4. 取得 Boss 对版本、环境和回退边界的授权；不能拿正式标签演练。
5. 记录：版本标签、SHA、上一稳定版本、操作者、回退人、备份文件路径/sha256、已知未验证项。

### 6.2 升级

首选 CI：推送 `v*` 标签或手动触发 `.github/workflows/release.yml`（两者都会在 ancestry 与同 SHA verify 通过后进入 `production` environment 审批再部署到默认主机；需要 `DEPLOY_SSH_KEY`/`DEPLOY_KNOWN_HOSTS` secrets，且管理员已在 GitHub 远端配置 `production` 的 required reviewers）。手工等价：

```bash
# 构建机
make build VERSION=<version>            # Linux（macOS 用 make build-linux VERSION=<version>）
make node-dist VERSION=<version>        # 可选：生成 dist/node/<version>/（manifest + 4 平台）
# 操作机（在仓库检出目录，包含 dist/node/<version>/ 时 deploy.sh 会自动上传 node-dist）
DEPLOY_HOST=<host> DEPLOY_USER=root DEPLOY_SSH_KEY="$HOME/.ssh/deploy_key" \
DEPLOY_BIN=bin/agent-groups-linux-amd64 \
scripts/deploy.sh <version>
```

`deploy.sh` 成功后：

- 核对 `curl -fsS https://<domain>/api/v1/health` 的 `data.version` 等于 `<version>`。
- 看 `journalctl -u agent-groups-hub -n 100 --no-pager` 与 `<dataDir>/logs/hub.log` 无迁移/启动错误。
- 在页面/API 确认执行节点重新连接并在线；按 release.md 走一遍「请求 → 验收」最短路径，记录时间、版本与脱敏证据。
- 若脚本在 `node-dist` 上传阶段失败：**主二进制已切到新版本**，流水线会红但生产已变更；记录这一点，检查远端 `DATA_DIR/node-dist/`，手工补上传或重跑对应步骤，不要以为整个发布已回滚。

### 6.3 回滚决策树

出现版本不符、主路径失败、重复副作用、异常写入、健康检查失败时，按下表判断：

```
部署后 /api/v1/health 的 version == <version>？
├─ 是 → 核对节点在线与最短路径；异常按业务回退（下一行）
└─ 否（或部署后主路径失败）
   ├─ 候选没有 schema migration（DB 版本未前进）
   │   ├─ 健康检查失败：deploy.sh 已自动 ln current→prev 并重启；确认 `/api/v1/health` 回到上一版本，看日志定位原因
   │   └─ 健康通过但业务需回滚：手工切回上一个 release（下面命令），旧版可读旧数据
   └─ 候选做了 schema migration（或不确定）
       ├─ 旧二进制可能起不来：journal 出现 `database schema vN is newer than supported vN` 或反复重启
       ├─ 先 `systemctl stop agent-groups-hub` 停止写入/重启循环，不要直接覆盖数据库
       └─ 交 Boss 决定（见下）
```

- **数据兼容（无迁移）**：手工切回上一 release 并重启，再重跑核对：

  ```bash
  ls -1dt /opt/agent-groups/releases/* | head
  ln -sfn /opt/agent-groups/releases/<上一个release> /opt/agent-groups/current
  systemctl restart agent-groups-hub
  curl -fsS http://127.0.0.1:4517/api/v1/health
  ```

- **数据不兼容（已迁移）**：`deploy.sh` 的自动回滚只切二进制，不会回滚数据；切回旧版后旧进程可能直接拒绝启动。按 release.md「数据不兼容：先停止写入，交 Boss 决定，不直接覆盖数据库」，二选一：
  - **向前修复**：把 `current` 指回新版本（或更新的修复版本 release），`systemctl restart agent-groups-hub`，恢复服务后核对；
  - **恢复备份 + 旧二进制**：仅在 Boss 明确授权后，按 §7.4 用部署前快照恢复（会丢失快照之后写入的数据），再切回上一 release 并核对。
- **代码回退**：代码可以单独回退，已合入的回归测试保留（release.md）。

## 7. 备份、校验与恢复

### 7.1 现有机制（如实）

- 每次 `scripts/deploy.sh` 部署前，若 `/var/lib/agent-groups` 非空，在 Hub 主机上执行 `tar -C /var/lib -czf /var/backups/agent-groups/data-<STAMP>.tgz agent-groups`；按 mtime 只保留最近 10 份。
- 备份包含整个数据目录：`hub.db`（及 `-wal`/`-shm`）、`config.toml`、`.git/`、知识/项目、`agents/<id>.json`（agent token）、`workspaces/`、`node-dist/`、`images/`、`logs/` 等。**备份本身包含敏感数据**，等同数据目录保护。
- **限制（ENG-03 / ENG-04 未修前一直存在）**：
  - 打快照时 Hub 在运行，WAL 数据库的在线 tar 不保证一致性，极端情况下可能撕裂或丢最近事务；重要发布前建议按 7.2 做一次停服一致快照。
  - 脚本没有对备份目录设 0700、没有对 `.tgz` 设 0600、没有写 sha256；默认 umask 下备份文件可能被本机其他用户读取。
  - 没有周期备份、异地备份、恢复脚本或自动恢复演练。
  - 健康检查失败只回滚二进制，不回滚数据。
  - `/var/lib/agent-groups-node`（本机 Node 的 `node.json`/`state.json`）不在数据目录内，因此不在该备份里；丢失时 Hub 下次启动会重新注册本机 Node。

### 7.2 备份（推荐的手工一致快照）

```bash
# Hub 主机；停服会中断运行中的 turn 与自动 Node，安排在维护窗口并取得 Boss 授权
systemctl stop agent-groups-hub
umask 077
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
tar -C /var/lib -czf "/var/backups/agent-groups/manual-${STAMP}.tgz" agent-groups
sha256sum "/var/backups/agent-groups/manual-${STAMP}.tgz" \
  > "/var/backups/agent-groups/manual-${STAMP}.tgz.sha256"
chmod 700 /var/backups/agent-groups
chmod 600 /var/backups/agent-groups/*
systemctl start agent-groups-hub
curl -fsS http://127.0.0.1:4517/api/v1/health
```

- 记录备份文件名与 sha256；异地副本需在主机外另行加密保存（当前没有自动流程，且备份含凭据）。
- 如果只是为了发布前留退路且无法停服，至少执行上面的 `sha256sum`/`chmod 700/600`（对已有 `deploy.sh` 备份也适用），并知道 live tar 的一致性限制。

### 7.3 校验（不改生产数据）

```bash
# 1) 哈希一致
sha256sum -c /var/backups/agent-groups/<file>.tgz.sha256   # 对 deploy.sh 备份请先手动生成 .sha256
# 2) 归档可读且结构完整（应能看到 agent-groups/hub.db、agent-groups/config.toml 等）
tar -tzf /var/backups/agent-groups/<file>.tgz >/dev/null && echo archive-ok
tar -tzf /var/backups/agent-groups/<file>.tgz | head -40
# 3) 恢复演练：只在隔离目录/隔离主机解包，绝不覆盖生产数据目录
install -d -m 0700 /var/tmp/ag-restore-check
tar -C /var/tmp/ag-restore-check -xzf /var/backups/agent-groups/<file>.tgz
install -d -m 0700 /var/tmp/ag-restore-check/data
# 若主机有 sqlite3 CLI，可核对 schema 版本（不应高于目标二进制支持的版本）：
# sqlite3 /var/tmp/ag-restore-check/agent-groups/hub.db 'PRAGMA user_version;'
# 在隔离主机上用 --data-dir 启动一份临时 Hub 验证是否能起（不同端口，不碰生产目录与端口）
rm -rf /var/tmp/ag-restore-check
```

### 7.4 恢复

仅在 Boss 授权且已停写后执行；恢复会覆盖 `/var/lib/agent-groups` 并丢失快照之后的数据。

```bash
# Hub 主机
systemctl stop agent-groups-hub
# 1) 保留当前数据目录副本，不要直接删除
mv /var/lib/agent-groups "/var/lib/agent-groups.pre-restore-$(date -u +%Y%m%dT%H%M%SZ)"
# 2) 归档顶层目录是 agent-groups/，解到 /var/lib 即恢复 /var/lib/agent-groups
tar -C /var/lib -xzf /var/backups/agent-groups/<file>.tgz
chmod 700 /var/lib/agent-groups
# 3) 确认要运行的二进制与备份数据兼容（旧备份配旧二进制；新二进制会按 db.go 迁移向前升级）
readlink -f /opt/agent-groups/current
systemctl start agent-groups-hub
curl -fsS http://127.0.0.1:4517/api/v1/health
journalctl -u agent-groups-hub -n 100 --no-pager
```

- 数据兼容：旧格式（v1–99）数据目录启动时会被直接拒绝且不改动任何文件；更新版本的库被旧二进制打开会报 `database schema vN is newer than supported vN`。恢复旧备份后用**同代或更新的**二进制启动，不要用比备份 schema 更旧的二进制。
- `/var/lib/agent-groups-node` 不在归档中：若该目录仍在，保留即可（node.json 与 DB 里的 node 记录匹配即可重连）；若丢失，Hub 启动会自动重新注册本机 Node。
- 恢复后核对：版本、健康、节点在线、主要数据（项目/issue/消息）与最短路径。

## 8. 凭据与 token 轮换

- **Provider key（runtime 凭据）**：只放 `/etc/agent-groups/env`（0600 root:root），通过 unit 的 `EnvironmentFile=-/etc/agent-groups/env` 注入 Hub 及其本机 Node；远端 Node 用各自主机上的 `/etc/agent-groups/env`（或同名 0600 文件）注入其 Node 服务。轮换步骤：用 root 编辑器改 `/etc/agent-groups/env` 替换值 → 安排维护窗口（重启会中断运行中的 turn）→ `systemctl restart agent-groups-hub`（远端主机 `systemctl restart <node 服务>`）→ 跑一轮真实对话或看日志确认凭据生效 → 到 provider 侧吊销旧 key。不要把 key 写进 unit 的 `Environment=`、`ExecStart`、仓库或 shell 历史；不要执行会输出变量的调试命令。
- **Boss token**：设置页「刷新 token」（`POST /api/v1/token/rotate`，需当前 boss token；旧 token 立即失效，响应里只返回一次新 token，页面自动切换）。没有 CLI 找回/重置；浏览器里还有已登录会话时可在设置页复制访问链接；都没有时只能重置数据目录（会丢数据，需 Boss 授权）。
- **Node token**：没有独立轮换接口；轮换 = 在 Hub「设置 → 执行节点」撤销该节点（或 `DELETE /api/v1/nodes/<node-id>`，带 boss token），撤销会立即让该 node token 失效、停止该节点上的运行中 agent，并让未投递 delivery 失败；然后在该机器停用旧 node 服务并重新 `node join` 注册新节点。
- **Agent token**：存于 `<dataDir>/agents/<agentId>.json`（0600），不进日志、config 或自动 git；不要复制到仓库/截图/聊天。Agent 归档/删除走正常生命周期。
- **join token**：一次性、15 分钟内有效，只在界面显示一次（服务端只存哈希）；不写进 shell 历史/日志/截图。
- **上线前/清理后**：`/etc/agent-groups/env` 不进备份（备份只打 `/var/lib/agent-groups`），也不会被 `deploy.sh` 触碰；卸载时按 §10 处理。

## 9. Node 部署与升级

### 9.1 接入远端 Node

1. Hub「设置 → 执行节点 → 添加节点」生成一次性 join token 与命令（界面提示可能写成 `ag node join ...`，实际二进制名是构建产物 `agent-groups`）。
2. 在 Node 主机（以将来要运行它的同一用户，或当前默认 root）执行：

   ```bash
   install -d -m 0700 /var/lib/agent-groups-node /var/lib/agent-groups-workspace
   agent-groups node join --hub https://<domain> --token '<join-token>' \
     --name '<node-name>' --data-dir /var/lib/agent-groups-node \
     --workspace-root /var/lib/agent-groups-workspace
   agent-groups node status --data-dir /var/lib/agent-groups-node   # 不打印 token
   ```

   `node join` 写入 `/var/lib/agent-groups-node/node.json`（0600，含长期 node token），只做注册；实际连接由 `node run` 建立（`wss(s)://<domain>/api/v1/nodes/ws`，Node 只出站，无入站端口）。同一台机器再次 join 会注册新节点，旧节点需撤销。
3. 参考 Node systemd unit（仓库当前未内置 node unit，按本机用户/路径/运行时调整；示例从历史部署指南沿用）：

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

   - 示例与 Hub 一样当前是 `User=root`；专用非 root 用户、`HOME`/`PATH` 与目录属主的收紧同 §5。
   - `PATH` 与 `HOME` 必须能看见已安装并登录的 runtime CLI（`claude`、`codex`、`pi`、`dsh`、`opencode`），且 CLI 的登录态属于运行服务的同一用户，否则 Hub 报 `RUNTIME_UNAVAILABLE`。
   - 远端 Node 的 provider 凭据也通过本机 `/etc/agent-groups/env`（0600）注入；修改后重启该 Node 服务。
   - 日志：`journalctl -u <node-service> -f`；Node 状态页应显示在线并上报 runtime/模型。

### 9.2 节点升级

- **Hub 托管产物**：`scripts/deploy.sh <version>` 在本地存在 `dist/node/<version>/manifest.json` 时上传到 `<dataDir>/node-dist/<version>/`（平台：linux-amd64、linux-arm64、darwin-amd64、darwin-arm64；`make node-dist VERSION=<version>` 或 `scripts/build-node-dist.sh <version>` 生成；manifest 记录 size/sha256）。
- **Boss 下发自更新**：在 Hub「设置 → 执行节点」里对显示「更新」的在线节点点「更新」（`POST /api/v1/nodes/<id>/update`）。节点用自己的 node token 从 `/api/v1/node-dist/<version>/<platform>` 下载，校验 size 与 sha256、chmod 0755、在可执行文件同目录写临时文件并原子 rename 覆盖可执行文件，然后 `syscall.Exec` 原地重启（PID 不变，systemd/launchd 无需改配置），重连并上报新版本。
  - 前提：Node 服务用户对可执行文件所在目录有写权限；下载失败/校验失败会保留旧二进制并报 `UPDATE_FAILED`；**自更新没有自动回滚（REL-4）**，升级前保留上一版二进制副本，失败时停服换回旧二进制再启动。
  - 早于 `node.update` 的旧节点不认识该帧，需手工升级一次：停服务 → 替换 `/opt/agent-groups/bin/agent-groups` 为同版本构建产物 → 启动。
  - 兼容范围：`internal/version/compat.go` 当前声明 Hub 兼容 Node `>=1.0.1 <1.1.0`（同构建标签兼容）；不兼容节点仍可连接但禁止创建/启动新 agent（`NODE_VERSION_INCOMPATIBLE`）。升级 Hub 后应尽快升级 Node；协议不匹配会以 `PROTOCOL_MISMATCH` 断开。
- **撤销节点**：见 §8（Node token 轮换）；撤销后记得 `systemctl disable --now <node-service>`，否则旧服务可能反复重连失败；要再当节点就重新 join。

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
| `/var/backups/agent-groups/` | 部署前快照（最近 10 份 + 手工快照） | 含敏感数据；权限当前可能未收紧（§7） |
| `<dataDir>/workspaces` | agent 工作区（在数据目录内） | 随数据目录保留 |

- 远端 Node：先在 Hub 撤销节点，然后在该主机停用并删除 node unit、二进制、`/var/lib/agent-groups-node`（含 node token）和 workspace 根（按需）；被撤销节点的 pending delivery 已失败，agent 状态为 stopped（session 保留在 Hub 侧）。
- 备份保留：仓库没有自动清理/异地流程；清理备份前确认至少保留一份可恢复副本并记为脱敏记录。
- Caddy：`/etc/caddy/Caddyfile` 若还服务 preview，不要直接删；删除生产域名块后 `caddy validate` + `systemctl reload caddy`。

## 11. 已知缺口与后续项

- ENG-03 / ENG-04 / REL-2：备份一致性、备份权限/sha256、周期/异地备份、恢复脚本与演练、健康检查失败时的 schema 感知回滚（§1、§6.3、§7）。
- SEC-1 / ENG-15：非 root 专用用户、systemd 加固、监控告警、日志轮转配置说明（§1、§5）。
- ENG-02：仓库文件已补 `.github/workflows/ci.yml`（PR/main/restart CI）与 `release.yml` 门禁（ancestry → 同 SHA verify → build → deploy，`environment: production`）；仍需 GitHub 管理员在远端配置 `production` required reviewers、分支保护与 required checks，并完成首次运行及失败阻断演练；同 SHA 证据仍按 release.md 检查表人工留存。
- ENG-06：真实 runtime smoke 默认 skip；受影响 runtime 的真实两轮+重启恢复证据按 [release.md](release.md) 检查表逐条记录，不能拿 fake runtime（e2e/distributed）代替。
- REL-4：Node 自更新无自动回滚（§9.2）。
- ENG-07：`scripts/deploy.sh` 依赖 `sha256sum`，macOS 操作机需 Linux 或 GNU coreutils；构建入口与可复现性待收敛。
- ENG-14（单独决策）：LICENSE、版本来源单一化、CHANGELOG；本页不涉及。
