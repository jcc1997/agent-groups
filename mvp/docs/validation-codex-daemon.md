# 验证：Codex 守护进程能否让桌面端看到我们的 leader

> task-26 · 技术验证 · 2026-11-24
> 结论全部来自本机实测；证据在 [`spike/codex-daemon/`](../spike/codex-daemon/)（脚本可复跑，日志 `logs/*.jsonl`）。
> 全程使用临时 `CODEX_HOME`，**未写用户 `~/.codex`**、未改 Codex/DSH 安装目录。

## 0. 一句话结论

**机制上能，现状下不能，共享的代价是放弃独立 `CODEX_HOME`。**

Codex 确实有 dsh web 的等价物，但形状不同：不是"leader 进程本身带 UI"，而是**每个 `CODEX_HOME` 一个托管守护（app-server 监听 unix WebSocket）+ 同版本原生客户端默认复用这个共享守护**。所以"另一个客户端看到并直接聊我们建的 leader thread"在**同一守护内成立**（已用桌面端同版本 0.169 客户端实测：resume + 真实回合 + 双方读回）。但本机的桌面端/IDE 各自拉起 **stdio 嵌入式 app-server**、用户 `~/.codex` 里**没有守护**，因此它们**默认看不到**我们独立 `CODEX_HOME` 里的 leader。要让桌面端看到，就必须让 leader 的守护跑在桌面端使用的 `CODEX_HOME`（实际只能是 `~/.codex`）——即**放弃独立 `CODEX_HOME`**；另一条 `enable-remote-control` 的路是**出站云 relay + 账号**，本轮只验到开放面，能否被桌面端消费**未验证**。

## 1. 三栏速查

### 能

| # | 结论 | 证据 |
|---|---|---|
| C1 | 用一个**独立 `CODEX_HOME`** 起托管守护，adapter 连上并发真实回合 | 01 L2–L5b；02 T1；06 N1 |
| C2 | **第二个独立客户端**（另一条 unix 连接/另一个进程）能看到同一守护里第一个客户端建的 thread：`thread/list`、`thread/read(includeTurns)`、`thread/resume` 都成功 | 02 T2/T3/T4；06 N1b |
| C3 | 第二个客户端能在这个 thread 上**继续真实对话**，第一个客户端之后读到完整内容（跨客户端同一会话、双向可见） | 02 T5；06 N3 |
| C4 | 同一台机器可并存**多个** `CODEX_HOME` 守护：pid/socket 不同、thread 互不可见、停一个不影响另一个 | 03 I1–I6 |
| C5 | 守护生命周期可控：`daemon start` 幂等（`alreadyRunning`，pid 不变）、`daemon version` 报 CLI/守护/app-server 三方版本、`daemon stop` 后进程退出并清 socket；启动耗时 ~133ms | 01 L6/L7/L7a/L7b |
| C6 | 控制面是**本地 unix socket**，文件 0600 / 目录 0700；`initialize` 回报的 `codexHome` 就是该临时 home（隔离可自证） | 01 L3/L5/L5b |
| C7 | 桌面端同版本（0.169）的 CLI **自己就能安装 daemon 包并起守护**（不需要 curl 装 standalone） | 04 R6 |
| C8 | leader thread 落在**默认 `thread/list`** 里（source 被判为交互类 `vscode`），而 GUI 会话列表用的就是同一个查询 | 06 N1b |
| C9 | 同一 thread 并发写**不会并行双跑/静默双写**：0.134 上第二个 `turn/start` 的输入被**并入当前回合**（steer 语义），后到指令接管本轮 | 02b C1–C7 |

### 不能

