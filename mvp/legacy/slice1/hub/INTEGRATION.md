# hub ↔ driver / CLI 集成说明书（slice-1 / slice-1.1）

- 状态：实现完成 · 2026-11-24（slice-1.1：会议禁线程 + SQLite 持久化；task-28：追平唤醒下沉 / deleteAgent / agent start token；task-30：CLI 透传 dsh web 模式）
- 范围：`hub/`、`cli/`、`scripts/slice1-smoke.sh` 与外部（`driver/`、boss）之间的全部接口约定，
  以及实现时对 `docs/slice-1.md` / `docs/td-runtime.md` / `docs/decisions/ADR-0005-persistence.md` 的口径取舍。
- 结论先行：**hub 与 `driver/` 的帧形状完全对齐**（方法名、载荷按 `docs/slice-1.md`；
  只把「返回怎么带回来」定死成 `*_result` 帧，双方一致）。**会议房间禁止建线程**（slice-1.1 修正，
  原先的文档矛盾因此消解，见 §7.1）。**持久化按 ADR-0005 用 node:sqlite（WAL）**，见 §7.4。
- 运行环境：hub 需要 Node ≥ 22.5（`node:sqlite`）；本机默认 PATH 的 node 是 v20，脚本用
  `scripts/lib/node.sh` 解析（见 §7.5）。

---

## 1. 传输与启动顺序

- unix domain socket（默认 `$AG_HOME/hub.sock`，`AG_HOME` 默认 `~/.ag`；`AG_HUB_SOCKET` 显式覆盖）。
- JSONL：一行一个 JSON，每帧都有 `type`；协议号 `protocol:1`。
- hub 是监听方，`driver/` 插件是连接方（断线按指数退避重连；hub 后起也能被连上）。
- hub 进程必须跑在支持 `node:sqlite` 的 Node（≥ 22.5）上；`ag up` 会把 hub 自动换到解析出的 Node 24
  （见 §7.5）。hub 在 listen 之前先打开 `$AG_HOME/hub.db` 并从库恢复房间/消息/线程/水位/agent 注册。
- **订阅语义包含「追平唤醒」**：任何订阅路径（ready 自动订阅、`room_enter`、中途 `room.add-member`）只要
  订阅时未读 > 0，connector 进 `catchingUp`（不投房间消息）的同时，hub 会直接给该 agent 投一条
  **系统提示（`deliver` + `mode:'steer'`，不是房间消息）**，把它叫醒去 `room_read`。见 §4.1。
- 启动顺序（`ag up` → `ag agent add`）：
  1. `ag up` 起 hub 并 **先 listen**；
  2. `ag agent add` 调 hub `agent.add` 拿 `agentId/token/agentDir`，再 spawn
     `node driver/launch.mjs --agent-id … --agent-name … --agent-dir … --hub-socket … --token … [--session-id …]`
     为 **detached 后台进程**；launcher 等 `<agentDir>/ready.json`（= hub 已回 `ready_result ok`）后退出 0，Host 常驻；
  3. CLI 轮询 hub 直到该 agent `connected && ready`（real 120s 超时、stub 20s），超时会打印 launcher 日志尾巴。
- 模型凭据：launch **只透传自己 env 里的 `DEEPSEEK_API_KEY` 或 `--credentials-file` / `AG_CREDENTIALS_FILE`**，
  不读用户 `~/.dsh`。CLI 本身不猜凭据；smoke 只读解析 `~/.dsh/.credentials.yaml` 的 `KEY: value` 行，
  把对应 key 放进 launch 的 env（不打印、不落盘），并哈希校验 `~/.dsh` 未被改。
- **模型路由**（本机实测口径）：
  - `deepseek-official / deepseek-v4-flash` 是本机注册的 DeepSeek 官方路由；本机 `DEEPSEEK_API_KEY`
    余额不足，真实回合会立刻 `turn.finished(reason=error)`，会话日志里是
    `Insufficient Balance … code=QUOTA status=402`。这是环境问题，不是链路问题。
  - 本机可用的路由是用户 web profile 在用的 `opencode-go / deepseek-v4.1-flash`。但 base profile 里
    `llm-pi-ai` 插件是 **dormant** 的（没有 provider 配置就不注册路由），所以独立 profile 需要一行 patch：
    ```yaml
    - id: llm-pi-ai
      name: "@deepseek-ai/dsh-llm-pi-ai"
      config:
        providers:
          opencode-go:
            apiKeyEnv: OPENCODE_GO_API_KEY
    ```
    CLI 为此提供 `--dsh-profile-patch <file>`（env `AG_DSH_PROFILE_PATCH`）：spawn launch 前把文件预置到
    `<agentDir>/dsh-home/profiles/ag/cordis.patch.yml`（已存在则不覆盖）。smoke 自动生成这个 patch，
    并从 `~/.dsh/.credentials.yaml` 只读取 `OPENCODE_GO_API_KEY` 注入 launch env。
  - 选择顺序：`SLICE1_PROVIDER`/`SLICE1_MODEL` 显式指定 → 有 `OPENCODE_GO_API_KEY` 用 opencode-go →
    有 `DEEPSEEK_API_KEY` 用 deepseek-official。

