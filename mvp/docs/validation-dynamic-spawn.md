# 验证：leader 动态创建 niuma 的生命周期（task-23）

> **结论一句话**：**能不能扛住——能，但有一个必须先补的产品级缺口**。在 `hub/`、`driver/` 不动一行的前提下，
> leader 在自己的 Host 里通过插件工具 `worker_spawn` 让 hub 拉起一个新 niuma Host、ready 后进房间、能收消息能回话，
> 失败时清理干净（无孤儿进程、无半成品目录、无注册表/DB 残留），hub 重启后活的 Host 自己重连、死了的按
> `sessionId` resume（真模型验证到崩溃前教的暗号还能答出来），权限与数量上限都是结构化错误。
> **缺口**：新 niuma 进「已有积压」的房间时会卡在 connector 的 `catchingUp`（slice-1 既有语义：追平前不投递，
> 但没人叫醒新 agent 去 `room_read`）。本 spike 在动态创建路径上加了一次 catch-up 唤醒绕过去，并把这条
> 「生产应下沉到订阅语义」的建议写在第 4 节。
>
> 可复跑：`bash spike/dynamic-spawn/run.sh --stub`（73/73，不需要模型）与
> `bash spike/dynamic-spawn/run.sh --real`（87/87，真模型 + 真 Host + 真崩溃恢复，约 5–7 分钟）。
> 本文所有 `[check]` 原始行来自这两次运行：
>
> - stub：`spike/dynamic-spawn/logs/2026-11-24T02-32-25-509Z-stub/`（`RESULT: PASS (73/73)`）
> - real：`spike/dynamic-spawn/logs/2026-11-24T02-33-06-139Z-real/`（`RESULT: PASS (87/87)`，模型路由
>   `opencode-go / deepseek-v4.1-flash`，Node v24.14.0，DSH 0.2.2-rc.5）

被测形态：**`hub/` 增量 hub（继承 `Hub`，不改任何现有文件） + 现有 `driver/launch.mjs` 拉起的真 DSH Host +
新增的 Host-only DSH bundle `ag-dynamic-spawn`（leader 侧注册 `worker_spawn` 等工具）**。
不是设计推演，每一步都真起了进程/真连了 socket/真调了模型。

---

## 0. 三栏判定速览

| 栏 | 结论 |
|---|---|
| **能** | ① **插件内触发链路通**：leader Host 里 `ag-driver-host` 与 `ag-dynamic-spawn` 两个 bundle 共存于同一进程，真模型调 `worker_spawn` → hub 注册 agent → 拉起新 Host（独立 DSH_HOME/profile）→ ready → 自动进 leader 当前房间（真模型场景 spawn 4.6s，含 2.0s catch-up）。② **命名/隔离不撞**：4 个 Host 并存（leader 之外 3 个 niuma），`agentDir`/`DSH_HOME`/sessionId 两两不同、每个目录恰好 1 个 Host 进程、共用同一个 hub socket。③ **失败清理干净**：dsh 不可用 / spike bundle 装失败 / DSH_HOME 无法物化 / hub socket 不通导致 ready 超时，四类拉起失败都返回结构化错误，并做到「杀 Host + 杀 launcher + 删目录 + 移出 hub 注册表 + 删 SQLite 行」，名字可复用；重名 `AGENT_EXISTS`、并发同名只有一个赢。④ **hub 重启能接回**：活着的 niuma Host 自己重连（同 pid，154ms，不重复拉起）；被杀掉的 Host 由 hub 按记录的 `sessionId` resume（同 sessionId、`resumed=true`，1.8s）；hub 被 SIGKILL 也能恢复；真模型场景 hub+niuma 同时崩溃后暗号仍答对。⑤ **权限与上限**：`worker_spawn` 只有 leader 能用（插件层不注册 + hub 层 `FORBIDDEN_ROLE` 双层），伪造 token `UNAUTHORIZED`、未知 agent `UNKNOWN_AGENT`；数量上限按 leader 3 / 全局 5，超限 `WORKER_LIMIT` 带 scope/limit/current。 |
| **不能** | ① **不改 hub 就不能根治「新成员进已有积压房间」**：connector 在订阅时未读 > 0 进 `catchingUp` 且不投递，自动订阅没有任何「叫醒 agent 去 room_read」的时机，动态创建的 niuma 加入活跃房间会永远收不到消息（real 模式第一版实测卡死）。本 spike 只能在动态创建路径发一次 catch-up 提示绕开；**这是产品/订阅语义该修的地方**。② **hub/store.mjs 没有公开的 deleteAgent**：失败清理要彻底删 SQLite 行只能调私有 `store._stmt('DELETE FROM agents …')`；spike 这么做了、也验证有效，但生产不能依赖私有 API。③ **拉起不是原子事务**：注册 agent → 拉 Host → 加房间 → catch-up 是补偿式多步；hub 在「spawn 中途」被 SIGKILL 的清理/接管路径只写了代码（`recoverAll` 的 `spawning` 分支），**未做崩溃注入验证**。④ **模型 key/路由错在拉起阶段发现不了**：DSH 的 Host 启动与建 agent 不校验模型（实测注入 `no-such-provider-route` 仍 ready），错误要等第一个回合才暴露为 `turn.finished(reason=error)`；需要平台侧额外健康检查。⑤ **数量上限只是单 hub 进程内的 sidecar 计数**（`workers.json`），多 hub / 多机不共享。 |
| **未验证** | ① hub **在 spawn 中途**被 SIGKILL 的清理/接管；② 同机多 hub / socket 路径真正被占用时的冲突（niuma 不新监听 socket，覆盖的是 hub socket 不通）；③ niuma 侧的越权威胁模型（Host 权限为 `danger-full-access` 时，模型能否读 env 里的 agent token 伪造 admin 请求）；④ 大量并发 spawn、长时间运行的资源占用/启动时间分布；⑤ Windows；⑥ 运维侧 `ag agent start` 恢复路径——实测有 bug（见 §4.3），本任务未修；⑦ hub 在 spawn 中途 `spawn-worker-launch` 子进程变孤儿的行为。 |

