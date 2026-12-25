# 分布式执行节点部署指南（ag-node / TLS / systemd / launchd）

> 面向：把 **Hub 控制面** 与 **ag-node 执行节点** 分开部署的运维。
> 单机安装、数据目录、配置、升级/回滚见 [`operator.md`](operator.md)；产品使用见 [`boss-usage.md`](boss-usage.md)。
> 状态：协议 v1 的节点注册、hello/snapshot 投影、seq 持久投递、离线 replay、撤销与 reconcile 已实现。v1 生产主机的 TLS 自动签发已由 Caddy 完成，公网直连 Node（WSS）已验收（历史 M12 记录见 [history.md](../history.md)）；**systemd/launchd 安装器、token 轮换计划任务、HA** 尚未自动化；本页其余为可复制的示例与手工步骤（占位域名/路径，不含任何真实密钥）。

## 1. 拓扑与边界

```text
浏览器 / boss
   │ HTTPS
   ▼
反向代理（Caddy / Nginx，:443，TLS 终结）
   │ HTTP（仅 loopback）
   ▼
Hub（:4517，控制面）──── WSS /api/v1/nodes/ws（Node 主动出站）──┬── ag-node A（Linux / systemd）
  hub.db / 房间 / 知识 / 白板 / 审计 / 投递 seq / replay          ├── ag-node B（macOS / launchd）
                                                                  └── 每个 agent 的 runtime 进程 + 工作目录
```

- **Hub = 控制面**：会话、消息、房间、知识/白板、审批、投递队列（per-agent seq / pending / replay）、审计。Hub **不保存 agent 工作区**，也不直接跑 agent。
- **Node = 执行面**：在目标机器上拉起 runtime（dsh / codex / claude / pi / opencode）、维护 `<workspaceRoot>/<agentId>` 工作目录、缓存 runtime spec 与 session 状态（`state.json`）。
- **Node 只出站连 Hub**：`node run` 主动建立 `wss://<hub>/api/v1/nodes/ws` 长连接，不需要在 Node 上开放入站端口。
- **没有 node↔node 通道**：所有 agent 协作（消息、room、listing、白板、知识）都经 Hub；Node 只接受 `hub.agent.start/deliver/stop/cancel` 等 agent 命令帧，**没有 shell/exec API**（F10）。
- 单机安装时 Hub 会自动拉起本机节点（`<hubData>-node`，数据格式与本文节点一致）；本文只讲独立部署。

## 2. 前置条件

| 项 | 要求 |
|---|---|
| Hub 主机 | Linux / macOS；能运行构建产物 `bin/agent-groups`；Hub 数据目录（0700）可写；`git` 可选（自动 git） |
| Node 主机 | Linux（systemd）或 macOS（launchd）；使用**同一构建产物**的 `agent-groups node ...` 子命令 |
| 网络 | Node → Hub 反向代理：出站 TCP 443（HTTPS + WSS）；出站到各 runtime 的模型服务/包源（按 runtime 而定）；Node 无需入站 |
| 证书 | Hub 域名的有效 TLS 证书（Caddy 自动申请，或运维提供证书） |
| 时钟 | Node/Hub NTP 同步（join token 过期、心跳 `lastSeen`、idle sleep 都依赖时间） |
| Runtime | 至少一种 runtime CLI 已安装并在 **Node 服务用户**的 PATH/登录态里（`dsh` / `codex` / `claude` / `pi` / `opencode`）；`node.hello` 会按能力上报，Hub 创建/启动 agent 时校验。OpenCode 免费模型无需登录；其 per-agent home 在同机数据目录下，不依赖服务用户的全局 `~/.config/opencode`/`auth.json` |
| 目录 | Node 数据目录（默认 `~/.agent-groups-node` 或 `$AG_NODE_HOME`）与 workspace 根（默认 `~/.agent-groups-workspace` 或 `$AG_NODE_WORKSPACE_ROOT`） |