| # | 结论 | 证据 |
|---|---|---|
| X1 | **homebrew 安装不能直接起托管守护**：`daemon start` 要求 `<CODEX_HOME>/packages/standalone/current/codex` 的 managed standalone 安装 | 01 L1 |
| X2 | **`codex app-server proxy` 不能当"连守护的客户端"用**：它只是"stdin 字节原样转发"的字节泵，而 0.134/0.169 的控制 socket 是 **WebSocket** 端点；裸 JSONL 被对端关闭，proxy 报 broken pipe、拿不到任何 JSON-RPC 响应 | 00 P1/P2/P3 |
| X3 | **跨进程接管守护持有的 thread 会被单写者锁拒绝**：`codex exec resume <threadId>`（自己起 in-process app-server 的另一个进程）报 `thread ... already has an active writer`（code -32600） | 06 N2a |
| X4 | `thread/unsubscribe` **不释放** writer lease；adapter **断开连接**后 11 秒内跨进程接手仍被拒（lease 不随连接关闭立即释放） | 06 N2b/N2c |
| X5 | **让桌面端看到"独立 `CODEX_HOME`"里的 leader**：不行。桌面端 app-server 的 `CODEX_HOME` 固定是 `~/.codex`，`~/.codex` 里没有守护/控制 socket 可接 | 05 §1/§2/§3 |
| X6 | **`enable-remote-control` 不开放本地网络端口**（不是"让局域网里的桌面端直连"）：前后 `lsof` 都没有 codex TCP LISTEN，只改 `app-server-daemon/settings.json` 并**重启 app-server** | 04 R2/R4/R5/R5b；03 对照 |
| X7 | 桌面端/IDE 当前都**不是**共享守护的客户端：桌面端是 GUI 派生的 `app-server --listen stdio://`（`CODEX_HOME=~/.codex`），VS Code 扩展另有两个 stdio app-server；三者互不相连 | 05 §2/§3/§7 |

### 未验证

| # | 未验证项 | 为什么没验 / 强证据指向 |
|---|---|---|
| U1 | **桌面端 GUI 在 `~/.codex` 里存在守护时会不会自动附连**（而不是继续派生嵌入式 app-server） | 验证需要往用户 `~/.codex` 写守护目录并重启用户 GUI，超出本轮只读约束。强证据：同版本 CLI `--no-daemon` 的帮助原文是 “Run **without the shared background server, even if it is already running**”；字符串里有 “local daemon connection failed; starting embedded app server”“Use /daemon to manage the local background server”“Not connected to the local background server.” —— 说明客户端**默认优先复用共享后台服务** |
| U2 | `enable-remote-control` 在**登录后**的真实行为；桌面端能否作为 remote client 消费本机守护 | enrollment 是出站 websocket（`websocket_url/account_id/environment_id`），会把这台机器注册进用户的 ChatGPT 账号，属账号侧副作用，本轮不做。实测无凭据时状态 `disabled → connecting → errored`，`environmentId` 始终 null |
| U3 | 桌面端（0.169）与守护（0.134）**跨版本**混用的完整场景 | 本机三版本并存（0.134 / 0.164-alpha / 0.169-alpha）；我们的 JSON-RPC 客户端对 0.134 与 0.169 守护的 initialize/thread/turn 都能用，但"同一 `~/.codex` 里 0.169 桌面端客户端 + 0.134 守护"没验 |
| U4 | GUI/TUI **渲染层**能否真的把会话画出来 | TUI `codex resume` 在无人值守 pty 下起不来（卡在终端能力探测/立即退出，`script` 拿不到可读画面），GUI 更无法在无人值守环境验 |
| U5 | 0.134 上的**跨进程**单写者锁 | 02/02b 的 0.134 只验了"同一守护内多客户端"；跨进程锁是在 0.169 上复现的（06 N2a） |

## 2. 本机环境与口径

| 项 | 值 |
|---|---|
| homebrew `codex` | `codex-cli 0.134.0`（`/opt/homebrew/bin/codex`） |
| ChatGPT.app 自带 codex（桌面端用的版本线） | `codex-cli 0.169.0-alpha.11.1`（`/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex`） |
| VS Code 扩展 codex | `codex-cli 0.164.0-alpha.11.1` |
| 桌面端进程 | `ChatGPT` pid 51738 → 子进程 89647 `codex app-server --listen stdio://`，`CODEX_HOME=/Users/jinchao.chen/.codex`；另有 51807 code-mode host app-server |
| VS Code 扩展进程 | 27676 / 27693，各一个 `app-server`（默认 stdio），`CODEX_HOME` 未显式设置 ⇒ 默认 `~/.codex` |
| 用户 `~/.codex` | **没有** `app-server-daemon/`、`app-server-control/`、`packages/` ⇒ 没有任何托管守护；也没有 codex 的 TCP 监听 |
| `~/.codex/ipc/ipc.sock` | 桌面端自己的 IPC（持有者是 “Code Helper”，pid 27506），与 app-server 的 control socket 不是一回事 |
| 真实模型回合 | 复用本机已验证代理 `http://127.0.0.1:15721/codex/v1`（provider `custom`），凭据从 `~/.codex/auth.json` **只读**拷进临时 home |

