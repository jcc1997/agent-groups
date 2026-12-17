# M12 验收记录：发布流水线 + 公网部署硬化（2026-12-17）

- 状态：**M12 完成（2026-12-17）**。流水线可重复执行；公网 TLS 真实可用；公网直连 Node 验收通过；备份/手工回滚/自动回滚均已走过。
- 部署对象：`43.153.79.19`（SSH config `cloud`，root）/ `https://43-153-79-19.sslip.io`。
- 关联：[部署指南](../guide/deploy.md)、[Caddyfile](../../deploy/Caddyfile)、[systemd unit](../../deploy/agent-groups-hub.service)、[deploy 脚本](../../scripts/deploy.sh)、[release workflow](../../.github/workflows/release.yml)、[distributed-node 指南](../guide/distributed-node.md)。
- 说明：本页是 M12 时点证据；最终生产交付以 M13 v1 发布为准。

## 1. 交付物

- **GitHub Actions 发布流水线**：`.github/workflows/release.yml`。push `v*` tag 或手动 `workflow_dispatch` → `make check` → `make build VERSION=<tag>`（Linux x86_64，Web 内嵌）→ `version` 校验 → SSH 部署 → 轮询健康版本；失败自动回滚上一个 release 并让 workflow 失败。
- **部署脚本**：`scripts/deploy.sh`。上传前数据快照到 `/var/backups/agent-groups/data-<UTC>.tgz`（保留最近 10 份）→ 新 release 目录 → 原子切 `/opt/agent-groups/current` → `systemctl restart agent-groups-hub` → 健康检查 45s → 失败切回旧 release → 清理旧 release。
- **主机与反代**：Caddy 2.10.2（systemd，enabled/active）监听 80/443；Let's Encrypt 证书自动签发；`/etc/caddy/Caddyfile` 将域名反代到 `127.0.0.1:4517`。Hub 只绑 loopback；`agent-groups-hub.service` enabled/active，root 运行（工作目录 `/opt/agent-groups/current`）。
- **数据/发布路径**：生产数据 `/var/lib/agent-groups`（0700，`config.toml`/`hub.db` 0600）；releases `/opt/agent-groups/releases/`，current 为符号链接；备份 `/var/backups/agent-groups/`。
- **仓库 secrets**：`DEPLOY_SSH_KEY`、`DEPLOY_KNOWN_HOSTS` 已配置；私钥只在 Actions secret，不进仓库、日志或截图。
- **手工部署**：新增 `make build-linux VERSION=<label>`（`GOOS=linux GOARCH=amd64 CGO_ENABLED=0`），避免 macOS 上 `make build` 把 Mach-O 二进制传去 Linux；`docs/guide/deploy.md` 已补手动部署命令与警告。
- **公网 Host/Origin 修复**（commit `78f9446`）：反向代理后 Hub 绑 `127.0.0.1` 时，原 `guardLocalHost` 只允许 loopback Host，公网请求被 403 `host is not allowed`。现在接受 `server.public_url` 的精确 hostname + 同源 Origin（其他 Host/Origin 仍拒绝）；新增 `internal/hub/host_guard_test.go` 回归测试。
- **RC 稳定性修复**：rc.5 PR gate 暴露 `TestServerCrashIsFatalToDriver` 的 fake server 竞态（prompt 响应前进程已退出，driver 合理地看到 EOF）；commit `4075109` 让 fake server 在返回 prompt 响应后再崩溃。该用例 20× 连跑通过、opencode package 3× 连跑通过。

## 2. 验收证据

### 2.1 流水线与部署