### 持久化（slice-1.1 起）

- 所有「丢了就回不来」的数据落 SQLite：`$AG_HOME/hub.db`（WAL），见 §7.4 的表结构与恢复语义。
  agent 注册（含 token / sessionId / homeDir / role / name / status / 当前订阅房间）、房间、成员、消息、
  线程、followers、水位、通知队列、审计事件都在库里。
- connector 的窗口计时、在途批次与租约、渲染后的信封**不落库**：重启后按库里的水位 + 未确认通知重算。
- slice-1 内存版留下的 `$AG_HOME/agents.json` 会在首次启动时自动导入并在成功后改名为 `agents.json.imported`。

---

## 2. driver → hub 帧

| type | 载荷 | hub 回应 |
|---|---|---|
| `hello` | `{protocol, agentId, token, pid?, agentDir?, plugin?, dshHome?, agentName?}` | `{type:'hello_result', ok:true, protocol, agent:{agentId,name,role,sessionId,roomId}}`；失败 `{ok:false, error:{code:'UNAUTHORIZED'\|'UNKNOWN_AGENT'\|'BAD_HELLO', message}}` |
| `ready` | `{agentId, sessionId, resumed?, recovery?, cwd?, pid?}` | `{type:'ready_result', ok:true, agent, room, subscribed:{state,unread}}` |
| `tool_call` | `{requestId, agentId?, sessionId?, tool, args}` | 稍后 `{type:'tool_result', requestId, ok:true, result}` 或 `{requestId, ok:false, error:{code,message,hint?,retryable}}` |
| `event` | `{event:'turn.started'\|'turn.finished'\|'status', agentId, sessionId?, turn?, ts?, reason?, status?}` | 无 |
| `deliver_result` | `{inputId, ok, applied?, messageId?, error?}` | 无 |
| `pong` | `{ts}` | 无 |

规则：

- `hello` 失败不断连；driver 退避重连，Host 不退出。同一 `agentId` 重连会替换旧连接。
- `hello` 成功才允许 `ready`；`ready` 成功后 hub 才可能 `deliver`。启动失败阶段允许先收到 `event status=error`（此时没有 ready），hub 只记审计。
- 事件去重：带 `ts` 的事件按 `(agentId, event, turn, ts)` 容忍重连补发的重复。
- 未识别 `type`：hub 记日志；帧里带 `requestId`/`id` 时回 `{type:'error', error:{code:'UNKNOWN_TYPE'}}`（driver 只记日志）。

## 3. hub → driver 帧

| type | 载荷 | driver 回应 |
|---|---|---|
| `deliver` | `{inputId, text, mode:'steer'\|'followup'}` | `{type:'deliver_result', inputId, ok:true, applied, messageId?}` 或 `{ok:false, applied:null, error:{code, message}}` |
| `ping` | `{}` | `{type:'pong', ts}` |
| `error` | `{error:{code,message}}` | 无 |

- **只在 `ready` 之后 deliver。**
- `deliver_result.ok:false`（如 `NOT_READY`）或 15s 超时：**hub 不推进水位**，约 1s 后用新 `inputId` 重试同一批。
- `mode` 选择：agent 有 `turn.started` 未收 `turn.finished` → `steer`；否则 `followup`。driver 分别调 `agent.steer()/followup()`。
- 断线时 agent 置 `connected:false/ready:false/status:'offline'`；连接器 pending 批次保留，重连 `ready` 后重投
  （hub 在 ready 时**不会**重新 subscribe，避免把连接器打回 `catchingUp`）。

## 4. 工具面（hub 侧路由）

驱动侧 schema：`room_read {afterSeq?, limit?, rootMessageId?, threadId?}`、`room_say {text, mentions?}`、
`thread_say {rootMessageId, text, mentions?}`、`room_enter {roomId}`、`room_leave {}`。

- `mentions` 接受：成员 id / 显示名 / agentId / agent 名（hub 统一解析；不存在 → `BAD_MENTION`）。
- `room_read`：默认读「当前订阅房间的房间层」；带 `rootMessageId`/`threadId` 读该线程（**slice-1 表没写这个参数，
  但线程闸门要求 agent 能读线程，属必要扩展**）。`limit` 默认 10、上限 10（TD D12）；不允许回退读。