所有实验的 `CODEX_HOME` 都在 `/tmp/agcd/<run>/home*`；`05-desktop-probe.sh` 对 `~/.codex` 只做 `ls/stat/ps/lsof/strings`。

## 3. 机制拆解（实测定型）

```mermaid
flowchart LR
  subgraph HOME["<CODEX_HOME>（每个 home 一份，完全隔离）"]
    D["托管守护<br/>codex app-server --listen unix://"]
    S["app-server-control/app-server-control.sock<br/>（unix + WebSocket，0600）"]
    ST["app-server-daemon/<br/>pid/settings/logs"]
    SESS["sessions/*.jsonl<br/>state db"]
    D --- S
    D --- ST
    D --- SESS
  end
  A["adapter（平台）<br/>WS-over-unix JSON-RPC"] --> S
  B["第二个客户端<br/>（桌面端等价物）"] --> S
  C["原生 CLI<br/>codex exec / TUI"] -->|默认复用共享守护| S
```

实测定型的 8 条事实：

1. **守护状态目录** `<CODEX_HOME>/app-server-daemon/`：`app-server.pid`、`daemon.lock`、`settings.json`、app-server 的 stderr 日志。
2. **守护实际托管的进程**：`<CODEX_HOME>/packages/standalone/current/codex app-server --listen unix://`（0.169 是 `packages/app-server-daemon/.../bin/codex ... --managed-daemon`）。
3. **控制 socket** `<CODEX_HOME>/app-server-control/app-server-control.sock`：**WebSocket over unix**。裸 JSONL 会被直接关闭；`codex app-server proxy` 只是字节泵，用它连会 broken pipe（00 P1/P2/P3）。
4. **`CODEX_HOME` 决定一切**：socket、sessions 落盘、thread 列表、state db 都按它隔离；`initialize` 的响应里直接回报 `codexHome`，可自证没串（03 I2）。
5. **守护需要 managed standalone 安装**：homebrew 安装会报 `managed standalone Codex install not found at ...`；三条可行路径：
   - 按提示 `curl -fsSL https://chatgpt.com/codex/install.sh | sh`（联网装 standalone）；
   - **用 ChatGPT.app 自带的 0.169 CLI**：`daemon start` 会自己把 daemon 包安装到 `<CODEX_HOME>/packages/app-server-daemon/`（04 R6，推荐：零下载、版本与桌面端一致）；
   - 把本机同版本 codex 软链到 `<CODEX_HOME>/packages/standalone/current/codex`（本 spike 多数用例用这个，纯离线）。
6. **`enable-remote-control` 是出站 enrollment，不是本地监听**：只翻 `settings.json` 的 `remoteControlEnabled`，并重启被托管的 app-server；无凭据时状态 `disabled → connecting → errored`，`environmentId` 保持 null；前后都没有 TCP LISTEN（04 R2/R3/R3b/R5/R5b）。RPC `remoteControl/status/read` 需要 `initialize.capabilities.experimentalApi = true`。
7. **单写者锁是 thread-store 级、跨进程的**：守护持有某 thread 时，另一个 codex 进程（自己起 in-process app-server）`thread/resume` 会 `active writer` 失败（06 N2a）；`thread/unsubscribe` 与客户端断开都不立即释放（06 N2b/N2c，≥11s）。但**同一守护内**的第二个客户端可以 resume 并继续聊天（06 N3）。
8. **unix socket 路径长度是硬约束**：完整路径必须 < macOS `SUN_LEN`(104)。放到 `/var/folders/...` 的默认 TMPDIR 下会起不来（`path must be shorter than SUN_LEN`）；0.169 的做法是把真 socket 放 `/private/tmp/codex-daemon-<pid>/<hash>`，再在 `<CODEX_HOME>/app-server-control/` 里放符号链接（04 R6 `socketIsSymlink`）。

## 4. 逐题回答

### Q1 能不能起自己的守护，让 adapter 连上，另一个客户端看到同一 thread？

**能。** 独立 `CODEX_HOME` 起守护（01），adapter 连上发真实回合（02 T1 / 06 N1），第二个独立客户端 `thread/list` 能看到、`thread/read(includeTurns)` 能读到 user+assistant 内容、`thread/resume` 能接回（02 T2/T3/T4 / 06 N1b），还能继续真回合（02 T5 / 06 N3）。