---

## 1. 被测形态：只做增量，不改 hub/、driver/ 现有文件

```
hub/                不改：复用 Hub 类 + 房间域 + connector + SQLite 持久化 + 既有帧协议
driver/launch.mjs   不改：niuma Host 仍由它准备独立 DSH_HOME/profile、spawn、等 ready
driver/plugin/      不改：ag-driver-host 继续管「一个 agent 的 driver 连接」
```

`spike/dynamic-spawn/` 里的增量（全部是本任务新文件）：

| 文件 | 作用 |
|---|---|
| `hub-dynamic.mjs` | hub 进程入口：`new DynamicHub(...)`，启动后按 `workers.json` 恢复动态 niuma |
| `lib/dynamic-hub.mjs` | `DynamicHub extends Hub`：只加 3 处 —— ① `_onFrame` 拦截 `admin_request`（agent token 鉴权的管理通道）；② `_onToolCall` 里路由 `worker_*` 工具（stub driver 也走普通工具面）；③ `_cliCommand` 加 `worker.spawn/list/stop/recover/state/kick` 与 `debug.dbAgents`。另有 `kickCatchUp()` 见 §4.1 |
| `lib/spawn-manager.mjs` | `spawnWorker / stopWorker / recoverAll` + 每 leader/全局上限 + 失败补偿清理 + `workers.json` sidecar 状态 |
| `lib/worker-launch.mjs` | 拉起一个 Host 的 launcher：预置 profile patch → `ensureProfile()`（装 `ag-driver-host`）→ 再把 `ag-dynamic-spawn` 装进同一 profile → `launch()` 等 ready |
| `plugin/` | Host-only DSH bundle `ag-dynamic-spawn`：**leader 才注册** `worker_spawn` / `worker_list` / `worker_stop`；走自己的 admin 连接（不抢 driver 连接） |
| `stub/stub-agent.mjs`、`test/plugin-fake-host.mjs` | 不依赖模型的确定性触发方（同 driver 协议 / 假 Host ctx 直接跑插件 execute） |
| `run.mjs`、`run.sh` | 验收脚本：`--stub` / `--real` / `--keep`；日志落 `logs/<timestamp>/` |
| `README.md` | 目录说明 + 手工玩法 |

**为什么另开 admin 通道而不是复用 driver 的 `tool_call`**：`ag-driver-host` 的 socket 连接是「单 agent」的
（`hello` 会顶掉同 agent 旧连接），第二个 bundle 如果自己 hello 会把 driver 挤掉。所以新 bundle 连同一个 hub
socket 但用自己的帧：`admin_request/admin_result`，带 `agentId + token` 鉴权；hub 侧按注册表里的 role 做硬闸门。
「插件 A 把插件 B 挤掉」这类冲突因此被结构性避免。

运行环境（两次最终跑）：DSH `0.2.2-rc.5`（`~/.local/bin/dsh`）、Node `v24.14.0`（`node:sqlite`）、macOS；
每个 agent 的 `DSH_HOME` = `<AG_HOME>/agents/<agentId>/dsh-home`，profile 名固定 `ag` 但在各自 DSH_HOME 下；
`AG_HOME` 是 `/tmp/ag-dyn-*` 临时目录，跑完即删（`--keep` 保留）。全程只读 `~/.dsh/.credentials.yaml` 拿
模型 key，前后 sha256 对照一致（Z7）。