- 读成功推进游标；`catchingUp` 的连接器在未读为 0 时转 `pushing`。
- `room_say`：闸门要求该 agent 房间层游标 == 房间最新；`thread_say`：该线程游标 == 线程最新。
  **只约束 agent（leader/niuma），boss 不受约束。** 闸门失败：
  `{code:'GATE_NOT_CAUGHT_UP', message, hint, scopeType, latestSeq, yourSeq, missing, retryable:false}`。
- 作者自己的消息自动推进作者游标（不投回作者；不占未读）。
- **会议房间（kind=meeting）禁止建线程**：`room_say/thread_say` 带 `threadRootId` 或 `thread_say` 指向会议房间的根，
  返回 `{code:'THREADS_NOT_ALLOWED', message, hint, roomId, roomKind:'meeting'}`。线程只存在于工作房间。
- 其他错误码：`UNKNOWN_ROOM` / `NOT_MEMBER` / `ROOM_CLOSED` / `BAD_THREAD_ROOT` / `BAD_ARG` / `BAD_MENTION` /
  `UNKNOWN_TOOL` / `INTERNAL` / `NOT_READY`。`message` 均为模型可读中文；hub 不加 `Error:` 前缀。

### 4.1 追平唤醒（订阅语义，task-28）

- 触发：订阅时未读 > 0（`manager.subscribe` 返回 `catchingUp`）。覆盖三条路径：ready 自动订阅 /
  `room_enter` / hub 侧加入成员（`room.add-member` 或 domain `member.added`）。断线重连 ready 后如果仍是
  `catchingUp` 也会补一次唤醒。
- 形态：hub 直接发 `deliver` 帧（绕过 connector 的 pushing 闸门），`mode:'steer'`，文本固定骨架：

  ```
  【系统提示·追平】
  你在房间「<title>」（<roomId>）有 N 条未读（房间层最新 #L）。
  请先调用 room_read 把房间层读完（可多次，直到 hasMore=false）；追平之前 room_say 会被闸门拒绝。
  读完后请调用一次 room_say 回一句「已读完」（只回这一句，不要逐条回复），然后再处理新消息。
  ```

- 它不是房间消息：不占时间线 seq、不计未读、不推进水位、不发 notice；agent 读平后 connector 才转 `pushing`。
- 去抖：同一房间同一未读数 1s 内不重复唤醒（member.added / ready / room_enter 可能连续触发）。
- 审计：`connector.catchup-wake`（含 `unread/latest/source/mode`）、`.applied` / `.failed`；agent 上 `catchUpWakes`
  计数（`ag status` 可见）。smoke 用它断言「中途进房被唤醒」。
- 影响：动态建人路径不再需要私有 `kickCatchUp` 绕过（spike 侧可删）。

### result 形状（driver 要求 JSON object）

- `room_read`：`{ok:true, room:{id,kind,kindLabel,title,status}, scope:'room'|'thread', threadId, rootMessageId,
  messages:[{id,seq,threadRootId,threadId,author,authorId,text,ts,mentions,mentionsIds,mentionedMe}],
  nextAfterSeq, hasMore, latestSeq, yourSeq, hint}`。
- `room_say`：`{ok:true, message:{id,seq,threadRootId,threadId,ts,…}, room, hint}`。
- `thread_say`：`{ok:true, message, thread:{id,rootMessageId,followers,followerNames}, room, hint}`。
- `room_enter`：`{ok:true, room, self:{memberId,displayName,role}, state:'pushing'|'catchingUp', unread, hint}`。
- `room_leave`：`{ok:true, left:true}`。

### 信封（固定骨架）

```
[房间 <title> · <会议|工作>]
你是 <displayName>（<role>）

新消息 N 条（房间层第 a 至 b 条；房间最新 #L）：            ← 房间层批次
#<seq> · <HH:mm> · <author> · @你?                          ← 被 @ 时带「· @你」标记
<text>

（本批已到 20 条上限，另有 X 条积压；先回完再 room_read 继续读。）
回复用 room_say；发言前须读完房间层时间线。
本批没有 @ 你：不需要回就在 room_read 后结束本回合，不要为每条消息都发一条。   ← 无 @ 时追加

线程消息（根消息 msg1，即房间层 #1；线程内第 a 至 b 条；线程最新 #L）：  ← 线程批次
...
回复用 thread_say（rootMessageId="msg1"）；发言前须读完本线程。
```

窗口 1000ms、单批 20 条、一批只取一条时间线（房间层或某条线程），积压条数随批提示。

## 5. CLI 协议（boss 命令行 ↔ hub）

