# 部署（v1 Hub：43.153.79.19 / 43-153-79-19.sslip.io）

> 状态：当前生产 **`v1.0.1-m14fix13`（2026-12-19）**，此前 v1.0.0 于 2026-12-17 发布。GitHub Actions `v*` 流水线、Caddy 自动 TLS、systemd 重启/健康检查/回滚均已在 43.153.79.19 验收；历史 M12 验收记录见 [history.md](../history.md)。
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
- 历史验证与证据见 [history.md](../history.md)（git 历史中的 M12 验收记录）。

#### OpenCode Go 凭据（2026-12-17 已配）

- **不读** `opencode auth login` 的全局登录态（per-agent 隔离 HOME）；凭据走 hub/node 进程 env：
  `/etc/agent-groups/opencode.env`（0600，`OPENCODE_API_KEY=<key>`）+ drop-in
  `/etc/systemd/system/agent-groups-hub.service.d/10-opencode-env.conf`（`EnvironmentFile=`）
  → `systemctl daemon-reload && systemctl restart agent-groups-hub`。
- 重启后 hub 与 local node 的 `/proc/<pid>/environ` 均应含 `OPENCODE_API_KEY=`（不要打印值）；
  用 `opencode-go/subq-savant-1.4-free`（provider `opencode-go`）跑 2-turn smoke 验证（历史记录见 [history.md](../history.md)）。


## 3. GitHub Actions 发布流水线

工作流：[`.github/workflows/release.yml`](../../.github/workflows/release.yml)。触发：

- 推送 **`v*` tag**（v1 发布用 `v1.0.0`）；
- 或 Actions → release → **Run workflow**（手动输入版本标签，如 `v1.0.0-rc.1`；M12 验收用）。

步骤：`make check` → `make build VERSION=<tag>`（web 嵌入 + Linux 二进制）→ 校验版本 → `scripts/build-node-dist.sh <tag>`（生成 `dist/node/<tag>/`：各平台 Node 二进制 + manifest，供 Hub 托管自更新，见 §7）→ SSH 到主机 → `scripts/deploy.sh`：快照数据、上传到新 release、切 current、重启 systemd、轮询 `http://127.0.0.1:4517/api/v1/health` 直到版本匹配；若本地存在 `dist/node/<tag>/manifest.json`，随后上传到 `<数据目录>/node-dist/<tag>/`；失败自动切回上一个二进制并重启，工作流失败。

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

`scripts/deploy.sh` 不做交叉编译，也不会检查二进制平台；**在 macOS 上必须用 `make build-linux`**（在 Linux 上 `make build` 的产物可直接部署）。把宿主机二进制传到 Linux 会触发 `Exec format error`（本机负向测试曾触发自动回滚并恢复服务；历史记录见 [history.md](../history.md)）。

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

## 7. 节点版本兼容与 Hub 托管自更新（node-dist）

> **Hub-only 发布不需要更新 node**（2026-12-19 补）：兼容范围内旧 node（如 Hub m14fix10 + node m14fix9）可继续连接/运行；`scripts/deploy.sh` 只重启 Hub、不自动发送 `node.update`，node 更新只在显式 `POST /api/v1/nodes/{id}/update`（或设置页「更新」）后发生。Hub 重启会重启**由 Hub 拉起的本机 execution node 子进程**（VM/单机部署的 node 即本机子进程；日志 `local execution node started`），该 node 的 agent 运行时停止、下一次投递 auto-wake（session 保留）；**独立远端 node 不随 Hub 重启**。Hub-only 发布可不生成/上传 `node-dist`、不发 node 更新；只有 node 二进制或 Hub↔Node 契约变更时才发布 node-dist，并在空闲窗口逐节点更新（更新会 re-exec node，影响该 node 的 agent，进行中回合会被打断）。

### 7.1 兼容范围

- 唯一声明处：`internal/version/compat.go` 的 `NodeCompatMin = "1.0.1"`、`NodeCompatMax = "1.1.0"`（**含下限、不含上限**，即 `>=1.0.1 <1.1.0`）。每次发布若改动 Hub↔Node 契约，必须 review 并更新这两个常量（`internal/version/version_test.go` 锁定当前值）。
- 比较只看 `v?MAJOR.MINOR.PATCH` 数字元组；后缀（`-m14fix3`、`-4-gde59d76-mcpfix`、`-rc.6`）不影响兼容性。`v1.0.1-m14fix2` 与 `v1.0.1-m14fix3` 都在范围内兼容。
- **同构建例外**：节点上报的构建标签与 Hub 自身构建标签一致（忽略前导 `v`）时视为兼容——覆盖 Hub 自动拉起的本机 Node（同一二进制）以及 `0.1.0-dev` 开发/E2E 构建。
- `GET /api/v1/nodes`、`GET /api/v1/nodes/{id}` 返回 `compatible`（bool）、`compatRange`（`>=1.0.1 <1.1.0`）、`updateAvailable`、`latestVersion`。
- `node.welcome` 携带 `hubVersion`、`nodeCompatMin`、`nodeCompatMax`；Node 连接时若自身构建不在范围内会记录一条 warning（仍继续连接）。
- 不兼容节点**仍可连接/心跳**（否则无法被更新），但不能在其上**创建或启动新 agent**：返回 `409 NODE_VERSION_INCOMPATIBLE`（含更新提示）；`nodewire.ProtocolVersion = 1` 仍是唯一的握手硬拒绝（`PROTOCOL_MISMATCH`）；已在运行的 agent 不受影响。设置页「执行节点」对不兼容节点显示「版本不兼容 · 需更新」badge 与兼容范围。