> 版本说明：hub 核心文件（`hub/server.mjs`、`store.mjs`、`connector.js`、`room-domain.js`）最后修改时间
> 09:48–09:51，早于本轮验收（10:17 起）；`hub/package.json`、`hub/dev-stub-driver.mjs`、`cli/ag.mjs` 在
> 10:01–10:05 被并行任务改过（与本链路无关）。`driver/` 自 11-23 未变。

---

## 2. 五个问题的结论

### 2.1 插件内触发：`worker_spawn` → hub 拉起新 Host，且不和当前 Host 的插件实例冲突

**能。** 三条路径都验了：

1. **真模型路径**（real）：真 leader Host 起来后，插件日志显示 `tool/registered: worker_spawn`，
   同一个 Host 里 `ag-driver-host` 的 `hub/ready-ok` 与 `ag-dynamic-spawn` 的 `admin/connected` 同时存在；
   给 leader 发一句「调用 worker_spawn，name=real-n1」，**真模型确实调用了工具**，hub 拉起 niuma Host 并在
   leader 的房间里出现：
   ```console
   [check] PASS R1b leader 的 Host 里 ag-dynamic-spawn 工具已注册 :: ["worker_spawn","worker_list","worker_stop"]
   [check] PASS R1c leader 的 Host 里两个插件都在同一进程激活 :: {"driverReady":true,"admin":true}
   [check] PASS R2 真实模型在 leader 的 Host 里调用 worker_spawn，hub 拉起 niuma 且 ready
       :: {"agentId":"a_real_n1","pid":15499,"sessionId":"ag-a_real_n1-mwu2zkgo-63efa8","spawnMs":4610}
   [check] PASS R3 leader 在房间里汇报了工具调用结果（模型层行为）
       :: worker_spawn 调用成功：agentId=a_real_n1，name=real-n1，status=running/ready，已加入房间 r6（roomMemberAdded=true）。
   [check] PASS R4 niuma 进了 leader 当前房间 :: ["boss","leader-real","real-n1"]
   [check] PASS R5 真 niuma 的 Host 里两个插件共存、driver 已 ready
       :: {"bundles":["@deepseek-ai/dsh-base","ag-driver-host","ag-dynamic-spawn"]}
   ```
2. **协议路径**（stub）：假 driver 按真实协议发 `tool_call`（tool=`worker_spawn`），hub 完成同样的拉起：
   ```console
   [check] PASS B1 stub driver 的 tool_call(worker_spawn) 被 hub 接受并完成 :: {"ok":true,"ms":2329}
   [check] PASS B2 拉起的 niuma 已 ready 且加入房间 :: agentId=a_stub_n1 pid=13200 ...
   [check] PASS B3 worker_list 能看到刚建的 niuma 与上限 :: {"count":1,"limits":{"perLeader":3,"total":5,...}}
   ```
3. **插件单测路径**（fake host ctx）：不启动 DSH，直接 `apply()` 插件并执行工具，验证注册与 admin 通道：
   ```console
   [check] PASS A1 插件注册了 3 个 worker_* 工具（leader 角色） :: ["worker_spawn","worker_list","worker_stop"]
   [check] PASS A2 插件 execute(worker_spawn) 返回 ok=true（hub 已拉起真 Host） :: {"agentId":"a_plugin_n1","spawnMs":2341}
   [check] PASS A3 新 Host 已 ready 并且进了房间 :: agentId=a_plugin_n1 pid=13119 ... roomId=r1
   [check] PASS A4 新 Host 的 profile 里两个 bundle 共存 :: ["@deepseek-ai/dsh-base","ag-driver-host","ag-dynamic-spawn"]
   [check] PASS A5 两个插件实例在同一 Host 进程里都激活 :: {"driverReady":true,"adminConnected":true}
   [check] PASS A6 niuma 的插件实例不注册 worker_* 工具（role=niuma 时 tools/skipped）
   ```

**冲突面**：两个 bundle 在同一个 profile、同一个 Host 进程里各自持资源（driver 持连接/回合，dynamic-spawn
持第二条 admin 连接 + 工具），互不干扰；`worker-launch.mjs` 装第二个 bundle 是幂等的
（profile `dsh.profile.bundles` 里已存在就跳过）。

### 2.2 命名与隔离：目录 / DSH_HOME / profile / socket 怎么生成才不撞；已有两个 Host 时再起第三个

**能。** 生成规则：