CLI 与 hub 共用同一个 unix socket，短连接；帧：

```
CLI → hub: {"type":"cli","id":1,"token":"<$AG_HOME/token>","cmd":"say","params":{...}}
hub → CLI: {"type":"cli_result","id":1,"ok":true,"result":{...}}
           {"type":"cli_result","id":1,"ok":false,"error":{"code","message","hint","retryable"}}
```

命令面：`ping / status / agent.add / agent.list / agent.get / agent.token / agent.setPid / agent.setWeb /
agent.remove / room.create / room.list / room.get / room.log / room.close / room.add-member / say / events.list`。
CLI 只读 `$AG_HOME/token`（mode 600）做本地鉴权。

- `agent.token {ref}`（task-28）：返回该 agent **自己的** token，只给本机运维入口用（`ag agent start`）。
  以前 `ag agent start` 把 hub CLI token 当 agent token，driver hello 必然 `UNAUTHORIZED`；已修。
- `agent.remove {ref, killHost}`（task-28）：内存注册表 + SQLite `agents` 行一起删（公开 `store.deleteAgent`），
  默认 SIGTERM 掉 Host；这是「停止路径」，避免只删内存导致 hub 重启后幽灵 agent 复活。
- `room.add-member {roomId, ref}`（task-28）：中途把已注册 agent 加进现有房间；domain `member.added`
  会自动订阅，未读 > 0 时连带追平唤醒。

### web 模式（task-30，ADR-0006）

- CLI：`ag agent add --web [--web-port <n>] [--web-profile <name>]`，参数原样透传给
  `driver/launch.mjs --web/--web-port/--web-profile`；`ag agent start --web` 同样（driver 会复用
  `<agentDir>/agent.json` 里上次端口，旧浏览器 cookie 仍有效）。不带 `--web` 行为完全不变。
- 来源：`--web` 时 launcher 把 `{web:true, webUrl, webPort, webToken, …}` 合并进 `<agentDir>/ready.json`
  （0600）；CLI **只读 ready.json** 取 web 字段，不解析 launcher stdout。
- 落库：CLI 调 hub `agent.setWeb {ref, webUrl, webPort, webProfile, webPortSource}`，Agent 记录里持久化
  `web_enabled/web_url/web_port/web_profile/web_port_source`（`agents` 表，schema v2）——
  hub 重启后 `ag agents` 仍能看到 web 端口。`enabled:false`（或 `ag agent start` 不带 `--web`）会清掉旧 web 信息。
- 暴露面：`ag agent add` 成功时**打印一次完整 webUrl**（含 token，首访换 30 天 cookie）；
  `ag agents` 只显示端口 + 可用状态（`available = enabled && ready && connected`）；
  `ag agent show --name X` 默认 `<hidden>`，**加 `--with-token` 才显示 webUrl**。
  hub 序列化默认不含 webUrl；只有 `agent.get {withToken:true}`（CLI `ag agent show --with-token`）才返回。
- 防泄露：launcher 日志 `$AG_HOME/logs/<agentId>.real.log` 固定 **0600**；等 ready 的路径用管道边收边
  `redactSecrets()`（脱敏 `webToken`、`?token=…`、`sk-*`/`oc_sk_*`）再落盘。`--no-wait` 走继承 fd（文件仍 0600）。

CLI 侧额外的运维参数（不进 hub 协议）：

- `agent add ... --provider <id> --model <id>`：透传 launch，指定模型路由（不传用 DSH profile 默认）。
- `agent add ... --dsh-profile-patch <file>`（env `AG_DSH_PROFILE_PATCH`）：把 patch 层预置进独立 profile
  （用于给 dormant 的 provider 插件补配置，如 `llm-pi-ai`）；已存在不覆盖。
- `agent add --no-wait`：拉起 Host 后不等 ready（调试用）。
- `agent start --name <名字>`：用注册表里的 sessionId 重新拉 Host（恢复/重启用）。

constraints：

- 房间创建自动加一个 `boss` 成员（`$AG_BOSS_NAME`，默认 `boss`），boss 无 agentId、无 connector。
- `room.create` 的成员参数是已注册 agent 的名字；成员加进来后，**已 ready 的 agent 自动订阅该房间**（见 §6）。
- `room.log` 返回房间层消息数组，线程消息挂在根消息的 `thread` 字段下（线程内独立 seq）。
- `ag events` 是审计查询（slice-1 表没有，但 smoke 断言「A 在本步没有新 turn」需要机器可读证据）。
- `ag agent start --name <名字>` 用注册表里的 sessionId 重新拉 Host（恢复用；slice-1 表没有，属运维补充）。

## 6. slice-1 未写明、实现补的引导行为（记录在案）

