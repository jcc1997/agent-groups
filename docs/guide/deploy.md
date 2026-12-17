# 部署（v1 Hub：43.153.79.19 / 43-153-79-19.sslip.io）

> 状态：**M12 完成、v1.0.0 已发布**（2026-12-17）。GitHub Actions `v*` 流水线、Caddy 自动 TLS、systemd 重启/健康检查/回滚均已在 43.153.79.19 验收；完整证据见 [M12 验收记录](../stage5/m12-acceptance.md)。
> 本页只描述 Hub 部署；Node 见 [distributed-node.md](distributed-node.md)。

## 1. 机器与目录

- 主机：`43.153.79.19`（SSH config `cloud`，root）。
- 公网地址：`https://43-153-79-19.sslip.io`（`sslip.io` 解析到该 IP）。
- Hub：`127.0.0.1:4517`（systemd `agent-groups-hub.service`）。
- 发布目录：`/opt/agent-groups/releases/<UTC时间>-<版本>/agent-groups`，`/opt/agent-groups/current` 符号链接指向当前版本。
- 数据目录：`/var/lib/agent-groups`（0700）；Node 工作区 `/var/lib/agent-groups/workspaces`。
- 数据备份：`/var/backups/agent-groups/data-<UTC时间>.tgz`（每次部署前快照，保留最近 10 个）。
- TLS/反代：Caddy 2（`caddy.service`），`/etc/caddy/Caddyfile` 把域名反代到 `127.0.0.1:4517`；证书由 Let's Encrypt 自动签发/续期；监听 80/443。
- 日志：`journalctl -u agent-groups-hub -f`、`journalctl -u caddy -f`；应用日志在数据目录 `logs/`。

第一次启动时 Hub 会把一次性 boss 登录链接打印到 journal（`open: https://.../?token=...`）；只从服务器本地读取，不要粘贴到聊天/issue：
`journalctl -u agent-groups-hub --no-pager | grep 'open:'`。

## 2. 首次引导（已在该机执行）

1. 清理弃用服务（multica / hermes / 旧 nginx 代理 / strelaysrv / 旧测试目录）—— 2026-12-17。
2. `dnf install -y caddy`；写入 `/etc/caddy/Caddyfile`（见 [deploy/Caddyfile](../../deploy/Caddyfile)）；`systemctl enable --now caddy`。
3. 安装 [deploy/agent-groups-hub.service](../../deploy/agent-groups-hub.service) → `/etc/systemd/system/agent-groups-hub.service`；`systemctl daemon-reload`；创建 `/opt/agent-groups/releases`、`/var/lib/agent-groups`。
4. 通过 GitHub Actions 首次部署（见下）。

### Runtime 准备（OpenCode；2026-12-17 已在该机执行）

```bash
ssh cloud 'curl -fsSL https://opencode.ai/v2/install | bash -s -- --no-modify-path'
ssh cloud 'ln -sfn /root/.opencode/bin/opencode /usr/local/bin/opencode'
ssh cloud 'systemctl restart agent-groups-hub'
```

- 安装器落在 `/root/.opencode/bin/opencode`，**不在 systemd 默认 PATH**；必须 symlink 到 `/usr/local/bin/opencode`（或给 unit 配 PATH）。
- 安装后 `/api/v1/meta` 立即检测到 opencode；node 的 `capabilities.runtimes` 只在节点连接时上报，**必须重启 hub**（本机 node 由 hub 拉起）才会出现 opencode 能力。
- 空 model 默认免费 `opencode/deepseek-v4.1-flash-free`，无需 API key；付费 provider 凭据走 hub/node 环境变量（adapter 不读全局 `opencode auth login`）。
- 验证与证据见 [M12 验收记录 §5](../stage5/m12-acceptance.md)。

#### OpenCode Go 凭据（2026-12-17 已配）

- **不读** `opencode auth login` 的全局登录态（per-agent 隔离 HOME）；凭据走 hub/node 进程 env：
  `/etc/agent-groups/opencode.env`（0600，`OPENCODE_API_KEY=<key>`）+ drop-in
  `/etc/systemd/system/agent-groups-hub.service.d/10-opencode-env.conf`（`EnvironmentFile=`）
  → `systemctl daemon-reload && systemctl restart agent-groups-hub`。
- 重启后 hub 与 local node 的 `/proc/<pid>/environ` 均应含 `OPENCODE_API_KEY=`（不要打印值）；
  用 `opencode-go/subq-savant-1.4-free`（provider `opencode-go`）跑 2-turn smoke 验证（见 [M12 验收记录 §6](../stage5/m12-acceptance.md)）。


