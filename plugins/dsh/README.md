# plugins/dsh — Agent Groups DSH Host-only 插件（控制面）

一个 DSH Host 进程只服务平台上一个 agent。本插件是 hub ↔ DSH Host 的**控制面**，
形态与决策依据见 [docs/runtime.md](../../docs/runtime.md) 与 [docs/runtime-integration-standard.md](../../docs/runtime-integration-standard.md)。

职责：

- 主动连 hub 的 unix socket（JSONL，protocol 1），完成 `hello` / `ready` 握手；
- 持有该 agent 的**唯一** DSH agent：有 `AG_SESSION_ID` 时 `ctx.agents.resume()`，
  失败按 `AG_RESUME_FALLBACK` 降级 `ctx.agents.create()`；Host 早期 agent factory
  未就绪时按退避重试；
- 处理 `deliver {requestId, text, mode}`：`mode=steer` → `agent.steer()`，
  `mode=followup` → `agent.followup()`，回 `deliver_result`（带**实际生效的** `appliedMode`）；
- 处理 `cancel {requestId}`：`agent.cancel({kind:'user'}, {keepInbox:true})`，回 `cancel_result`；
- 转发 Host 事件为 `event` 帧：`turn.started` / `turn.finished` / `status` / `error`
  （`turn.text` 仅调试开关，默认关，见 D2 §8）；
- 断线按指数退避重连；重连后重新 hello + ready（同一 sessionId，不重建 agent）；
  `deliver` 按 `requestId` 幂等（重复投递只回放缓存结果，不产生第二个回合）；
- **不注册任何平台工具**：平台工具由 hub 的共享 HTTP MCP endpoint 提供，经 profile
  patch 挂到 DSH（本 bundle 不参与）。

## 目录

```text
plugins/dsh/
├─ package.json        # bundle 清单：dsh.bundle.patch + engines.dsh + 独立 SemVer
├─ cordis.patch.yml    # insert 一行 ag-dsh-host
├─ index.js            # Cordis Host 插件入口：export name / inject=['agents'] / apply(ctx, config)
├─ lib/
│  ├─ settings.js      # config > AG_* 环境变量
│  ├─ frames.js        # JSONL 编解码 / 错误归一化
│  ├─ log.js           # 结构化日志（AG_PLUGIN_LOG，脱敏）
│  ├─ hub-socket.js    # unix socket 薄封装（连接/读写/断开回调）
│  └─ host-bridge.js   # 握手、reconnect、agent 获取、deliver/cancel、事件转发、幂等
└─ test/
   ├─ protocol.test.mjs  # 假 hub + 假 Host ctx，不需要 DSH/模型（node --test）
   ├─ dsh-load.mjs       # 真 DSH 安装 + 加载 + resume smoke（不需要凭据）
   ├─ fake-hub.mjs
   └─ fake-host.mjs
```

## 安装（hub 侧，S1 已验证的形态）

profile 由 hub 预初始化；插件按**本地目录（link）**安装：

```bash
# 1) 初始化 profile（不存在时创建 = dsh-base）
dsh plugin --profile ag list

# 2) 安装插件（必须用绝对路径，或以 ./ 开头的相对路径：
#    裸相对路径 "plugins/dsh" 会被 pnpm 当成 GitHub 简写）
dsh plugin --profile ag add /abs/path/to/agent-groups/plugins/dsh
```

安装后 profile 记录：

```json
{
  "dependencies": { "ag-dsh-host": "link:/abs/path/to/plugins/dsh" },
  "dsh": { "profile": { "bundles": ["@deepseek-ai/dsh-base", "ag-dsh-host"] } }
}
```

版本与升级（详见 S1 证据）：

- 版本唯一来源是 `plugins/dsh/package.json` 的 `version`（当前 SemVer），另有
  `engines.dsh` 声明兼容的 DSH 范围（当前 `>=0.2.2-rc.5 <0.3.0`，不满足时
  `dsh plugin add` 在安装前拒绝）；
- profile 的 `bundles` **不记录版本**：hub 需读
  `<DSH_HOME>/profiles/ag/node_modules/ag-dsh-host/package.json` 判断已装版本
  （link 形态会读穿到目标目录），并同时校验 bundles 成员（remove 后 node_modules 可能残留）；
- 运行中升级：`dsh plugin --profile ag remove ag-dsh-host` +
  `dsh plugin --profile ag add <新 artifact>` —— 触发 HMR 同 pid 热替换（S1 实测）；
  插件被卸载时 `apply` 的 disposer 会 dispose agent，新实例按 `AG_SESSION_ID`
  resume 会话；失败则回滚旧 artifact 或重启 Host；
- 若 HMR 不可用/加载失败，兜底为「停 Host → remove+add → 起 Host」（hub 用 SIGTERM 停）。