> 两个注意点（都踩过）：
> - `thread/list` 默认只列**交互类来源**（`cli/vscode/appServer`），`exec`/`subAgent` 默认被过滤；未发过消息的 thread 要先 `thread/load` 或看 `thread/loaded/list` 才可见。
> - 控制 socket 是 WebSocket，客户端必须自己实现 RFC6455（`lib/ws-unix-client.mjs` 约 250 行、无依赖）。

### Q2 如果必须用用户 `~/.codex` 和用户已起的守护，adapter 能不能接进去？会不会互相干扰？

分两半回答：

- **"用户已起的守护"不存在**：本机 `~/.codex` 没有 `app-server-daemon`/`app-server-control`，也没有 codex 的 TCP 监听；桌面端与 VS Code 各自拉起的是 **stdio 嵌入式 app-server**（05 §1/§2/§7）。所以"接进去"这件事当前**没有对象可接**。
- **假设把 leader 挪进用户 `~/.codex`（共享）**：不会静默双写，会被 **thread-store 单写者锁**挡住——跨进程的第二个 codex 打开同一 thread 直接 `already has an active writer`（06 N2a），且 `thread/unsubscribe`/断开连接都不立即释放 writer（06 N2b/N2c）。要"共用"只能让桌面端**也作为同一个守护的客户端**（同守护多客户端实测可以：06 N3）。另外 0.134 上同一 thread 的并发 `turn/start` 不是报错，而是把第二段输入**并入当前回合**，后到指令接管本轮（02b C1–C7）——这是行为级干扰，不是数据损坏。

### Q3 `enable-remote-control` 到底开放了什么？对隔离意味着什么？

**没有开放任何本地网络监听。** 它做三件事（04）：把 `remoteControlEnabled=true` 写进 `<CODEX_HOME>/app-server-daemon/settings.json`；重启被托管的 app-server；app-server 进入 `connecting` 并尝试**出站** enrollment（`websocket_url/account_id/environment_id`，0.169 还多了 `remoteControl/pairing/*`），无凭据时落到 `errored`。

对隔离的含义：

- 隔离**没有被破坏**：控制面仍是 0600 的本地 unix socket；remote control 不引入局域网/公网监听面（04 R2/R5）。
- 但它把"本机守护"变成"**该 ChatGPT 账号可远程控制的一台机器**"（字符串：“This machine is available for remote control as …”）。要做"桌面端远程聊 leader"，这条路的代价是**账号 + 云端 relay + 用户授权**，而不是网络配置。本轮**没有**用用户账号真实 enrollment（见 U2）。

### Q4 桌面端能不能看到我们建的 thread？

- **机制层：能。** 用桌面端同版本 0.169 原生客户端实测了等价场景：同一守护内第二个客户端 resume 我们的 thread、发真回合、双方读回（06 N3）；leader thread 也在默认 `thread/list` 里（06 N1b）。
- **现状层：不能。** 桌面端 GUI 的 app-server 固定 `CODEX_HOME=~/.codex`，而我们的 leader 在 `/tmp/...` 的独立 home 的守护里；`~/.codex` 里也没有守护可供 GUI 附连（05）。
- **GUI 自动附连：未验证（U1）**，这是唯一没证的环节；同版本 CLI 的 `--no-daemon` 文案与字符串**强指向**"有共享后台服务就默认用它"。

### Q5 Codex 作为 leader 时，用户能不能在桌面端直接跟它聊？代价是什么？

**有条件能：** 前提是 leader 的 app-server（守护）与桌面端处在**同一个 `CODEX_HOME`**，且桌面端**作为该守护的客户端**接入（而不是自己再起嵌入式 app-server）。代价见下节。

## 5. 桌面端能否共享？三条路与代价

| 路线 | 做法 | 桌面端能否看到 leader | 代价 |
|---|---|---|---|
| **A. 共享用户 `~/.codex`** | 在 `~/.codex` 起 0.169 守护；leader 作为其中一个 thread；桌面端/IDE 作为同一守护的客户端 | **理论上能**（同守护多客户端已实证；GUI 附连 U1 未验证） | **必须放弃独立 `CODEX_HOME`**：①与用户全部历史会话/配置/state db 混在一起；②守护版本要与桌面端版本线兼容（本机 0.134/0.164/0.169 三版本并存，U3）；③writer lease 由守护持有——若桌面端走嵌入式 app-server 就仍会被 `active writer` 挡住（06 N2a）；④安全边界没了：leader 的沙箱/审批/MCP 受用户 Codex 配置影响 |
| **B. 独立 `CODEX_HOME` + remote-control** | 守护留在我们的 home，`enable-remote-control` 出站 enrollment，桌面端以 remote client 接入 | **未验证**（U2） | 需要用户 ChatGPT 账号授权；流量经云端 relay；等于把本机注册成账号下可远程控制的 environment；0.134 只有 enrollment（0.169 才有 pairing） |
| **C. 不共享（本轮默认）** | leader 留在独立 home 的守护里；聊天入口用平台自己的 UI/协议（Codex 只作第二运行时，见 `docs/validation-codex-runtime.md`） | **不能**（桌面端看不到） | 需自己做 chatbox；但隔离、安全、版本全部独立，零用户状态耦合 |