## 3. GitHub Actions 发布流水线

工作流：[`.github/workflows/release.yml`](../../.github/workflows/release.yml)。触发：

- 推送 **`v*` tag**（v1 发布用 `v1.0.0`）；
- 或 Actions → release → **Run workflow**（手动输入版本标签，如 `v1.0.0-rc.1`；M12 验收用）。

步骤：`make check` → `make build VERSION=<tag>`（web 嵌入 + Linux 二进制）→ 校验版本 → SSH 到主机 → `scripts/deploy.sh`：快照数据、上传到新 release、切 current、重启 systemd、轮询 `http://127.0.0.1:4517/api/v1/health` 直到版本匹配；失败自动切回上一个二进制并重启，工作流失败。

仓库 Secrets（Settings → Secrets and variables → Actions；`gh secret set ... -R jcc1997/agent-groups`）：

- `DEPLOY_SSH_KEY`：部署用 SSH 私钥（当前 `ssh cloud` 的 key；只存 secret，不写入仓库/日志）；
- `DEPLOY_KNOWN_HOSTS`：`ssh-keyscan -t ed25519 43.153.79.19` 的 known_hosts 行（固定 host key）。

当前流水线不包含 `make e2e`（Playwright 浏览器较重）；本地/PR 仍用 `make e2e`、distributed。M12 首次验收后可按需加入。

## 4. 手工部署 / 回滚

```bash
# 手工部署（与 CI 同一脚本；需先建好本地 SSH key 与 Linux 二进制）
make build-linux VERSION=v1.0.0     # Linux x86_64 → bin/agent-groups-linux-amd64（macOS 也适用）
DEPLOY_SSH_KEY=~/.ssh/id_ed25519_cloud_20260520 \
  DEPLOY_BIN=bin/agent-groups-linux-amd64 scripts/deploy.sh v1.0.0
```

`scripts/deploy.sh` 不做交叉编译，也不会检查二进制平台；**在 macOS 上必须用 `make build-linux`**（在 Linux 上 `make build` 的产物可直接部署）。把宿主机二进制传到 Linux 会触发 `Exec format error`（本机负向测试曾触发自动回滚并恢复服务；见 [M12 验收记录](../stage5/m12-acceptance.md)）。

- **自动回滚**：部署后健康检查失败时，`scripts/deploy.sh` 会把 `current` 切回上一个 release 并 `systemctl restart agent-groups-hub`。
- **手工回滚二进制**：`ssh cloud 'ls -1dt /opt/agent-groups/releases/* | head'` 找到上一版本后 `ln -sfn <release> /opt/agent-groups/current && systemctl restart agent-groups-hub`；验证 `/api/v1/health` 的 `version`。
- **恢复数据快照**（先停服务）：`systemctl stop agent-groups-hub; tar -C /var/lib -xzf /var/backups/agent-groups/data-<时间>.tgz; systemctl start agent-groups-hub`。数据目录含 SQLite 与自动 git；恢复前建议额外 `cp -a` 当前数据。
- **日志/健康**：`curl -fsS https://43-153-79-19.sslip.io/api/v1/health`（公开，无 token）；`curl -I https://43-153-79-19.sslip.io` 应 200/302。

## 5. 公网直连 Node 验收

1. 用 boss 登录后（或 API token）在 `/settings/nodes` 生成一次性 join token；
2. 在另一台机器（例如本机 Mac）：
   ```bash
   ./bin/agent-groups node join --hub https://43-153-79-19.sslip.io --token <一次性 token> --name mac-node
   ./bin/agent-groups node run --data-dir <临时节点目录>
   ```
   Node 通过 `wss://43-153-79-19.sslip.io/api/v1/nodes/ws` 出站连接；Hub 节点页应显示 online；无入站端口。
3. 验收只证明公网 TLS/WSS 链路；agent 实际 runtime 仍需该 Node 上安装/登录（或 `AG_E2E_FAKE_RUNTIME=1` 仅测试用）。

## 6. 运维/安全边界

- Caddy 负责 80/443；Hub 只绑 `127.0.0.1:4517`，不直接暴露。80/443 是公网入口。
- 不把 boss token、SSH 私钥、`OPENCODE_API_KEY` 等写入仓库、日志、截图或 Actions 输出。
- 生产数据目录是 `/var/lib/agent-groups`；不要在本机或测试中指向它。
- `43.153.79.19` 是当前 v1 单机 Hub；备份恢复/HA 尚未自动化（M12 范围是部署+回滚+备份快照）。
- 旧服务（multica / hermes / 旧 nginx 代理 / strelaysrv）已清理；不要再在本机部署与 Agent Groups 无关的服务。