## 启动 Host（hub 注入环境）

```bash
dsh --profile ag
```

| 环境变量 | 必填 | 说明 |
|---|---|---|
| `AG_HUB_SOCKET` | ✅ | hub 监听的 unix socket 路径 |
| `AG_AGENT_ID` | ✅ | 本 Host 服务的 agent id |
| `AG_AGENT_TOKEN` | ✅ | 每 agent 凭据，只出现在 `hello` 帧，不写日志 |
| `AG_PROTOCOL` |  | 协议版本，默认 `1` |
| `AG_SESSION_ID` |  | 有值时 resume 该会话；缺省则新建 |
| `AG_RESUME_FALLBACK` |  | resume 失败是否降级 create，默认 `1`（`0` 关闭） |
| `AG_AGENT_DIR` |  | agent 目录；`ready.json` 默认写到这里 |
| `AG_READY_FILE` |  | ready 标记路径覆盖（默认 `<AG_AGENT_DIR>/ready.json`） |
| `AG_CWD` |  | agent 会话工作目录（缺省用 Host cwd） |
| `AG_PROVIDER` / `AG_MODEL` |  | 传给 `ctx.agents.resume/create` 的 `agentOptions` 路由 |
| `AG_PLUGIN_LOG` |  | 结构化 JSONL 诊断日志（默认关闭） |
| `AG_PLUGIN_QUIET` |  | `1` 关闭 stdout 生命周期行（hub 通常置 1） |
| `AG_SOURCE_KIND` |  | 投递消息的 `source.kind`，默认 `ag-hub` |
| `AG_EMIT_TEXT` |  | `1` 才转发 `turn.text`（调试用，默认关，D2 §8） |
| `AG_RECONNECT_MIN_MS` / `AG_RECONNECT_MAX_MS` |  | 重连退避，默认 200 / 5000 |
| `AG_HELLO_TIMEOUT_MS` / `AG_READY_RETRY_MS` |  | 握手超时 / ready 重发，默认 10000 / 2000 |
| `AG_AGENT_RETRY_MS` / `AG_AGENT_RETRY_INITIAL_MS` |  | agent 获取退避，默认 3000 / 100 |
| `AG_AGENT_MAX_ATTEMPTS` |  | agent 获取失败几次后发 fatal，默认 30（0=不设上限） |
| `AG_MAX_QUEUED_EVENTS` / `AG_MAX_CACHED_RESULTS` |  | 断线事件队列 / 幂等结果缓存上限，默认 500 / 1000 |
| `AG_MAX_FRAME_BYTES` |  | 单帧上限，默认 8 MiB |
| `DSH_PERMISSION_MODE` |  | DSH 命令权限模式（hub 按平台 permissionMode 注入；缺省 `danger-full-access`） |

缺 `AG_HUB_SOCKET` / `AG_AGENT_ID` / `AG_AGENT_TOKEN` 时插件保持 inactive（Host 照常运行）。

Markdown/MCP 等其它配置不在本插件：由 hub 在 profile patch（`cordis.patch.yml`）里挂
共享 HTTP MCP endpoint。

## 协议（unix socket，一行一个 JSON，protocol 1）

插件是**连接方**，hub 是监听方。所有帧必须有字符串 `type`；未知 `type` 忽略、坏 JSON 跳过。

### plugin → hub

| type | 载荷 | 说明 |
|---|---|---|
| `hello` | `{protocol, agentId, token, pid, plugin, pluginVersion}` | 每次连接（含重连）都发；hub 回 `hello_result` |
| `ready` | `{protocol, runtime:"dsh", sessionId, resumed, recovery?, status, model?, provider?, cwd?, pid}` | agent 就绪后发；**收到 `ready_result.ok` 后才写 ready.json** |
| `deliver_result` | `{requestId, ok, appliedMode, applied, degraded?, degradeReason?, messageId?, sessionId?, error?, ts}` | `appliedMode` 为实际生效模式；requestId 原样带回 |
| `cancel_result` | `{requestId, ok, cancelled?, error?, ts}` | `cancelled` 表示取消时是否有 active turn |
| `event` | `{event, data:{...}, agentId, sessionId, ...flat 镜像, ts}` | 见下表 |
| `fatal` | `{type:"fatal", error:{code,message,retryable}}` | **顶层帧**（不是 event）：不可恢复状态；插件不会自行退出 Host，由 hub 决定 SIGTERM/重启 |
| `pong` | `{ts}` | 回应 hub `ping` |

事件（`event` 帧的 `event` 字段；`data` 为 canonical，顶层另有同名字段供 MVP 风格解析）：