### 7.2 Hub 托管 Node 产物（node-dist）

布局（Hub 数据目录下）：

```text
/var/lib/agent-groups/node-dist/<version>/
  manifest.json
  agent-groups-linux-amd64
  agent-groups-linux-arm64
  agent-groups-darwin-amd64
  agent-groups-darwin-arm64
```

`manifest.json`（哈希、大小与兼容范围由 `internal/nodedist` 生成）：

```json
{
  "version": "v1.0.1-m14fix3",
  "compat": {"min": "1.0.1", "max": "1.1.0"},
  "platforms": {
    "linux-amd64": {"file": "agent-groups-linux-amd64", "sha256": "<64-hex>", "size": 15151264}
  }
}
```

构建（仓库根目录，默认四平台；也可只构建子集）：

```bash
make node-dist VERSION=v1.0.1-m14fix3
# = make web（内嵌前端后交叉编译）+ ./scripts/build-node-dist.sh v1.0.1-m14fix3
# 指定平台：./scripts/build-node-dist.sh v1.0.1-m14fix3 linux-amd64 darwin-arm64
# 产物：dist/node/<version>/（.gitignore 忽略，不提交）
```

部署：`scripts/deploy.sh` 在 `dist/node/<version>/manifest.json` 存在时自动打包上传并解压到 Hub 的 `<数据目录>/node-dist/<version>/`（staging + 原子替换该版本目录；不存在时跳过，保持原二进制部署流程不变）。`release.yml` 在 `make build` 后自动调用 `scripts/build-node-dist.sh`。

### 7.3 触发与执行更新

1. Boss 调用 `POST /api/v1/nodes/{id}/update`（boss token；设置页「更新」按钮同一接口）。Hub 在 `node-dist` 中选择：平台键 = `<node.platform>-<node.arch>`、manifest 版本**高于**节点当前构建、且与本 Hub 兼容的最高版本。没有可用构建返回 `409 NODE_UPDATE_UNAVAILABLE`；节点离线返回 `503 NODE_OFFLINE`。成功响应 JSON 含目标 `version`、`platform`、`path`、`sha256`、`size`、`commandId`。
2. Hub 经节点 WebSocket 发送 `node.update` 帧：`{commandId, version, platform, path, sha256, size}`，`path` 为 Hub 相对路径 `/api/v1/node-dist/<version>/<platform>`。
3. Node 校验平台与自身 `GOOS-GOARCH` 一致、目标版本与当前不同，并用**节点自己的 bearer token**（非 boss token）GET 该路径。下载端点 `GET /api/v1/node-dist/{version}/{platform}` 只接受有效且未撤销的节点 token（缺失/boss/agent/已撤销节点均 `401`），且**只服务 manifest 显式列出的文件**（未列出的文件/平台/版本、软链或穿越路径一律 `404`）。
4. Node 流式下载到**解析软链后的可执行文件同目录**临时文件，校验字节数与 sha256 + chmod 0755 + fsync；任一失败删除临时文件、旧二进制保持不变，并通过 `node.ack` 回报 `UPDATE_FAILED` 与原因。下载在独立 goroutine 中执行，不阻塞心跳。
5. 校验通过后原子 rename 覆盖可执行文件并 `syscall.Exec` 原地替换进程映像（PID 不变，systemd/launchd 无需改动）；新进程重连后 `node.hello` 上报新版本，节点页随之显示新版本。同一节点同时只执行一个更新。

> ⚠️ **旧节点首次需手工升级一次**：没有 `node.update` 处理逻辑的旧节点会忽略该帧，无法被 Hub 驱动自更新。先用新版本二进制手工替换/重启一次该节点的 `ag node run`，之后即可用 `POST /api/v1/nodes/{id}/update` 或设置页「更新」按钮。

## 9. 验收预览环境（未合并 PR）

验收未合并 PR 时不必自己部署或造数据：`deploy/preview/` 提供一条命令，在 Hub 所在机器上起一个隔离的 Hub 容器（对应 PR 的二进制 + 内嵌前端），通过 Caddy 以 `https://43-153-79-19.sslip.io:<9000-9100>` 暴露。每次 `up` 先清空该预览的数据目录，Hub 从空库启动并生成随机 boss token；`preview.sh` 从 Hub 首启日志的 `open: …?token=…` 行读出 token，打印可直接打开、已登录的链接（每次 `up` 的 token 都不同）。

```bash
deploy/preview/preview.sh up --pr <未合并分支> [--script start]  # 默认 start；--script none 为不带 fake runtime 的空 Hub
deploy/preview/preview.sh list
deploy/preview/preview.sh url --name <name>
deploy/preview/preview.sh logs --name <name>
deploy/preview/preview.sh down --name <name> [--purge]
```

`--script <name>` 取仓库里的 `test/e2e/scripts/<name>.yaml`（默认 `start`），随 `up` 发布并只读挂载到容器内 `/scripts/<name>.yaml`，容器环境 `AG_E2E_FAKE_RUNTIME=1`、`AG_FAKE_SCRIPT=/scripts/<name>.yaml`、`AG_FAKE_SCRIPT_SPEED=1`。容器限 1G 内存、独立 data dir（`/opt/agent-groups-preview/`），不接触 `/var/lib/agent-groups`；Caddy 只增加一个 `import` 行且每次 reload 前先 validate。工具链回归见 `make test-preview`（11 个用例，纯本地 stub）；详细设计与安全说明见 `deploy/preview/README.md`。