本文占位符：`hub.example.com`、`/opt/agent-groups/...`、`/var/lib/agent-groups*`、`<node-name>`、`<join-token>`、`<agentgroups>` 用户。请按实际环境替换。

## 3. Hub 部署

### 3.1 构建与启动

```bash
make build                                   # 前端 → 内嵌 → bin/agent-groups（不要裸 go build）
sudo install -d -m 0700 /var/lib/agent-groups
sudo install -m 0755 bin/agent-groups /opt/agent-groups/bin/agent-groups

/opt/agent-groups/bin/agent-groups hub \
  --data-dir /var/lib/agent-groups \
  --host 127.0.0.1 --port 4517 \
  --public-url https://hub.example.com
```

- `--host` 默认 `127.0.0.1`：**只监听 loopback**，由反代对外；不要把 4517 直接暴露公网（`operator.md` §3）。
- `--public-url` 是浏览器、MCP 地址和 join 命令里使用的外部 URL；**反代场景必须设置**为 `https://hub.example.com`。
- 首次启动会打印一次 boss token URL（只显示一次）；之后不再打印。
- Hub 数据目录 `0700`；`config.toml` / `hub.db` 等由进程按 `umask 077` 创建为 0600。`<hubData>-node` 只用于单机自动节点；分布式部署时每个远程 node 使用**自己**的数据目录。
- 反向代理后面的 Hub 也要能访问本机 `/events`（SSE）与 `/api/v1/nodes/ws`（WebSocket），见 §3.3。
- 投递合并窗口 `[delivery] window_ms`（默认 1000ms）决定消息写入消息表后多久生成 delivery 行；离线时先看到 pending 行需要等窗口过去。生成 pending 行后，传输/回压类失败（如 `NODE_OFFLINE`、`QUEUE_FULL`）由 Hub 以有界指数退避自动重试（默认 500ms 起、上限 30s）；runtime 的 `turn.finished` / `idle` / `ready` 事件会立即触发一次重试，节点离线时只退避不空转。

Hub 的 systemd unit 示例（可选；与 Node unit 同一模式）：

```ini
[Unit]
Description=Agent Groups Hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=agentgroups
Group=agentgroups
WorkingDirectory=/opt/agent-groups
ExecStart=/opt/agent-groups/bin/agent-groups hub --data-dir /var/lib/agent-groups --host 127.0.0.1 --port 4517 --public-url https://hub.example.com
Restart=on-failure
RestartSec=3
TimeoutStopSec=30
UMask=0077
NoNewPrivileges=true
ReadWritePaths=/var/lib/agent-groups

[Install]
WantedBy=multi-user.target
```

### 3.2 TLS 终结（Caddy 示例）

```caddyfile
hub.example.com {
    reverse_proxy 127.0.0.1:4517
}
```

Caddy 会自动申请/续期证书，并自动处理 WebSocket Upgrade 与 SSE；这是最小可用配置。

### 3.3 TLS 终结（Nginx 示例）

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name hub.example.com;

    ssl_certificate     /etc/letsencrypt/live/hub.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/hub.example.com/privkey.pem;

    client_max_body_size 10m;

    location / {
        proxy_pass http://127.0.0.1:4517;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;      # WebSocket /api/v1/nodes/ws
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Authorization $http_authorization; # Node/Agent Bearer token 透传
        proxy_read_timeout 3600s;                    # WS 长连接 + SSE，别用默认 60s
        proxy_send_timeout 3600s;
        proxy_buffering off;                         # SSE /events
    }
}
```

- `/api/v1/nodes/ws`（WebSocket，Node 长连接）、`/events`（SSE）、`/api/v1/...` 与 MCP 路径都走同一 `location /`。若拆 location，**记得对 `/api/v1/nodes/ws` 与 `/events` 单独设置 Upgrade/超时/关闭 buffering**。
- `proxy_read_timeout` 必须大于心跳周期（15s）；建议 1h，为连接被反代提前切断留足余量。
- 不要在前面加要求额外自定义头的鉴权；Node 用 `Authorization: Bearer <node-token>` 认证，确保该头透传。
- 证书可用 Let's Encrypt/certbot/云证书，按现有运维流程；本仓库不含自动签发。

## 4. Node 加入与运行

### 4.1 生成一次性 join token

- 推荐：Hub 界面 **设置 → 执行节点 → 添加节点**，复制它生成的 `ag node join ...` 命令；
- 或 API（boss token）：

```bash
curl -sS -X POST https://hub.example.com/api/v1/nodes/join-token \
  -H "Authorization: Bearer $BOSS_TOKEN" \
  -H 'Content-Type: application/json' -d '{}'