| event | data | 触发 |
|---|---|---|
| `turn.started` | `{turn}` | DSH `session/event` `turn/start` |
| `turn.finished` | `{turn, reason, durationMs, usage?}` | DSH `turn/end`（reason 取 `reason.kind`）；`usage` 为本回合 `assistant/message` step usage 汇总（`{input, output, reasoning, cache:{read, write}}`），无 usage 时省略 |
| `status` | `{status}` | DSH `agent/status`（`running`/`idle`），以及 ready 后 / agent 获取失败（`error`） |
| `error` | `{code, message, retryable, phase?}` | 运行时错误（如 agent 获取失败） |
| `turn.text` | `{turn, step, text}` | 仅 `AG_EMIT_TEXT=1`；D2 §8 明确 assistant text 不是 chat 数据 |

### hub → plugin

| type | 载荷 | 说明 |
|---|---|---|
| `hello_result` | `{ok:true}` 或 `{ok:false, error:{code,message,retryable}}` | `ok:false` 时断开重连；`retryable:false`/`PROTOCOL_MISMATCH` 额外发 fatal |
| `ready_result` | `{ok:true}` 或 `{ok:false, error}` | 失败保持连接、按 `AG_READY_RETRY_MS` 重发 ready |
| `deliver` | `{requestId, text, mode:"steer"\|"followup", inputId?, traceparent?}` | 只在 ready 后发送 |
| `cancel` | `{requestId}` | 中断当前回合（agent 不结束），保持 inbox |
| `ping` | `{}` | 插件回 `pong` |
| `error` | `{error:{code,message}}` | 只记日志 |

### 语义约定

- **hello/ready 必须回**：只记录不回复会让插件按超时重连/重发；`ready_result` 不回则
  永不写 `ready.json`。
- **重连**：hub 按 `agentId` 重绑同一 agent（不是新 agent）；插件重发 `hello` + `ready`
  （同 `sessionId`），期间事件进有界队列，`ready_result` 后补发。
- **requestId 幂等**：重复 `deliver` 不产生第二个回合，直接回放缓存的 `deliver_result`
  （同 `messageId`）；缓存上限 `AG_MAX_CACHED_RESULTS`。
- **appliedMode 不静默降级**：请求 `steer` 但 agent 当前 idle（没有 active turn）时，
  消息会作为 `followup` 生效，`deliver_result` 返回 `appliedMode:"followup",
  degraded:true, degradeReason:"agent-idle"`；hub 据此决定是否提示/重试。
- **cancel**：`agent.cancel({kind:'user'}, {keepInbox:true})`；DSH 侧支持中断当前回合。
  idle 时 `ok:true, cancelled:false`；未就绪时 `ok:false, NOT_READY`。
- **ready.json**：`{protocol, plugin, pluginVersion, agentId, sessionId, resumed,
  recovery?, status, cwd?, hubSocket, pid, ts}`，0600，`ready_result` 后原子写入，
  dispose / Host 退出时删除。
- **session resume 跨重启**：host 重启时 hub 把上次 `ready.sessionId` 作为
  `AG_SESSION_ID` 注入；插件 `ctx.agents.resume()` 成功则 `ready.resumed=true`，
  失败按 `AG_RESUME_FALLBACK` create 并带 `recovery:{mode:'created-after-resume-error',...}`。

## 测试

```bash
# 1) 协议测试：假 hub（真 unix socket）+ 假 Host ctx；不需要 DSH、不需要模型/凭据
node --test plugins/dsh/test/protocol.test.mjs

# 2) 真 DSH 加载 smoke：临时 DSH_HOME 初始化 profile、dsh plugin add 本目录、
#    真 Host hello/ready、SIGTERM 清理、带 AG_SESSION_ID 重启 resume；
#    不需要凭据（不发 deliver，不调模型）；无 dsh 时 skip
node plugins/dsh/test/dsh-load.mjs
```

已验证（2026-12-09，dsh 0.2.2-rc.5 / macOS arm64）：

- 协议测试 19/19 PASS（hello/ready、deliver steer/followup、idle-steer 降级、幂等、
  turn/status/error 事件、cancel、resume、resume 失败降级、factory 重试、重连、
  fatal、dispose）；
- 真 DSH smoke 4/4 PASS（安装形态、真 Host 握手 + ready.json、SIGTERM 清理、
  `AG_SESSION_ID` resume）。

## 已知边界 / 后续

- 本插件不含模型提示词/工具/skills：M1 阶段由 hub 侧 MCP + profile patch 决定；
- `turn.text` 默认关闭，仅排障；
- `cancel` 的 `keepInbox` 固定为 `true`（中断当前回合、保留排队消息）；
- HMR 热升级依赖 `dsh.profile.bundles` 变化（remove+add）；升 Host 版本或改 profile
  patch 时按 S1 证据走 remove+add / 重启；
- 未覆盖：真实模型回合的 steer 语义回归（M1 E2E 做）、Windows/Linux、DSH 升级迁移。