| 对象 | 规则 | 防撞点 |
|---|---|---|
| agentId | `a_<sanitized(name)>`，重复则加 `_2`（复用 `hub.cliAgentAdd` 既有逻辑） | hub 统一分配，内存 + SQLite 双查 |
| agentDir | `$AG_HOME/agents/<agentId>/`（`hub.cliAgentAdd` 创建） | agentId 唯一 → 目录唯一 |
| DSH_HOME | `<agentDir>/dsh-home/`（`driver/launch.mjs` 的 `normalizeOptions`） | 每 agent 独立 DSH_HOME，会话存储也隔离 |
| profile | 名固定 `ag`，路径 `$DSH_HOME/profiles/ag/` | 同名 profile 在不同 DSH_HOME 下互不影响 |
| socket | 只有 **hub 一个** unix socket；agent 不各自监听（driver 是「连出去」） | 不存在 niuma 之间抢 socket |
| sessionId | driver 插件 `ctx.agents.create()` 生成（`ag-<agentId>-<ts>-<rand>`） | 每 agent 独立会话 |

同一 hub 上先有 2 个 niuma Host，再起第 3、第 4 个的实测（stub 最终跑，4 个 Host 同机并存）：

```console
[check] PASS C1 3 个 niuma Host 全部活着（leader stub 不算 Host）
    :: [{"name":"stub-n1","pid":13200,"alive":true},{"name":"stub-n2","pid":13258,"alive":true},
        {"name":"stub-n3","pid":13317,"alive":true},{"name":"plugin-n1","pid":13119,"alive":true}]
[check] PASS C2 agentDir / DSH_HOME 两两不同
    :: [{agents/a_stub_n1, agents/a_stub_n1/dsh-home}, … 四个都不同]
[check] PASS C3 每个 agent 目录只有一个 Host 进程（没有重复拉起）
    :: [{"name":"stub-n1","hostCount":1}, … 四个都是 1]
[check] PASS C4 sessionId 两两不同（会话不串）
    :: ["ag-a_stub_n1-mwu2xhkr-cf19a9","ag-a_stub_n2-mwu2xjnd-44b11c","ag-a_stub_n3-mwu2xlgj-ab0b57","ag-a_plugin_n1-mwu2xeqx-95aff2"]
[check] PASS C5 所有 agent 共用同一个 hub socket（agent 不各自监听 socket）
    :: /var/folders/…/T/ag-dyn-YZHxq7/hub.sock
[check] PASS C6 leader 的 3 个 niuma 都在同一房间成员里 :: ["boss","leader-stub","stub-n1","stub-n2","stub-n3"]
```

同名/并发冲突也是结构化拒绝：

```console
[check] PASS E-duplicate 重复 spawn 同一个名字 → AGENT_EXISTS
    :: {"code":"AGENT_EXISTS","message":"已经有叫「stub-n1」的 agent：a_stub_n1"}
[check] PASS E-race 并发同名只剩一个成功，另一个被结构化拒绝
    :: [{"ok":true,"code":null},{"ok":false,"code":"SPAWN_IN_PROGRESS"}]
```

### 2.3 失败清理：拉起到一半失败，会不会留半个 agent / 孤儿进程；重复 spawn 是否拒绝

**不会留：四类拉起失败路径全部做到「进程死、目录删、注册表删、SQLite 行删」，名字可复用。**

注入的失败（`worker.spawn { inject: … }` 只用于验证，正常调用不会带）：

| 注入 | 真实失败原因 | 结果 | 清理结果 |
|---|---|---|---|
| `bad-binary` | `dsh` 不可执行（`/usr/bin/false`）→ profile 初始化失败 | `LAUNCH_FAILED`，44ms | dir/registry/sqlite 全删，无 Host |
| `bad-bundle` | spike bundle 目录不存在 | `BAD_BUNDLE_DIR`，666ms | 同上 |
| `bad-dsh-home` | DSH_HOME 路径不可物化（`/dev/null/...` → `ENOTDIR`） | `ENOTDIR`，54ms | 同上 |
| `bad-hub-socket` | Host 能起但连不上 hub → ready 超时（8s） | `LAUNCH_FAILED`，9.17s | Host 被 launcher 停掉（`hostKilled:"not-running"` = 已死），目录/注册表/DB 全删 |

原始 check 行（stub 最终跑）：

```console
[check] PASS E-bad-binary 清理干净（进程死 / 目录删 / 注册表删 / DB 行删）
    :: {"cleanup":{"dirRemoved":true,"registryRemoved":true,"dbRowRemoved":true,"archived":"…/failed-a_bad_bin.json"},
        "dirExists":false,"registryGone":true,"dbRow":null}
[check] PASS E-bad-hub-socket 清理干净（…）
    :: {"cleanup":{"hostPid":13644,"hostKilled":"not-running","dirRemoved":true,
        "registryRemoved":true,"dbRowRemoved":true},"dirExists":false,"registryGone":true,"dbRow":null}
[check] PASS E-reuse 失败后同名可以重新创建（注册表/DB 没残留占名） :: {"ok":true}
```