**一句话代价：想让桌面端看到 leader，就必须放弃独立 `CODEX_HOME`（路线 A），或接受账号/云端 relay（路线 B）；没有第三条"既隔离又让桌面端原生看到"的路。**

## 6. 对平台设计的直接影响

1. **adapter 连"守护"而不是 stdio app-server**：一个 agent 一个 `CODEX_HOME` + 一个托管守护，控制面走 **WS-over-unix JSON-RPC**（`lib/ws-unix-client.mjs` 可直接复用）。stdio 只适合"进程生命周期=会话生命周期"的临时用法。
2. **一 agent 一守护/一 home 仍然是最稳的身份与隔离边界**（MCP 实例、session、thread 列表都按 home 隔离；task-22 结论继续成立）。若要多 agent 共用一个守护，就要接受"桌面端可见性"和"单写者锁"的新约束。
3. **单写者锁要建模进生命周期**：`thread` 的写权归属一个客户端/进程；交接必须让出（当前实现里最干净的是"让守护自己持有、别的客户端用 resume 加入"；跨进程接手目前会被拒）。`thread/unsubscribe` 不等于释放。
4. **可见性口径**：`thread/list` 默认只列交互类来源；平台建的 thread 目前 source 判为 `vscode`，会出现在 GUI 会话列表。若要"平台内部会话不打扰用户"，可以主动用 `exec`/`custom` 来源或 `sourceKinds` 过滤。
5. **版本策略**：桌面端自带 0.169-alpha；部署时优先用**和用户桌面端同一条版本线**的 CLI 来装守护（`packages/app-server-daemon` 自动安装），避免跨版本线程/协议差异（U3）。
6. **运维硬约束**：macOS unix socket 路径 < `SUN_LEN`(104)，`CODEX_HOME` 不能太深；`0900`/`0600` 权限要在部署脚本里校验。
7. **安全**：`enable-remote-control` 是出站注册，不是开端口；如果平台提供"远程/跨设备控制"，要按"账号级暴露"对待，给显式开关与审计。

## 7. 唯一还没证的一步（建议下一步）

> 在有用户明确授权的前提下，只做一件事：**在 `~/.codex` 起一个 0.169 守护，观察桌面端是否停止派生嵌入式 app-server、会话列表里能否看到我们建的 thread**；验证后 `daemon stop` 并恢复现场（不删用户会话）。
>
> 具体形态：先记录 `~/.codex` 现状与桌面端进程树 → `CODEX_HOME=~/.codex <bundled codex> app-server daemon start` → 观察 `ChatGPT.app` 是否不再派生 `--listen stdio://` 子进程、`thread/list`（GUI 会话列表）是否出现我们共享 home 里建的 thread → `daemon stop`。
> 这一步决定路线 A 是否真的成立；本轮因为"不写用户 `~/.codex`"的约束没有做。

## 8. 复跑

```bash
bash spike/codex-daemon/run-all.sh          # 00→01→02→02b→03→04→05→06 全跑，逐项 PASS/FAIL
node spike/codex-daemon/01-lifecycle.mjs    # 也可以单跑
```

每次运行把现场留在 `/tmp/agcd/<run>/`（home、sessions、daemon 日志、各客户端 JSONL、TUI 输出），机器可读证据追加到 `spike/codex-daemon/logs/*.jsonl`。

## 9. 证据索引