```

join token **一次性、15 分钟有效**，只在显示时可见（服务端只存哈希）；不要写进 shell 历史、日志或截图。

### 4.2 join（只需一次）

```bash
sudo install -d -m 0700 /var/lib/agent-groups-node /var/lib/agent-groups-workspace
sudo install -m 0755 bin/agent-groups /opt/agent-groups/bin/agent-groups

/opt/agent-groups/bin/agent-groups node join \
  --hub https://hub.example.com \
  --token '<join-token>' \
  --name '<node-name>' \
  --data-dir /var/lib/agent-groups-node \
  --workspace-root /var/lib/agent-groups-workspace
```

- 成功后会写入 `<nodeData>/node.json`（**0600**：hubUrl / nodeId / token / name / workspaceRoot）。**node token 只存这里**，不要复制到 git、日志、文档或截图。
- `node join` 只做注册（拿到长期 node token）；真正执行由 `node run` 建立 WSS。
- 同一台机器再 join 会注册一个**新 node**；旧的可在「执行节点」里撤销（见 §6 撤销）。
- 若之后改了 `--workspace-root`，重新 join 或用 `node run` 前通过 `AG_NODE_WORKSPACE_ROOT` / 重新 join 生效；建议在 join 时一次定好。

### 4.3 run

```bash
/opt/agent-groups/bin/agent-groups node run --data-dir /var/lib/agent-groups-node
```

- 首次心跳会短暂重试（Hub 刚启动时）；随后建立 `wss://<hub>/api/v1/nodes/ws`：`node.hello`（含版本/平台/能力/该节点 agent 的全量快照）→ `node.welcome`，之后 15s 心跳。
- 相关环境变量：
  - `AG_NODE_HOME`：默认 node 数据目录（等价 `--data-dir`）；
  - `AG_NODE_WORKSPACE_ROOT`：默认 workspace 根（等价 `--workspace-root`，join 时写入 node.json）；
  - `AG_NODE_IDLE_TTL_MS`：idle sleep TTL（毫秒；默认 `600000` = 10 分钟；`0` 关闭 idle sleep，仅调试用）；
  - `AG_NODE_TOOL_TMP_RETENTION_DAYS`：Node 本地工具 tmp 按龄清理天数（默认 `7`；`0` 关闭按龄，容量/数量上限仍生效）；
  - `AG_NODE_TOOL_TMP_MAX_MB`：单 agent 的 Node 本地工具 tmp 总字节上限（MiB，默认 `200`；非法/非正值回退默认）；
  - `AG_NODE_TOOL_TMP_MAX_DIRS`：单 agent 的 Node 本地工具 tmp run 目录数上限（默认 `512`；非法/非正值回退默认）。
- 查看本地配置：`node status --data-dir /var/lib/agent-groups-node`（只打印 hub/节点名/数据/workspace，不打印 token）。
- Node 目录布局（都在 Node 本机，不在 Hub）：

```text
<nodeData>/
├─ node.json                      # 0600：nodeId/token/hubUrl/name/workspaceRoot
├─ agents/<agentId>/state.json    # 0600：sessionId / processState / lastAppliedSeq / lastAppliedMode
└─ agents/<agentId>/...           # runtime 的 per-agent 目录（如 DSH_HOME、runtime 状态）
<workspaceRoot>/<agentId>/        # 0700：agent 工作目录（Hub 不保存）
└─ .agent-groups/tmp/<sanitizedTool>-<UTCstamp>-<rand>/output.txt  # 大工具/知识结果完整 JSON（Node 本地；目录 0700/文件 0600；不进 git；Node 每次成功写入后按 AG_NODE_TOOL_TMP_* 自动清理）
```