- 每个失败路径的现场（launcher 事件、host.log 尾巴、插件日志尾巴）都在删除目录之前归档到
  `<AG_HOME>/dynamic-spawn/launcher-logs/failed-<agentId>.json`，验收时再抄进
  `artifacts/spike-home/launcher-failed-*.json`，方便事后看「为什么失败」。
- **模型 key / 路由错不在拉起阶段失败**（E2，见 §4.4）：注入 `no-such-provider-route` 仍会 ready，
  第一回合以 `turn.finished(reason=error)` 收尾，之后可被 `worker.stop` 干净清理。
- **锁定/上限被拒的 spawn 完全不产生副作用**：数量上限在注册 agent 之前检查，超限时连 agentDir 都不建。

### 2.4 hub 重启后的恢复：动态创建的 niuma 能不能按记录接回来（sessionId resume + Host 重启）

**能，分三种情况，各有实测：**

1. **hub 优雅重启、Host 都活着** → Host 的 driver 插件自己重连，恢复模块**不重复拉起**：

   ```console
   [check] PASS G1 hub 优雅重启后，动态 niuma 全部自己重连（同 pid、不重复拉起）
       :: {"before":4,"after":4,"samePid":4,"tookMs":154}
   [check] PASS G2 重启恢复没有产生第二个 Host（每个 agent 目录仍只有 1 个进程）
   [check] PASS G3 房间与成员从 SQLite 恢复（niuma 还在房间里） :: ["boss","leader-stub","stub-n1","stub-n2","stub-n3"]
   ```
2. **Host 被杀 + hub 重启** → `recoverAll()` 读 `workers.json`，发现 Host pid 已死，用 SQLite 里的
   `sessionId` 重新拉起，`resumed=true`，sessionId 不变：

   ```console
   [check] PASS G4 被杀掉的 niuma Host 在 hub 重启后按 sessionId 恢复
       :: {"victimDead":true,"victimSession":"ag-a_stub_n2-mwu2xjnd-44b11c",
           "resumed":{"pid":14010,"resumed":true,"sessionId":"ag-a_stub_n2-mwu2xjnd-44b11c"}}
   [check] PASS G5 resume 的 sessionId 与记录一致（不是新建会话）
   [check] PASS G6 恢复后每个 agent 目录仍只有一个 Host 进程 :: {"hosts":[14010]}
   ```
3. **hub 被 SIGKILL（崩溃）** → 重启后活着的 Host 全部重连（同 pid）：

   ```console
   [check] PASS G7 hub 被 SIGKILL 后重启：活着的 Host 重新连上（同 pid） :: {"before":4,"reconnected":4}
   ```

4. **真模型端的「上下文真的没丢」**（real，最硬的证据）：hub 与 niuma Host 同时 SIGKILL → 重启 hub →
   `recoverAll` 按记录 resume → 问崩溃前教的暗号：

   ```console
   [check] PASS R7 niuma 记住暗号并确认 :: RECEIVED
   [check] PASS R8 hub 与 niuma Host 同时崩溃后：hub 重启按记录 sessionId 拉起并 resume 成功
       :: {"hostPidBefore":15499,"hostDead":true,"sessionBefore":"ag-a_real_n1-mwu2zkgo-63efa8",
           "resumed":{"pid":15721,"sessionId":"ag-a_real_n1-mwu2zkgo-63efa8","resumed":true},"tookMs":2502}
   [check] PASS R9 恢复后的 niuma 仍记得崩溃前的暗号（上下文没丢） :: CODENAME-6AE0B4
   ```

恢复实现要点（都在 `spawn-manager.recoverAll()` 里）：

- 记录在 `<AG_HOME>/dynamic-spawn/workers.json`（sidecar，不改 hub 库表）；
- **先看 Host 是否活着**（`ready.json`/`host.pid` 里的 pid + `kill(pid,0)`），活着就只等重连，
  绝不重复拉起（避免同名双 Host）；
- 活着但迟迟不重连 → 先停掉再按 sessionId resume；
- 死掉 → 用 SQLite 里持久化的 `sessionId` resume（driver 插件 `ctx.agents.resume()` 是公开路径，
  task-14 已单独验过）；
- 房间成员/水位在 hub SQLite 里，恢复后自动重新订阅（`_restoreOrSubscribe`）。

### 2.5 权限：只有 leader 能调 `worker_spawn`；niuma 调要被拒；上限超了要结构化错误

**三层都成立。**