1. **自动订阅 + 重启恢复订阅**：slice-1 只说 `room_enter/room_leave` 切换订阅，但 agent 首次 ready 时没有任何时机调
   `room_enter`，否则永远收不到消息。实现取：agent `ready` 后、或成员被加进房间后，若它还没有活跃订阅，hub 自动把它
   订阅到当前所在房间（`agent.subscribedRoomId` 可查）；`room_enter` 仍可显式切房间，`room_leave` 显式退出。
   **重启后**：`ready` 时若库里有持久化的订阅房间，hub 用**未确认通知（notices）**重建 connector pending，
   直接回到 `pushing` 把重启前没投出去的批次补投（这不是「新订阅」，不按未读 > 0 进 catchingUp）；
   没有持久化订阅才走普通自动订阅规则。
2. **`room_read` 支持线程参数**：`rootMessageId`/`threadId`。没有它 agent 无法「读平线程」再 `thread_say`。
3. **投递 mode 由 hub 判定**：空闲 `followup`、回合中 `steer`。slice-1 的 `deliver.mode` 没写谁决定。
4. **HTTP 端口不做**：slice-1 写「本地 unix socket + 可选 HTTP」，本期只做 socket（验收剧本不需要；Redis/SSE 属后续里程碑）。
5. **`status:'closing'` 只在域模型里保留**：`close()` 直接置 `closed`（slice-1 说「status=closed，广播关闭」）。
   域内 `setRoomStatus(roomId,'closing')` 可用来先拒写再关；CLI 目前只有 `room close`。
6. **通知队列（notices）落库**：每个「房间层 / 线程」消息落库时，为过滤内的 agent 成员（除作者）写一条 notice；
   投递成功或 agent 主动 `room_read` 时把这些 notice 标记为已确认，并同步推进水位。重启后 pending 由
   「未确认的 notice」重算，所以「已投递/已读」不会重复推，「没投出去」不会丢。
7. **CLI/审计的事件持久化**：`audit()` 除了内存 ring + `hub-events.jsonl`，还写 SQLite `events` 表（只追加）；
   重启后 `ag events` 从 events 表查，历史不丢。
8. **追平唤醒下沉到订阅语义（task-28）**：见 §4.1。原先「新成员中途进已有积压房间会卡死在 catchingUp」
   的 P0（动态建人验证发现）由 hub 统一修复，任何加成员路径都成立。
9. **agent 删除要落库（task-28）**：`store.deleteAgent` 是公开 API；只删内存会让 hub 重启时把幽灵 agent
   从库灌回来。CLI `ag agent rm` / hub `agent.remove` 走这条路径。

## 7. 文档冲突与取舍（重要）

### 7.1 线程规则（slice-1.1 已修正，原矛盾消解）

slice-1 初版有两处互相矛盾：规则说线程 followers = 根消息作者 + 根消息 mentions + 线内 mentions，但验收剧本
把线程根放在「@A 的那条会议房间消息」上，按规则 A 会被拉进 followers 从而被叫醒，与「只有 B 被叫醒」冲突。

slice-1.1 按设计原意（design §13「会议房间没有 thread」）修正为：

- **会议房间禁止建线程**：`threadRootId` 非空直接返回 `THREADS_NOT_ALLOWED`，不落线程、不落消息、不通知任何人。
- **线程只存在于工作房间**，followers 规则统一为：根消息作者 + 根消息 mentions（@ = 拉进这条线）+ 线内 mentions；
  通知 = followers 除作者。工作房间里根消息的 @ 会让人进线程，这是 TD 的原始语义，现在不再需要任何房间类型分支。
- 验收剧本（docs/slice-1.md 已更新）因此改为：会议房间只验房间层对话 + 「会议房间开线程被拒」；
  线程步骤搬到一个新的工作房间（A/B 加入），根是工作房间的房间层消息，验证「线程只叫醒 B、A 无新回合」。

### 7.2 帧的「返回怎么携带」

`docs/slice-1.md` 协议表只写「hello → `{ok}`」「tool_call → 由 hub 回 `tool_result`」，没定返回帧的名字/形状。
实现（与 `driver/README.md` 一致）定死为 `hello_result` / `ready_result` / `tool_result` / `deliver_result`。
**方法名和载荷与文档表格一致，没有偏差**；`driver/` 自测 85/85 与 hub 交叉验证 13/13 都按这套帧通过。

### 7.3 其他小口径