- Node 收到 `hub.node.revoked` 会 `StopAll` 并退出（不再重连）；收到 SIGTERM/ctx 取消会停止 runtime 并优雅关闭连接。
- idle 休眠：turn 完成且无在途投递时，默认 10 分钟后 Node 停掉 runtime 进程、保留 session（`processState=sleeping`）；新消息到达时用同一 session 唤醒。Node 重启后从 `state.json` 恢复 `lastAppliedSeq`/session，hello 上报 `stopped + sessionId`，Hub 的 pending replay 会按 seq 唤醒并续投。

### 4.4 Node systemd unit（Linux）

`/etc/systemd/system/agent-groups-node.service`：

```ini
[Unit]
Description=Agent Groups Node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=agentgroups
Group=agentgroups
WorkingDirectory=/opt/agent-groups
Environment=AG_NODE_WORKSPACE_ROOT=/var/lib/agent-groups-workspace
# Runtime CLI 必须在服务用户的 PATH 里（按实际安装位置调整；如 ~/.local/bin）
Environment=PATH=/usr/local/bin:/usr/bin:/bin
ExecStart=/opt/agent-groups/bin/agent-groups node run --data-dir /var/lib/agent-groups-node
Restart=on-failure
RestartSec=5
TimeoutStopSec=60
KillMode=mixed
UMask=0077
NoNewPrivileges=true
ReadWritePaths=/var/lib/agent-groups-node /var/lib/agent-groups-workspace

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now agent-groups-node
journalctl -u agent-groups-node -f
```

- **务必用同一个用户**安装/登录 runtime：systemd `User=` 的 PATH、HOME、`~/.codex`、`~/.claude` 等登录态要可见；否则 Hub 会报 `RUNTIME_UNAVAILABLE`。OpenCode 只需 `opencode` 二进制在该用户的 PATH 里（免费模型无需登录；per-agent 隔离 home 落在 `<nodeData>/agents/<id>/opencode-home`，已包含在数据目录 `ReadWritePaths` 内）。
- `Restart=on-failure`：被撤销后 `node run` 可能以非零退出（token 被拒）；**撤销后请 `systemctl disable --now agent-groups-node`**，换新 node 重新 join（见 §6）。
- 如需要更强隔离，可自行加 `ProtectSystem=strict` 等 hardening；确保上表 `ReadWritePaths` 包含数据目录/workspace，以及 runtime 的 HOME（如 DSH/Codex 缓存目录）。

### 4.5 Node launchd plist（macOS）

`~/Library/LaunchAgents/com.example.agent-groups-node.plist`（占位 label/路径）：

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.example.agent-groups-node</string>
  <key>ProgramArguments</key>
  <array>
    <string>/opt/agent-groups/bin/agent-groups</string>
    <string>node</string>
    <string>run</string>
    <string>--data-dir</string>
    <string>/Users/agentgroups/.agent-groups-node</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>AG_NODE_WORKSPACE_ROOT</key>
    <string>/Users/agentgroups/.agent-groups-workspace</string>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>StandardOutPath</key>
  <string>/Users/agentgroups/Library/Logs/agent-groups-node.log</string>
  <key>StandardErrorPath</key>
  <string>/Users/agentgroups/Library/Logs/agent-groups-node.log</string>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