**权限（双层）**：
- **UX 层**：`ag-dynamic-spawn` 只在 `AG_AGENT_ROLE=leader` 时注册 `worker_*` 工具；niuma 的插件实例日志
  明确 `tools/skipped`，工具列表为空（F6）。
- **协议层**：即使拿到 niuma token 绕过工具直接发 `admin_request`，hub 也按注册表 role 拒绝：

```console
[check] PASS F1 niuma 通过 driver 工具面调 worker_spawn → FORBIDDEN_ROLE
    :: {"code":"FORBIDDEN_ROLE","details":{"yourRole":"niuma","allowedRoles":["leader"]}}
[check] PASS F2 niuma 直接打 admin 通道 → FORBIDDEN_ROLE（协议层硬闸门）
[check] PASS F3 niuma 的 whoami 正常（鉴权通过、只暴露角色） :: {"role":"niuma",...}
[check] PASS F4 伪造 token → UNAUTHORIZED
[check] PASS F5 未知 agent → UNKNOWN_AGENT
[check] PASS F6 niuma 的插件实例根本不注册 worker_* 工具 :: {"toolsRegistered":[]}
```

**上限（每 leader 3 / 全局 5，可配）**：

```console
[check] PASS D1 同一 leader 第 4 个 niuma → WORKER_LIMIT（per-leader）
    :: {"code":"WORKER_LIMIT","message":"leader「leader-stub」名下的 niuma 数量已达上限 3（当前 3）。"}
[check] PASS D2 全局第 5 个 niuma 允许（total 上限 5）
[check] PASS D3 全局第 6 个 niuma → WORKER_LIMIT（global）
    :: {"code":"WORKER_LIMIT","message":"本 hub 托管的 niuma 总数已达上限 5（当前 5）。"}
[check] PASS D4 worker.stop 能停掉 Host 并清理目录/注册表
[check] PASS D6 停掉后名额释放，同名可以重新创建（无残留）
```

结构化错误字段（模型/运维都能区分处理）：`FORBIDDEN_ROLE{details:{yourRole,allowedRoles}}`、
`WORKER_LIMIT{details:{scope:'per-leader'|'global',limit,current}}`、`AGENT_EXISTS{details:{existingAgentId}}`、
`SPAWN_IN_PROGRESS{retryable:true}`；失败清理类错误额外带 `cleanup:{hostPid,hostKilled,dirRemoved,
registryRemoved,dbRowRemoved,archived}`，CLI 帧的 `error.details` 会原样下发（spike 里为了验收补的增量）。

---

## 3. 失败清理干净到什么程度（专门回答）

| 检查项 | 结果 | 证据 |
|---|---|---|
| 失败拉起后还有孤儿 Host 进程吗 | 没有。失败时记录的 Host pid 全部 `isAlive=false`；launcher 子进程被回收 | E-* 三连；`cleanup.hostKilled`；`Z2/Z4` |
| 失败拉起后还有半成品目录吗 | 没有。`<AG_HOME>/agents/` 里只剩 5 个「正常注册的 fixture」目录（leader-* / 权限样本），失败注入的名字一个都不在 | `Z5 :: agentsDir=[a_leader_fail,a_leader_plugin,a_leader_stub,a_niuma_fake,a_niuma_kick], leftoverFailures=[]` |
| 失败拉起后在 hub 注册表 / SQLite 里留幽灵吗 | 没有。`agent.get` → `AGENT_NOT_FOUND`；`debug.dbAgents` 里无名；同名可以立即重建成功 | E-* 第 2 条 + `E-reuse` + `Z6` |
| 正常 stop 一个 niuma 干净吗 | 干净。SIGTERM 停 Host、删目录、删注册表、删 DB 行，并归档现场 | `D4/D5`、`Z1/Z2`、`launcher-stopped-*.json` |
| 本次运行启动的所有进程都退出了吗 | 是。所有被跟踪的 hub/stub/launcher/fake-host/Host pid 在收尾后均不存活 | `Z4 :: {"tracked":1,"killed":0,"stillAlive":[]}` |
| 用户 `~/.dsh` 被动过吗 | 没有。`~/.dsh` 关键文件 sha256 + sessions 计数前后一致 | `Z7` |
| 现场可诊断吗 | 每个失败/停止的 agent 在删目录前都有 `failed-*.json` / `stopped-*.json` 归档；最终跑还抄了 `workers.json`、`hub.db`、`hub-events.jsonl` | `artifacts/spike-home/` |

**一句话：失败清理是干净的（没有孤儿进程/半成品目录/幽灵注册），但依赖了“补偿式清理 + 私有删除 API”，
这两点见 §4。**

---

## 4. 发现的问题与缺口（这是本次验证最值钱的部分）