- `docs/slice-1.md` 第 1 步说「本地 unix socket + 可选 HTTP」→ HTTP 本期不做（见 §6.4）。
- `docs/td-runtime.md` 的 `core/` 目录与 `hub/` 里的房间域是两条并行的最小实现（slice-1 为竖切把房间域直接放 `hub/`），
  `hub/room-domain.js` 的对外语义按 TD 对齐（两条时间线、闸门、未读现算、作者自动已读、只约束 agent），
  但对象字段按 slice-1 任务描述（消息是 `text` 而不是 `blocks`）。
- `Message` 只存纯文本 + mentions，没有 TD 的 blocks/reference/focusNodeId（slice-1 非目标）。

### 7.4 持久化：SQLite（node:sqlite，WAL）—— ADR-0005

文件：`$AG_HOME/hub.db`（mode 600，WAL，`synchronous=FULL`）。启动时 `PRAGMA journal_mode=WAL` 建表/校验
`schema_version`，然后从库恢复。所有写路径走事务（`BEGIN IMMEDIATE` / `COMMIT` / `ROLLBACK`），
一条消息的「消息 + 线程/followers + 通知 + 作者水位」在同一个事务里提交。

| 表 | 内容 | 说明 |
|---|---|---|
| `rooms` | id / requirement_id / kind / title / status / created_at / closed_at | 房间 |
| `members` | id / room_id / role / display_name / agent_id / joined_at | 成员（含 boss 成员） |
| `messages` | id / room_id / seq / thread_root_id / thread_id / author_id / text / mentions(JSON) / ts | 两条时间线，seq 唯一索引 |
| `threads` | id / room_id / root_message_id(unique) / created_at / last_activity_at | 线程 |
| `thread_followers` | thread_id / member_id / added_at | followers |
| `cursors` | scope_key / member_id / last_seq | 水位（房间层 + 每条线程各自一行） |
| `agents` | agent_id / name / role / token / agent_dir / home_dir / session_id / status / subscribed_room_id / **web_enabled / web_url / web_port / web_profile / web_port_source** / created_at / updated_at | agent 注册 + web 模式信息（其中 web_url 含 token，只落库不默认返回） |
| `notices` | room_id / thread_id / scope_key / message_id / member_id / seq / kind / ts / delivered_at | 通知队列；重启重算 pending 的依据 |
| `events` | ts / type / agent_id / room_id / data(JSON) | 只追加，审计 |
| `meta` | schema_version 等 | 迁移用 |

schema 版本：`meta.schema_version` 当前为 **2**。v1 → v2 迁移（task-30）在 `openStore` 里自动做：
`CREATE TABLE IF NOT EXISTS` 不会改已有表，所以启动时按 `PRAGMA table_info(agents)` 补齐缺失的
`web_enabled/web_url/web_port/web_profile/web_port_source` 列；旧库里的 agent 默认为无 web。

`agents` 支持公开删除（`store.deleteAgent(agentId)`，task-28）：删除是内存 + DB 同一操作，
否则重启后幽灵 agent 会从库里复活（`hub/test/restart.test.js` 有回归测试）。

**不落库**（重启重算）：connector 的窗口计时、在途批次 id 与租约、渲染后的信封文本；以及 agent 的运行时字段
（connection / pid / turn 计数 / deliveries）。重启后：

1. 库里读回 rooms/members/messages/threads/followers/cursors/agents → 灌回内存房间域（`RoomDomain.hydrate`，
   计数器也按 max id 恢复，seq 从库里的最新继续）；
2. 按成员重建 connector；
3. driver 重连 `ready` 时，若库里有 `subscribed_room_id`，用未确认 notices 重建 pending 并置 `pushing` 续投；
4. `ag status` 的 `database` 字段暴露 `{file, journalMode, rooms, members, messages, agents, events, undeliveredNotices}`，
   smoke 用它断言重启前后一致。

崩溃安全：SIGKILL 后重启不丢已提交消息（smoke 有专门步骤：kill -9 hub → 重启 → 日志/消息/线程/水位/agent 注册
全部一致 → 继续投递）。`node:sqlite` 是实验 API（Node 24 会打 ExperimentalWarning，CLI 起 hub 时用
`--disable-warning=ExperimentalWarning` 静音），升级 Node 前要回归一次。

### 7.5 Node 解析（默认 PATH 是 v20，没有 node:sqlite）

- `scripts/lib/node.sh` 的 `ag_resolve_node`：`AG_NODE_BIN` → `DSH_NODE_EXECUTABLE` → PATH `node` →
  fnm `v22+` 安装目录（倒序）→ Homebrew/系统路径，**第一个能 `require('node:sqlite')` 的胜出**；
  都没有就打印明确错误并 exit 2。