```

```bash
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.example.agent-groups-node.plist
launchctl print gui/$(id -u)/com.example.agent-groups-node
# 停用/撤销后：
launchctl bootout gui/$(id -u)/com.example.agent-groups-node
```

- launchd 的 PATH 很短：把 runtime CLI（dsh/codex/claude/pi/opencode）所在目录加入 `PATH`，并确保运行 launchd 的登录用户就是登录过 runtime 的用户。
- `KeepAlive.SuccessfulExit=false`：正常退出不拉起；被撤销后若因 token 被拒反复非零退出，请 `bootout` 该 agent。
- 日志写 `~/Library/Logs/agent-groups-node.log`（不要把 token 写进参数）。

## 5. 网络 / 端口 / 权限

| 位置 | 端口/方向 | 说明 |
|---|---|---|
| Hub | `127.0.0.1:4517`（loopback） | 不对公网开放；由反代 `:443` 暴露 |
| 反代 | `0.0.0.0:443` 入站 | TLS 终结；转发 `/`、`/events`、`/api/v1/nodes/ws`、MCP 到 Hub；HTTP→HTTPS 跳转 |
| Node | 无入站端口 | 只出站 TCP 443 到 Hub 反代域名；另需出站到 runtime 的模型/包服务 |
| Node↔Node | 无 | 没有 node-to-node 帧或地址；协作全部经 Hub（F10） |

- 防火墙：只放行 443；若限制出站，至少允许 Node 访问 Hub 域名（控制面）；agent 的模型调用由 Node 上的 runtime 直接出站（按 runtime/凭据）。
- **权限**：Hub 数据目录 0700；`config.toml`/`hub.db`/`hubData/agents/<id>.json`（agent token 文件）0600；Node 数据目录 0700；`node.json` 0600；`state.json` 0600；workspace 根 0700、每个 `<workspaceRoot>/<agentId>` 0700；workspace 内 `.agent-groups/tmp` 及每次运行目录 0700、`output.txt` 0600；服务 unit 设置 `UMask=0077`。
- **凭据**：boss token（浏览器 localStorage）、agent token（Hub `agents/<id>.json`）、node token（`node.json`）、join token（一次性 15min）都不要进入 git、日志、截图或文档；Hub/Node 日志已做脱敏，但仍请检查反向代理访问日志不要记录 Authorization。

## 6. 生命周期：升级 / 回滚 / 撤销

### 6.1 升级

1. **Hub**：停 hub（systemd stop / SIGTERM）→ 替换二进制 → 启动。发布后的 DB migration append-only 自动执行（升级前自动 git checkpoint）；旧格式（v1–99）数据目录启动时直接拒绝且不改动。启动时：上次 `starting`/`running` 且未确认的 agent → `stalled`（保留 session，可恢复）；`idle` 不变（等 hello replay / 消息 auto-wake）；pending/dispatched 投保留，等 Node hello 触发 replay（运行中因 `QUEUE_FULL` 回压或可重试传输失败留下的 pending 由 Hub 有界退避自动重投、不依赖重连或手动重启）。
2. **Node**：停 node → 替换二进制 → 启动（`node run` 用 node.json 重连，hello 带全量 Agents 快照与 `lastAppliedSeq`）。Hub 收到 hello 后按快照 reconcile，并按 seq 重放未确认投递（`seq<=lastAppliedSeq` 直接结算，不重发）。
3. **版本一致**：Hub/Node 协议版本必须相同（当前 v1）；版本不匹配会被 `node.welcome{error:PROTOCOL_MISMATCH}` 拒绝。升级时先停两端的执行流量（或先升 Hub 再尽快升 Node）。回压死锁修复不改协议，但需要 **Hub 与 Node 都升级**：Node 侧 runtime supervisor 不再缓存 `QUEUE_FULL` 等失败结果，Hub 侧负责 pending 的有界退避重投与回压解除事件触发。

### 6.2 回滚

- 停进程 → 换回旧二进制 → 启动；**数据目录保持**（Node `node.json`/`state.json`/workspace、Hub `<data>` 全部保留）。
- Hub DB 无内置备份/快照；升级前请自行备份数据目录；文件型数据可 `git -C <hubData> checkout -- <path>`。旧格式（v1–99）数据会被新版拒绝且不改动，旧二进制也不应直接打开新库。
- Node 回滚只需保留数据目录与 workspace；session 与 `lastAppliedSeq` 仍在 `state.json`。

### 6.3 撤销节点（Revoke，F9）

界面 **设置 → 执行节点 → 撤销**，或：

```bash
curl -sS -X DELETE https://hub.example.com/api/v1/nodes/<node-id> \
  -H "Authorization: Bearer $BOSS_TOKEN"