### 4.1 【产品级 P0】新成员进「已有积压」的房间会卡死在 catchingUp

slice-1 连接器语义：订阅时未读 > 0 → `catchingUp`，**追平前不投递**；只有 agent 自己调 `room_read`
才会转 `pushing`。`hub._autoSubscribe` 在新成员 ready 时自动订阅，但**没有「叫醒 agent 去读」的投递**——
于是动态创建 niuma 进一个已经有消息的房间（这是最常见的场景：leader 在房间里干活时拉人）时：

- niuma 的 connector 停在 `catchingUp`，永远推不出消息；
- 它自己也不会有回合（没有 deliver → 没有 turn），永远不会主动 `room_read`。

real 模式第一版实测：leader 拉起的 niuma ready 后 `deliveries=0、unread=3` 卡死；没有这个修复 R6/R7/R9
全都过不去。本 spike 的绕法：`DynamicHub.kickCatchUp()` 在「spawn 并入房间」后直接给新 Host 发一条
平台提示（`deliver` 帧，绕过 connector 的 pushing 闸门），内容明说「先调用 room_read 把房间层读平」，
轮询连接器状态直到 `pushing`（最多 3 次）。验证：

```console
[check] PASS F7a 新 niuma 进已有积压的房间：连接器初始为 catchingUp（不投递） :: {"unread":1,"watermark":{"seq":0,"latestSeq":1}}
[check] PASS F7b catch-up 唤醒后 niuma 主动读平（connector 转 pushing、未读归零） :: {"state":"pushing","unread":0,"tookMs":252}
[check] PASS F7c 唤醒之后 niuma 已经追平水位（unread=0）
[check] PASS R2b 新 niuma 进「已有积压」的房间后完成 catch-up（真模型） :: {"state":"pushing","unread":0,"tookMs":2014}
```

**建议**：这个唤醒不该只在「动态创建」路径有。生产上应该在订阅语义里统一处理，二选一：
(a) auto-subscribe 进 `catchingUp` 时由 hub 主动发一条「catch-up 提示」deliver（与 `room_enter` 的 hint 同源）；
(b) connector 允许在 `catchingUp` 时推送一个「零消息信封」告诉 agent 先读，读完再转 pushing。
本任务写权限不含 `hub/`，所以只做了动态路径的绕法并在文档里标出来。

### 4.2 【工程约束】hub/store.mjs 缺少公开的 deleteAgent

失败清理要求「不留半个 agent」，但 `hub/store.mjs` 只有 `upsertAgent/getAgent/listAgents`，没有删除。
spike 用私有 `store._stmt('DELETE FROM agents WHERE agent_id = ?')` 兜底（已在代码注释里标明是 spike 用）。
如果只从内存 `hub.agents` 移除而 DB 行还在，hub 下次重启会把幽灵 agent 重新灌回来（名字也继续被占）。
**建议**：给 store 加公开 `deleteAgent(agentId)`（或 `agents` 表加 `deleted_at` 软删 + 启动时过滤）。

### 4.3 【已确认的现有 bug，不在本任务范围】`ag agent start` 用错 token

验证恢复路径时顺手确认：`cli/ag.mjs cmdAgentStart()` 把 `readToken(home)`（**hub CLI token**）当成
agent token 传给 launcher；driver `hello` 用注册表里的 per-agent token 校验，必然 `UNAUTHORIZED`。
实测：

```console
$ ag agent start --name L --stub
{"ok":false,"error":{"code":"AGENT_NOT_READY","message":"agent a_L 在 20s 内没有 ready", ...}}
# stub 日志：
{"kind":"hello.rejected","error":{"code":"UNAUTHORIZED","message":"agent token 不匹配"}}
```

影响：**运维侧「按 sessionId 重启 agent」的 CLI 入口目前不可用**（hub 侧动态创建的恢复走的是 hub 内部
`worker.recover`，用 SQLite 里的真 token，不受影响）。`cli/` 属 slice-hub 任务范围，本任务没改；建议该
owner 修（`agent.get` 不下发 token，需要 CLI 侧新增一个「只给本机运维用」的取 token 命令，或在
`cmdAgentStart` 里从 store/另一个本地文件读 agent token）。

### 4.4 【能力边界】模型 key/路由错在拉起阶段发现不了

DSH 的 Host 启动与建 agent 不校验模型（注入 `no-such-provider-route` 仍然 ready），错误要等第一个回合：

```console
[check] PASS E2a 模型路由错误不会让拉起失败（Host 启动不校验模型） :: {"ok":true,"pid":13909}
[check] PASS E2b 模型路由错误的回合以 turn.finished(reason=error) 收尾（不 hang） :: {"lastTurnReason":"error"}
[check] PASS E2c 不可用的 niuma 仍可被 worker.stop 干净清理
```