| 项 | 结果 |
|---|---|
| rc.6 release workflow | run `50051022517`：**success**（PR gate → build → verify → deploy 全过） |
| 当前 release | `/opt/agent-groups/releases/20261217T122043Z-v1.0.0-rc.6`，`current` 指向它 |
| 公网健康 | `GET https://43-153-79-19.sslip.io/api/v1/health` → **HTTP 200**，`{"data":{"started_at":"2026-12-17T12:20:49Z","status":"ok","version":"v1.0.0-rc.6"},"ok":true}` |
| 首页 | `GET https://43-153-79-19.sslip.io/` → **HTTP 200**，`text/html`，`via: 1.1 Caddy`，`alt-svc: h3=":443"` |
| TLS | 证书 subject `CN=43-153-79-19.sslip.io`，issuer Let's Encrypt，有效期 2026-12-17 → 2027-03-17；curl `ssl_verify_result=0`；Caddy 自动管理签发/续期 |
| systemd | `agent-groups-hub`、`caddy` 均 enabled + active；Hub 主进程健康，内部 local node connected |
| 公网 Host/Origin | 浏览器 Origin `https://43-153-79-19.sslip.io` 的 health → **200**；伪造 Origin `https://evil.example` → **403 origin is not allowed**；无 token 的 `/api/v1/meta` → **401**（不是 403） |
| 备注 | 修复前公网 `/api/v1/health` 为 403 `host is not allowed`；rc.5 因上述测试 flake 在 PR gate 失败、未部署；rc.6 修复后部署成功。 |

### 2.2 公网直连链路（WSS / SSE / MCP）

- **WSS / Node**：在 Mac 上 `node join --hub https://43-153-79-19.sslip.io` → 生成 `mac-m12-public`（`node_20261217T122154_1a8efdda`，darwin，v1.0.0-rc.6）→ `node run`：
  - Node stdout：`node websocket connected: mac-m12-public (...)`；
  - Hub journal：`node websocket connected ... "mac-m12-public","agents":0`；节点列表该节点 `status=online`、`lastSeenAt` 更新；
  - 撤销：`DELETE /api/v1/nodes/{id}` → Node 收 `node revoked by hub; stopped` 并退出，Hub 标记 revoked。
- **SSE**：`GET /api/v1/events` 带 boss token → HTTP 200 `content-type: text/event-stream`，经 Caddy 收到 `: ping`（15s 心跳没有被 buffer）。
- **MCP**：用临时 leader `m12-mcp-probe`（OPENCODE，放在 Mac 节点，未启动 runtime）；`POST /mcp` 走公网：
  - `initialize` → `protocolVersion=2025-06-18`、`serverInfo.version=v1.0.0-rc.6`、返回 `Mcp-Session-Id`；
  - `tools/list` → **65** 个工具，含 `room_say`；
  - `tools/call whoami` → ok。
  - 验收后临时 agent 已 archive、token 已撤销，节点已 revoke。
- **无入站端口**：Mac Node 只通过出站 443 连接；未开放任何 Node 入站端口。

### 2.3 备份与回滚

- **备份**：rc.6 部署前自动生成 `/var/backups/agent-groups/data-20261217T122043Z.tgz`（67K）；`tar -tzf` 确认包含 `agent-groups/config.toml`、`agent-groups/hub.db`、`agent-groups/.git/HEAD`（及 logs 等）。另有 rc.6 前/回滚测试前/重置前快照（保留在主机备份目录）。
- **手工回滚**：把 `current` 切到上一 release `20261217T121101Z-v1.0.0-rc.4` 并 restart → 本地 health `version=v1.0.0-rc.4`；切回 rc.6 并 restart → `version=v1.0.0-rc.6`、公网 health 200。注：rc.4 没有公网 Host guard 修复，所以这一步只能证明二进制切换/重启路径，**不应把 rc.4 当作公网回滚目标**；v1 之后的回滚目标是更早的已修复版本。
- **自动回滚（负向测试）**：
  1. 用不兼容的 Darwin 二进制以 `v1.0.0-rollback-probe` 部署 → systemd `Exec format error`，健康循环失败 → 脚本自动切回 `rc.6` 并重启 → 公网 health 200（`v1.0.0-rc.6`）。
  2. 再用正确的 Linux 二进制 + 不匹配的 label `v1.0.0-rollback-probe2` 部署 → 健康版本永远不匹配 → 45s 后脚本自动回滚到 rc.6 → 公网 health 200。
  - 两次 probe 的 release 目录均已删除，`current` 回到 rc.6，服务正常。