```

Hub 侧立即生效：

1. 节点状态 → `revoked`；node token 立即失效（心跳、WS 握手 401，无法重连）。
2. 已连接的 node 收到 `hub.node.revoked` → `StopAll` 停掉本机全部 runtime → 退出（之后 `node run` 重连会被拒）。
3. 该 node 的 non-terminal agents（created/starting/idle/running/stalled）→ `stopped`，**保留 sessionId**（可恢复语义；不删/不归档），写 `audit_log`：`node.revoke` 与每个 agent 的 `agent.stop`（actor=boss）。
4. 该 node 的 pending/dispatched delivery → **failed**（`last_error: node revoked: ...`）：不投递、不推 cursor、不 wake、不会 replay；已 `applied` 的不动。
5. 投影：这些 agent 的 `processState=stopped`、`nodeStatus=revoked`、`sessionState=resumable`；其他 node 与其 agent 不受影响，仍可正常投递。
6. 该 node 后续迟到的 ack/event/snapshot/hello 一律被忽略并告警（ownership/revoked fence）。

撤销后：停掉该机器上的 `agent-groups-node` 服务并禁用；若这台机器还要继续作为执行节点，**重新 `node join` 注册新 node**（旧 node id/token 作废）。

## 7. 故障排查

| 现象 | 可能原因 | 处理 |
|---|---|---|
| UI 节点 `offline`/`NODE_OFFLINE` | node 服务没跑；Node→Hub 网络/DNS/TLS 不通；反代没转 WebSocket；心跳超时（45s → offline，5min+） | `journalctl -u agent-groups-node -f` / launchd 日志；`node status`；`curl https://hub.example.com/api/v1/meta`；检查反代 Upgrade/超时配置与 NTP；`node run` 是否在重连 |
| `PROTOCOL_MISMATCH` / node 反复断开 | Hub/Node 二进制版本不一致 | 两端部署同一构建产物；升级后重启 |
| `node token rejected` / WS 401 / `node revoked` | 节点已被撤销或 node.json 损坏/属于旧 node | 停服务；Hub 上重新生成 join token，`node join` 新 node；检查 `<nodeData>/node.json` 存在且 0600 |
| `RUNTIME_UNAVAILABLE`（start） | Node 上没有该 runtime CLI / 服务用户 PATH 不对 / 能力未刷新 | 在服务用户下安装/登录 runtime（`claude`、`codex`、`dsh`、`pi`、`opencode`）；systemd 配 PATH；重启 node 让 capabilities 刷新 |
| `RUNTIME_CONFIG_REQUIRED` | agent 没设 model/provider，且 Node 上没有本地 DSH 默认 | 在 Hub 编辑 agent 指定 model/provider，或配置 Node 本地 DSH 默认 |
| 给离线节点发消息没有回复 | 正常：delivery 为 `pending`，等 node hello 重连后按 seq replay；节点在线但 runtime 队列满（`QUEUE_FULL`）时 Hub 会退避自动重投 | 查看该 agent delivery 行（`pending` 非 `failed`，`last_error` 可能为 `QUEUE_FULL`）；启动 node 或等待当前 turn 结束；不要手动改 DB |
| 重启后重复回复/丢回复 | 检查 `lastAppliedSeq` 与 delivery 状态 | Node `state.json` 的 `lastAppliedSeq` 应 >= 已 applied 的 seq；Hub 日志会有 `delivery settled via lastAppliedSeq` / `hello reconcile`；重复 seq 由 Node 幂等 ack；仍异常请保留 hub.log + node 日志 |
| Agent 卡在 `stalled` | Node 崩溃/重启/断线时 agent 是 running；或 Hub 启动时未确认 | 发消息会 `hub.agent.start` 同 session 自动唤醒；或显式 Start（session 保留）；若 Node 一直 running 但状态卡住，检查 hello reconcile 日志 |
| 消息在 offline 时被标 failed | 应只有终态错误（agent stopped/error/archived、站点变更、消息缺失、runtime 配置错误）才 failed；`NODE_OFFLINE` 等是 pending | 看 delivery `last_error`；若是 `node revoked`/`agent is stopped` 属预期；否则附日志反馈 |
| SSE/WS 频繁断 | 反代 `proxy_read_timeout` 太短、`proxy_buffering on`、缺少 Upgrade 头 | 按 §3.3 调大超时、关闭 buffering、设置 `proxy_set_header Upgrade/Connection` |
| 撤销后机器仍反复重连 | 旧 `node run` 服务还在跑（非零退出被 systemd 拉起） | `systemctl disable --now agent-groups-node` / `launchctl bootout ...`；重新 join 新 node 才可再用 |