所以「模型 key 错」不属于「拉起到一半失败」——它是一个 **ready 但不可用** 的 agent。平台要么在
`worker_spawn` 返回前做一次轻量健康检查（例如发一个极短回合/模型探针），要么在状态里区分
`ready` 与 `usable`。本次按「能拉起 + 首回合暴露 + 可清理」如实记录，未加探针（会增加 spawn 延迟与成本）。

### 4.5 【原子性】spawn 是补偿式多步，中途崩溃的接管未注入验证

`spawnWorker` 的步骤：注册 agent（写 DB）→ 拉 launcher → 等 ready → 加房间 → catch-up → 落状态。
每一步失败都有补偿（§3 已验证 4 类）。但 **hub 在「注册后、ready 前」被 SIGKILL** 的场景没做真崩溃注入：
`recoverAll()` 有 `spawning` 分支（发现 Host 不在就按 interrupted 清掉；Host 在就接管），逻辑写了但没有
测试证明它一定不留孤儿 launcher。这是已知的「未验证」，不是「已失败」。

### 4.6 【规模/多实例】上限是单 hub 进程内计数

`workers.json` sidecar 里的 per-leader/total 上限只对本 hub 进程有效；多 hub、多机部署时需要把计数
放到共享存储（SQLite 表/Redis），否则会超卖。本次是单机单 hub 验证，不构成问题，但生产要补。

---

## 5. 复跑命令与产物索引

```bash
# 确定性链路（不需要模型；真 hub + 真 worker-launch + 真 DSH Host，触发方用 stub/fake-host）
bash spike/dynamic-spawn/run.sh --stub          # 期望：RESULT: PASS (73/73)，约 2–3 分钟

# 真实模型（额外：leader 真模型调 tool → niuma 真回合 → hub+Host 双杀 → resume 后答暗号）
bash spike/dynamic-spawn/run.sh --real          # 期望：RESULT: PASS (87/87)，约 5–7 分钟
                                                # （需要 OPENCODE_GO_API_KEY 或 DEEPSEEK_API_KEY，env 或只读 ~/.dsh）

# 保留临时 AG_HOME 方便排查
bash spike/dynamic-spawn/run.sh --stub --keep

# 单跑某个局部能力
node spike/dynamic-spawn/test/plugin-fake-host.mjs --tool worker_spawn --args '{"name":"x"}'  # 需配合 hub-dynamic + leader agent
```

每次运行的产物（都在 `spike/dynamic-spawn/logs/<timestamp>-<mode>/`）：

- `run.log`：全部 `[check] PASS/FAIL` 原始行（含 detail JSON）；
- `evidence.json`：passed/failed/total + checks + 环境（node、dsh、模型路由、~/.dsh sha256）；
- `hub-<n>.log`：每次 hub 启动（含 `recover.done` 行）的 stdout；
- `artifacts/`：失败清理归档（`spike-home/launcher-failed-*.json`）、`workers.json`、`hub.db`、
  `hub-events.jsonl`、关键 agent 的 `plugin.jsonl`/`dynamic-spawn-plugin.jsonl`/`ready.json`、
  profile 的 `package.json`（bundle 清单）、进程快照（`ps-*`，只含本机 `dsh --profile …` 的 pid/命令行）。

本次最终证据：

| 模式 | 日志目录 | 结果 | 关键数字 |
|---|---|---|---|
| stub | `spike/dynamic-spawn/logs/2026-11-24T02-32-25-509Z-stub/` | 73/73 PASS | spawn 2.3s；4 Host 并存；重启重连 154ms；resume 1.76s |
| real | `spike/dynamic-spawn/logs/2026-11-24T02-33-06-139Z-real/` | 87/87 PASS | 真模型 spawn 4.6s（含 kick 2.0s）；hub+Host 双杀 → resume 2.5s → 暗号 `CODENAME-6AE0B4` 答对 |

约束确认：只新增 `spike/dynamic-spawn/` 与本文；`hub/`、`driver/`、`docs/` 现有文件均未修改；
用户 `~/.dsh` 只读、sha256 前后一致；临时 AG_HOME 默认结束后删除。

---

## 6. 一句话判断

**动态建人的生命周期是可控的**：拉起/失败/停止/重启恢复/权限上限都有真进程、真 socket、真模型级别的证据，
失败清理做到「要么一个完整 niuma，要么什么都没留下」；但上生产前必须补三件事——
**把 catch-up 唤醒下沉到 hub 订阅语义（§4.1，否则新 niuma 在活跃房间收不到消息）、
给 store 加公开 deleteAgent（§4.2）、修 `ag agent start` 的 token bug（§4.3）**。