- `scripts/slice1-smoke.sh` / `scripts/test-hub.sh` 都用它解析 Node 再跑（所以 PATH 是 v20 也能跑全量）。
- `cli/ag.mjs` 的 `ag up` 自己也会解析：即使 CLI 跑在 v20 上，spawn hub 时也会换到支持 `node:sqlite` 的 Node；
  找不到就报 `NO_SQLITE_NODE` 并给修复命令。

## 8. 已知限制 / 未做

- 房间持久化了，但**多房间/一人多房**仍未做（slice-1.1 仍是单房间、单活跃订阅）；房间/线程/消息只追加，没有删除/归档。
- 没有 HTTP/SSE、没有多用户鉴权（本地 socket + 本地 token）；没有附件/画布/审批流。
- 背压/吞吐未压测；单 agent 串行投递，批量上限 20；SQLite 是同步 API，写路径都是同步事务（本地单机够用）。
- connector 的在途租约不落库：如果 hub 在「driver 已收 deliver 但还没回执」之间崩溃，重启后会按未确认 notice 重投一次
  （at-least-once，agent 可能看到重复批次；信封带最新 seq，模型可以自己核对）。
- 真机 Host 崩溃恢复由 driver 的 `--session-id` resume 路径负责（driver 侧已验证），slice-1.1 smoke 覆盖的是
  **hub 崩溃**（SIGKILL → 重启 → 数据/水位/订阅恢复 → 继续投递），不覆盖 Host 进程崩溃。

---

## 9. 验收结果（2026-11-24 实测，slice-1.1 + task-28）

| 命令 | 结果 | 说明 |
|---|---|---|
| `bash scripts/test-hub.sh` | **37/37 PASS**（Node v24.14.0） | 房间域 12 + connector 13 + store 3 + 服务端 3 + 重启/SIGKILL/幽灵 agent 3 + CLI 3（agent start token / web 单元 / web 集成） |
| `node --test hub/`（默认 PATH 的 Node v20） | **exit 0**（27 pass / 11 skip） | v20 没有 `node:sqlite`：持久化/CLI 集成相关显式 SKIP 并提示用 `scripts/test-hub.sh`；纯逻辑 + 纯 helper 测试全跑 |
| `bash scripts/slice1-smoke.sh --stub` | **58/58 PASS** | 假 agent 跑完整剧本（会议禁线程 + 工作房间线程 + 中途进积压房间被追平唤醒 + kill -9 hub → 重启续投） |
| `bash scripts/slice1-smoke.sh`（真实） | **58/58 PASS** | 真 hub + 两个真 `dsh --profile ag` Host（各自独立 DSH_HOME），模型走 `opencode-go / deepseek-v4.1-flash` |

真实竖切的证据（临时 AG_HOME 的 `hub.db` 直接 dump，跑完已清理）：

```
rooms:    r1 meeting "Slice1 验收例会" open；r2 work "Slice1 工作房间" open
messages: r1 #1 boss '@A 用一句话介绍你自己' → #2 A 真实回复
          r2 #1 boss '@B 用一句话介绍你自己' → #2 B 真实回复
          r2 线程 th1（root=msg3） #1 boss '@B 你也说一句' → #2 B 真实回复
          r2 #3 boss '@A 重启后再回一句' → #4 A 真实回复（SIGKILL 重启之后）
threads:  th1 root=msg3 followers='boss,B'（不含 A）
cursors:  8 行（room:r1 m1..m3、room:r2 m4..m6、thread:th1 m4/m6）→ 水位持久化
agents:   a_A leader / a_B niuma，sessionId 在库、subscribed_room_id=r2
notices:  10 条（跑完后 1 条未确认 = B 对 A 重启后回复的通知还没投，属 at-least-once 预期）
events:   141 条（只追加审计）
journal_mode = wal
```

重启步骤的关键断言（两种模式都跑）：

- kill -9 hub → `ag up` 重启（新 pid）；数据库统计 rooms/members/messages/agents 重启前后一致；
- 会议房间 / 工作房间的 `room.log`（消息、seq、线程、followers）重启前后**逐字节一致**；
- 两个 agent 自动重连并 ready（driver 重连 → hello/ready → 订阅恢复），agentId/sessionId/role 一致，
  `watermark`/`unread` 一致；
- 重启后继续投递： boss 再发言，seq 续上（3 → 4），A 被叫醒并真实回复；
- `~/.dsh` 快照 hash 前后一致（43 文件），没有新建 `profiles/ag`，profiles 里无 driver bundle。

**task-30 web 模式的验证证据（本机真 dsh web + 真 Host，CLI 全链路手工验收）：**