日志位置：Hub `<hubData>/logs/hub.log`（JSON；`[obs] log_level = "debug"` 更详细）；Node 前台 stderr，systemd 用 `journalctl -u agent-groups-node`，launchd 见 plist 的 `StandardOutPath/StandardErrorPath`。日志不含 token；如自行配置反代访问日志，请确认不记录 `Authorization` 头。

## 8. 已知边界

> **节点构建兼容与自更新**：Hub 只接受声明范围内的 Node 构建（当前 `>=1.0.1 <1.1.0`，后缀不影响；同一构建标签视为兼容）。不兼容节点仍能连上以便升级，但不能在其上创建/启动新 agent（`NODE_VERSION_INCOMPATIBLE`）。Hub 托管各平台 Node 二进制，boss 可在设置页「执行节点」点击「更新」或调用 `POST /api/v1/nodes/{id}/update`；没有 `node.update` 处理逻辑的旧节点需先手工升级一次。完整部署、产物构建（`make node-dist`）与安全边界见 [deploy.md](deploy.md) §7。

- 本页的证书/反代/systemd/launchd 是手工示例；自动签发、安装脚本、签名/公证、自动升级未做。
- 没有 node token 轮换 UI/API（轮换 = 撤销旧节点 + 重新 join）；没有多 Hub/HA。
- 跨节点不共享工作区/文件（`<workspaceRoot>/<agentId>` 留在各 Node 本机）。大工具/知识结果（超过 1KB 或 100 行；`lines` 对 content 结果按真实内容行数、其他结果按 pretty-print JSON 行数计）由 Hub 经既有 Hub↔Node WebSocket（`hub.tool.output.write`）转给执行该 agent 的 Node，并写入该 Node 的 `<workspaceRoot>/<agentId>/.agent-groups/tmp/<sanitizedTool>-<UTCstamp>-<rand>/output.txt`；tool result envelope 的 `tmpDir/file/preview/hint` 指向该 Node 本地路径（其他节点不可见/不可读）。单次转发必须放入一个 4 MiB（`MaxFrameBytes`）帧，更大结果返回 `TOOL_OUTPUT_TOO_LARGE` 失败 envelope（无 `tmpDir`、不分片；知识文档 ≤256KB 安全，其他超大工具结果需缩小/分页）。节点离线、旧版（未声明 `toolOutput` 能力）、ack 超时（10s 有界）或 ack 非法时返回带 `error`+`preview`+`hint` 的失败 envelope，**不返回 Hub 本地路径、不回退 Hub 本地 tmp**；旧节点需先升级。Node 本地 tmp 由 Node 在每次成功写入后只清理该 agent 自己的 tmp：按 `AG_NODE_TOOL_TMP_RETENTION_DAYS`（默认 7 天）、`AG_NODE_TOOL_TMP_MAX_MB`（默认 200 MiB/agent）、`AG_NODE_TOOL_TMP_MAX_DIRS`（默认 512 run 目录/agent）最旧优先淘汰（当前结果保留；不跟随 symlink、不跨 agent），Hub `[tmp]` 清理只覆盖 Hub 本地回退目录。