- **测试后清理**：为让 v1 从干净状态开始，已停止服务、备份并重置 `/var/lib/agent-groups`（`data-m12-before-reset-20261217T122701Z.tgz` 留档），重启后重新生成初始 boss token。重置后 API 校验：agents 0 / rooms 0 / projects 0 / nodes 1（本机），onboardingCompleted=false；`server.public_url` 已通过 Settings API 持久化写入 config.toml（原 `--public-url` 仅进程内覆盖）。

## 3. 已知限制 / 未覆盖

- 单机单点：无 HA、无异地备份；备份同机目录（`/var/backups/agent-groups`）保留 10 份；恢复为手工步骤（见部署指南）。
- Caddy 证书自动续期为 Caddy 默认机制，本次未等待到期实际续期验证。
- 未配置自动化的 token 轮换计划（仍可用 `POST /api/v1/token/rotate`）；生产初始 boss token 只在首次启动 journal（不写入本文档）。
- 手工 `scripts/deploy.sh` 不做跨平台检查；macOS 必须 `make build-linux`；CI 为 ubuntu-latest 原生构建。
- 未做云端防火墙逐项复核（用户已确认 80/443/8443/8444 等端口放通；本验收只使用 80/443）。
- M12 的“真实公网直连 Node”只验证了 TLS/WSS/节点在线与撤销；没有用该 Node 跑真实模型回合（真实模型 smoke 见 M10；跨机真实模型属后续 backlog）。

## 4. 判定

M12 退出标准逐项满足：**发布流水线可重复执行**（rc.6 成功且可用 workflow_dispatch 重复）、**公网 TLS 真实可用**（Let's Encrypt + curl 验签）、**公网直连 Node 验收通过**（WSS + online + revoke）、**备份/回滚状态可验证**（快照、手工回滚、两次自动回滚负向测试）。后续已进入 M13 v1.0.0 发布（见 [M13 验收记录](m13-release-acceptance.md)）。

## 5. 发布后补充：生产 VM 安装 OpenCode runtime（2026-12-17）

- **背景**：生产 VM 初始无任何 runtime（`/api/v1/meta` 的 claude/codex/dsh/opencode/pi 均 `available:false`）。按 boss 指示“远程 VM 上没有 runtime，搞一个 opencode cli”安装。
- **安装**：官方 OpenCode 2 安装器 `curl -fsSL https://opencode.ai/v2/install | bash -s -- --no-modify-path` → `/root/.opencode/bin/opencode`（**v2.6.1**，未改 shell rc）；`ln -sfn /root/.opencode/bin/opencode /usr/local/bin/opencode`，使其进入 systemd 默认 PATH。
- **生效**：`/api/v1/meta` 的 runtime 检测是请求时执行的，安装后立即 `opencode: available=true`（path `/usr/local/bin/opencode`，`opencode v2.6.1`）；但 node 的 `capabilities.runtimes` 在节点连接时上报——安装后仍是旧值（`null`）。`systemctl restart agent-groups-hub`（21:04:22 CST）让本机 node 重连后，`/api/v1/nodes` 显示 `runtimes:[{"id":"opencode","version":"opencode v2.6.1"}]`。重启不产生新 boss token（`ensureBossToken` 只在首次启动打印），旧 token 调 meta 仍 200。
- **验证**（临时数据目录，不碰生产数据）：用仓库 M10 `test/spike/opencode-persistent/real_smoke.mjs`（staging 到 VM `/tmp`，`SMOKE_MODEL=opencode/deepseek-v4.1-flash-free`、`SMOKE_PROVIDER=opencode`）跑真机 2-turn smoke：**PASS**（run-MXRKKVK7，2026-12-17T13:03:00Z–13:03:14Z）。`whoami`+`room_say` 均 ok；turn1 wall 5029ms / turn2 wall 4016ms（turn duration 3970/2558ms）；单常驻 `opencode serve --stdio --port 0 --hostname 127.0.0.1` 同 pid 跨两轮，stop→start 同 session `ses_d7be6aadaffeYiC881Xt34TFAd`（新 server pid）；无 `opencode run`、无 `--auto`、stop 后无残留/孤儿；config 0600；prompt marker 生效。**首次证明 OpenCode runtime 在 Linux 生产 VM 可用**（M10 只在 macOS arm64 验过）。
- **清理**：smoke 临时 hub/数据/证据与 `/tmp/ag-*` 探针目录已删；探针遗留的 `opencode serve --service`（临时 HOME=`/tmp/ag-oc-probe/home`）已停。生产 `agents/rooms/projects` 仍 0/0/0，数据未被 smoke 触碰。
- **边界**：默认空 model 仍为免费 `opencode/deepseek-v4.1-flash-free`；当时生产未配置付费 provider 凭据（21:14 已通过 `OPENCODE_API_KEY` 注入 OpenCode Go 凭据，见 §6），也未 `opencode auth login`（adapter 不读全局登录态，属预期）。安装版本 v2.6.1 比 M10 实测的 v2.6.0 高一个 patch，本 smoke 已覆盖。