```
$ ag agent add --role leader --name W --web --json
  {"ok":true, "agent":{..., "pid":43106, "ready":true,
     "web":{"url":"http://127.0.0.1:62460/?token=…","port":62460,"enabled":true,"available":true}},
   "web":{...}}
# ready.json 0600；CLI 日志 $AG_HOME/logs/a_W.real.log 0600，内容为 "webToken":"<redacted>"

# 真 dsh web 可达：token URL → 303 + Set-Cookie；带 cookie 访问 host:port → 200，41KB HTML（真 dsh web UI 壳）
$ curl -i "http://127.0.0.1:62460/?token=…"   # 303, set-cookie
$ curl -b cookie http://127.0.0.1:62460/      # 200, <html> 41KB

$ ag agents                 # web 列：`:62460`（不显示 token）
$ ag agent show --name W    # web: port=62460 available=true；webUrl: <hidden>（含 token，加 --with-token 才显示）
$ ag agent show --name W --with-token   # webUrl: http://127.0.0.1:62460/?token=…

# 端口复用：kill Host 后 `ag agent start --name W --web` → 仍 127.0.0.1:62460；旧 cookie 直接 200
```

**task-28 三项修复的验证证据（真实 smoke，临时 AG_HOME 的 `hub.db` 直接 dump）：**

```
# 1) 追平唤醒下沉到订阅语义：B 中途加入已有 2 条积压的会议房间 r3
{"type":"connector.catchup-wake","agentId":"a_B",
 "data":{"roomId":"r3","unread":2,"latest":2,"source":"auto-subscribe","mode":"steer","inputId":"wake_8"}}
{"type":"connector.catchup-wake.applied","agentId":"a_B","data":{"applied":"steer","inputId":"wake_8"}}
r3 消息（B 进房后）：
  msg7  #1 boss  "积压消息 1（B 还没进房）"
  msg8  #2 boss  "积压消息 2（B 还没进房）"
  msg9  #3 B     "已读完"                       ← 真模型读完后的回话（stub 也回 "已读完（catch-up ack）"）
  msg10 #4 boss  "新成员已进房，继续"            ← 唤醒后 A/B 都继续收到投递
smoke 断言：B unread=0、connector=pushing、watermark=latest、之后 A/B 均收到 deliver.sent
# 2) deleteAgent：hub/test/restart.test.js「删除 agent 后重启不复活」+ hub/test/store.test.js 覆盖
# 3) ag agent start token：hub/test/cli.test.js 真起 stub Host，杀掉后 `ag agent start` 用
#    agent 自己的 token 重新 hello → ready（修复前 driver hello UNAUTHORIZED、20s 超时）
```

环境注意事项：

- **本机 `DEEPSEEK_API_KEY` 余额不足（402 QUOTA）**，`deepseek-official` 路由的真实回合会立刻
  `turn.finished(reason=error)`；真实竖切改用本机可用的 `opencode-go` 路由（用户 web profile 同一路由，
  凭据 `~/.dsh/.credentials.yaml` 里的 `OPENCODE_GO_API_KEY` 只读使用），见 §1。
- 首次 `ag agent add` 的 ready 约 3–5s（含 profile 初始化 + 插件安装）；smoke 的模型回合等待上限 240s。
- 真实模型措辞有随机性；smoke 断言只看 seq/归属/threadRootId/turn 数/投递 scope/水位/DB 统计，不依赖措辞。

## 10. 复跑

```bash
# 1) hub 单测（自动解析支持 node:sqlite 的 Node；默认 PATH 是 v20 也能跑）
bash scripts/test-hub.sh

# 2) 假 agent 竖切（无 dsh / 无模型凭据也能跑；含 SIGKILL 重启续投）
bash scripts/slice1-smoke.sh --stub --keep

# 3) 真实竖切（需要 dsh + 模型凭据；默认 opencode-go，可用 SLICE1_PROVIDER/SLICE1_MODEL 覆盖）
bash scripts/slice1-smoke.sh --keep
# 失败时会打印 agents/events/房间日志/各 Host 日志尾巴；--keep 保留临时 AG_HOME 便于查（hub.db 也在里面）

# 4) web 模式手工验收（真 dsh web；不需要模型回合）
ag up                                              # 起 hub（真实模式 smoke 也会起）
ag agent add --role leader --name W --web --json   # 输出里打印一次 webUrl
ag agents                                            # web 列显示端口
ag agent show --name W --with-token                  # 才显示含 token 的 webUrl

# 5) 想直接看库：任意 node:sqlite 可用的 node 都行
#    node -e 'const {DatabaseSync}=require("node:sqlite");const db=new DatabaseSync(process.argv[1]);...' <AG_HOME>/hub.db
```

> `node --test hub/` 直接用默认 PATH 的 v20 也能跑（持久化相关测试会 SKIP 并提示），
> 但要跑全量持久化/重启测试仍需 v24：`bash scripts/test-hub.sh`。