| 文件 | 内容 |
|---|---|
| `spike/codex-daemon/00-proxy-probe.mjs` + `logs/00-proxy-probe.jsonl` | proxy 是字节泵 / 真 socket 是 WS / 裸 JSONL 被拒（P1–P3b） |
| `spike/codex-daemon/01-lifecycle.mjs` + `logs/01-lifecycle.jsonl` | 守护生命周期、standalone 要求、socket 权限、codexHome 自证（L1–L8，11/11） |
| `spike/codex-daemon/02-two-clients.mjs` + `logs/02-two-clients.jsonl` | 一守护两客户端 + 真回合 + list/read/resume + 落盘位置（T0–T9，11/11） |
| `spike/codex-daemon/02b-concurrent.mjs` + `logs/02b-concurrent.jsonl` | 同 thread 并发写的真实语义（C1–C7，7/7） |
| `spike/codex-daemon/03-isolation.mjs` + `logs/03-isolation.jsonl` | 两 home 两守护隔离（I1–I6，6/6） |
| `spike/codex-daemon/04-remote-control.mjs` + `logs/04-remote-control.jsonl` | enable-remote-control 开放面 / 0.169 差异（R0–R7，10/10） |
| `spike/codex-daemon/05-desktop-probe.sh` + `logs/05-desktop-probe.txt` | 桌面端/IDE 只读侦察、版本、`--no-daemon` 口径、无守护目录 |
| `spike/codex-daemon/06-native-client.mjs` + `logs/06-native-client.jsonl` | 原生客户端 vs leader thread：跨进程锁、同守护可聊、TUI 限制（N0–N6，10/10） |
| `spike/codex-daemon/lib/*.mjs` | 可复用的最小客户端（WS-over-unix + JSON-RPC）与 home/daemon 封装 |

关键原始输出（节选，全部可在对应 jsonl 里找到全文）：

```text
# 01 L2：伪造 standalone 布局后 daemon start
{"status":"started","backend":"pid","pid":16762,"managedCodexPath":"/private/tmp/agcd/01-.../home/packages/standalone/current/codex","managedCodexVersion":"0.134.0","socketPath":"/private/tmp/agcd/01-.../home/app-server-control/app-server-control.sock","cliVersion":"0.134.0","appServerVersion":"0.134.0"}

# 01 L1：homebrew 直起的报错
Error: managed standalone Codex install not found at .../packages/standalone/current/codex
This command requires the standalone install managed by the Codex installer, ...

# 02 T2：第二个客户端的 thread/list 看到第一个客户端建的 thread
{"id":"01a20b6f-0920-...","status":{"type":"idle"},"cwd":"/tmp/agcd/02-.../ws","path":"/private/tmp/agcd/02-.../home/sessions/2026/11/24/rollout-...jsonl"}

# 02b C3/C5：并发输入被并进当前回合，后到指令接管
rivalTurnId=01a20b6a-... rivalTurnEvents=0 rivalUserItemEvents=1 rivalUserTurnIds=["01a20b6a-02d3-..."]
finalAgentText="RIVAL"

# 06 N2a：跨进程接管被单写者锁拒
thread ... already has an active writer (code -32600)

# 06 N3：同守护第二个客户端能聊
resumed=01a20b78-... replyB="AG-DESKTOP-OK"
rows=[{userTexts:["记住这个词：AG-LEADER-001。只回复这两个字符：OK"],agentTexts:["OK"]},
      {userTexts:["再回复这四个字符：AG-DESKTOP-OK"],agentTexts:["AG-DESKTOP-OK"]}]

# 04 R5：enable 之后仍无 TCP 监听
tcpListen=[] statusAfter={"status":"errored","serverName":"...","installationId":"...","environmentId":null}

# 05：桌面端 app-server 的 CODEX_HOME
89647 10568 .../CodexCLI.app/Contents/MacOS/codex app-server --listen stdio://
CODEX_HOME=/Users/jinchao.chen/.codex
# 05：--no-daemon 的帮助原文
--no-daemon
    Run without the shared background server, even if it is already running
```

## 10. 限制与不要误读

- **不写用户 `~/.codex` 是本轮硬约束**：所以"桌面端 GUI 附连"只能停在 U1（强证据但未实测），不能据此声称"桌面端已经能聊"。
- **没有做真实 remote-control enrollment**：用到用户账号、会改变账号侧的机器注册状态，属账号副作用，不在本轮授权内（U2）。
- **GUI/TUI 渲染层没验**：无人值守 pty 下 TUI 起不来（U4）；"能聊"的证据来自同版本 CLI 的协议层与同守护多客户端，不是截图。
- **0.134 与 0.169 不等价**：remote control 能力（0.134 只有 enrollment，0.169 有 pairing）、socket 布局、守护安装方式都有差异；引用结论时请带上版本。
- `app-server` 相关能力在 Codex 里仍是 experimental（CLI 自身标注 `[experimental]`），版本升级可能改协议/路径。