## 6. 运行态补充：本地 Mac 节点与 OpenCode Go 凭据（2026-12-17）

- **本地 Mac 节点**：在 Mac 上用 `make build VERSION=v1.0.0` 构建 `ag v1.0.0` 并安装到 `~/.local/bin/agent-groups`（`ag` 软链）；`ag node join --hub https://43-153-79-19.sslip.io ... --name Jinchao-Mac --data-dir ~/.agent-groups-node --workspace-root ~/.agent-groups-workspace` 注册 `node_20261217T131021_35f19e39`；LaunchAgent `~/Library/LaunchAgents/com.agent-groups.node` 常驻（RunAtLoad + KeepAlive）。`/api/v1/nodes` 显示 online，runtimes：dsh 0.2.2-rc.5、codex 0.134.0、claude 2.1.333、pi、opencode v2.6.0。数据目录 `~/.agent-groups-node`（node.json 0600），workspace `~/.agent-groups-workspace`，日志 `~/Library/Logs/agent-groups-node.log`。
- **OpenCode Go 凭据**（boss 要求把本地 OpenCode token 复制到 VM）：本机 `~/.local/share/opencode/opencode.db` 的 active `opencode-go` credential（label `OpenCode Go 2`，type key）经 SSH stdin 写入 VM `/etc/agent-groups/opencode.env`（0600，`OPENCODE_API_KEY=…`，未打印/未落文档）；systemd drop-in `/etc/systemd/system/agent-groups-hub.service.d/10-opencode-env.conf` 用 `EnvironmentFile=` 注入；`systemctl daemon-reload && systemctl restart agent-groups-hub`（21:14:33 CST，health 200 v1.0.0）。验证 hub 与 local node 进程 `/proc/<pid>/environ` 均有该变量（不打印值）。**注意**：adapter 每 agent 隔离 HOME，不读 root 的 `opencode auth login` 全局态，所以凭据必须走 hub/node env。
- **注入后真机 smoke**（临时数据目录，`opencode-go/subq-savant-1.4-free` / provider `opencode-go`）：**PASS**（run-MXRL0XOI，2026-12-17T13:15:30Z 起）；whoami/room_say/no_reply ok；同常驻 server 跨两轮；stop→start 同 session `ses_d7bdb3ecfffeWN046mTB8KTnja`（新 server pid）；turn1 8041ms / turn2 6020ms；stop 后无残留。临时数据与探针遗留 `opencode serve --service` 已清理。
- **未改**：boss 21:05 在 UI 创建的 secretary `Old Humpy`（runtime opencode, provider opencode, model `deepseek-v4.1-flash-free`）配置未动；要使用 OpenCode Go 模型可在 agent 配置里把 provider/model 改成 `opencode-go` / `opencode-go/subq-savant-1.4-free`。
