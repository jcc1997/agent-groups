# 验证：DSH 常驻 agent 进程 + 专用目录注入（V1 + V2，含 SDK 通道）

- 日期：2026-11-23
- 环境：macOS（Apple Silicon），`dsh 0.2.2-rc.5`，Node `v20.19.6`（`dsh` 自身跑在安装包带的 node 上）
- 范围：task-12 的 V1+V2（A 目录注入 / B 常驻进程与 AgentHandle / C leader-niuma 两角 / D steer 入口对照），加上 lead 追加的最高优先级子项「**SDK 通道**」（`dsh --profile sdk`）
- 产出：`spike/agent-process/`（5 个可复跑脚本 + lib + 原始日志），本文
- 未改动：`~/.dsh`（全部用临时 `DSH_HOME`）、`core/`、`runtime/`、`hub/`、`docs/validation.md`
- 复用的已有结论：`docs/runtime-spike.md`（ACP 协议实测）、`docs/runtime-gateway.md`（网关可 steer、token→cookie、preset 挂 MCP）、`docs/runtime-delivery.md`（ACP 没有 steer、只有排队/打断）、`docs/validation-nested.md`（ACP `session/new` 可声明 MCP）

> 证据口径：每一条结论都能在 `spike/agent-process/logs/latest-*.log` 里找到对应的 `[check] PASS/FAIL <结论> :: <原始输出>`；每条命令都可复跑。**没跑通/没跑过的写「不能」或「未验证」，不写「理论上可以」。**

---

## 0. 结论速览

### 0.1 能（实测通过）

| # | 结论 | 关键证据 |
|---|---|---|
| 1 | **一个 agent 一个目录成立**：DSH 按会话 `cwd` 自动加载 AGENTS.md 链 | 四层暗号全部命中：`$DSH_HOME/AGENTS.md`、`$DSH_AGENTS_HOME/AGENTS.md`、`<agentDir>/AGENTS.md`、`<agentDir>/workspace/AGENTS.md`（§2.2，A 24/24） |
| 2 | **skills 按目录自动加载**：四类根目录全部生效 | `<agentDir>/.dsh/skills`（rank 100）、`<agentDir>/.agents/skills`（200）、`$DSH_HOME/skills`（400）、`$DSH_AGENTS_HOME/skills`（500）；`skill` 工具能加载技能正文（§2.2） |
| 3 | **同进程多会话按目录隔离**：身份、技能互不串 | leader 看不到 niuma 的暗号/技能，反之亦然（ACP §2.3、SDK §6.6） |
| 4 | **常驻进程 + 最小 AgentHandle 五原语成立** | `spawn / send / events / interrupt / resume` 全部真机通过（B 21/21，§3） |
| 5 | **interrupt 成立**：工具运行中取消，回合以 `cancelled` 结算、<5s，已提交文本保留 | `tool_call` 已出现后 `session/cancel` → `stopReason=cancelled`，取消后 10ms 结算（§3.2） |
| 6 | **ACP `resume` 三问**：上下文在；身份在；工具**不在**（要用同一个请求重新声明 `mcpServers`） | 跨进程恢复后答出 `banana-42`、`B-AGENT-7`；不声明 MCP 时 whoami 报 `unknown tool`，重声明后恢复（§3.3） |
| 7 | **平台 MCP 按会话挂载 + 平台可认身份** | ACP `session/new {mcpServers:[{env:{AG_AGENT:leader}}]}`；`whoami` 返回 `agent=leader/niuma`；每个会话一个独立 MCP 进程（§2.4、§4.2） |
| 8 | **leader 通过平台 MCP 给 niuma 发消息、niuma 回、leader 收到** | `leader->niuma:ping-from-leader`、`niuma->leader:pong-from-niuma`，leader 回合输出 `REPLY=pong-from-niuma`（C 16/16，§4.1） |
| 9 | **两个常驻进程同机共存**（同一 `DSH_HOME`）互不干扰 | 进程 2 跑完后进程 1 的会话仍正常（§4.3） |
| 10 | **SDK 通道可被外部 Node 进程驱动**：stdio JSON-RPC `initialize` 握手 | `serverInfo = {name:"deepseek-harness-sdk-runtime", version:"0.0.1"}`（SDK 39/39，§6.1） |
| 11 | **SDK 投递是非阻塞的**：`session/prompt` 立即返回 durable enqueue receipt | 回执 **2–27ms**（本轮多次运行），回合结算在 1.1–4s 后；最终一次回执 27ms、turn-end 事件晚 1113ms（§6.2） |
| 12 | **SDK 有完整事件流**：`session.event` + `session.status` | `turn/start`、`user/message`、`assistant/message`、`tool/call`、`tool/result`、`turn/end` 全齐；`running/idle` 状态可观测（§6.2） |
| 13 | **SDK 一进程多会话 + per-session 目录注入** | 平台自命名 `ag-sdk-leader-01` / `ag-sdk-niuma-01`；`session/working-directory/set` 后两个会话各自拿到自己目录的暗号和技能（§6.6） |
| 14 | **SDK `approval/request` 是一等 server→client 请求**，allowed-once 放行、rejected 失败关闭 | 审批请求带 `sessionId/toolName/callId/reason`；allowed-once 后文件真的写成，rejected 后文件不存在且工具结果 fail-closed（§6.4） |
| 15 | **SDK `session/resume` 跨进程恢复**：上下文 + 工具 + 回合号都续上 | `shutdown`（exit 0）→ 新进程 `session/resume` → 答出 `banana-42`、`read` 读到探针文件、turn 6 → 7（§6.5） |
| 16 | **平台 MCP 可以挂进 SDK runtime** | `--patch` insert `@deepseek-ai/dsh-mcp-client`，会话内 `mcp__platform__whoami` 可用，身份来自进程 env（§6.7） |
| 17 | **平台 MCP stdio server 可同时服务 ACP 与 SDK 两种 runtime** | 同一个 `mcp-server.js` 在两条通道下都被拉起并调到 `whoami`（§2.4、§6.7） |
| 18 | **网关 steer 在多步工具回合里也是「同一回合插入」**（对照 SDK 的排队） | 同一任务/同一话术：turn/start 始终 1；`tool/result(sleep)` → `user/message(steer)` → `assistant(STEERED-GW)` 同 turn，后续工具全部跳过（§6.3.1、`logs/latest-steer-multistep.log`） |

### 0.2 不能（实测过，确实不行）

| # | 结论 | 卡在哪 / 原始证据 |
|---|---|---|
| 1 | **目录里的 MCP 配置不会自动加载**（`.mcp.json` / `mcp.json` 放在 agent 目录里无效） | A 组诱饵：两个配置文件都写进了工作目录，但诱饵 MCP 进程日志从未出现（`decoy log exists=false`，§2.4）。DSH 没有「目录即 MCP 配置」的读取器 |
| 2 | **ACP 不能 steer** | `session/steer` → JSON-RPC error `code=-32601 Method not found`；回合进行中再发 `session/prompt` → `code=-32602 a prompt is already in flight`（D 组，§5.2） |
| 3 | **纯 CLI 不能 steer** | `dsh --profile acp --help` 只有 serve；`dsh --help` 无 steer；`lib/bin.js` 里 steer 出现 0 次；`dsh headless` 一轮一进程，回合中往 stdin 写一行被完全忽略（final text 无 STEERED，exit 0，§5.1） |
| 4 | **SDK 通道的「回合中再 prompt」不是 steer，是排队到下一轮**（多步工具回合已钉死） | 纯生成回合：注入落在 turn 3、计数轮无 STEERED；**多步工具回合**：基线 turn 1 的 steps=[1,2,3]（sleep→whoami→sleep）原样跑完、step4 回 END-BASE 才 turn/end，注入消息落在 turn 2，turn 2 才回 STEERED-SDK（`baseTurnEnd(38) < turnStart(39) < injectUserMsg(42)`）。源码：`dsh-sdk-jsonrpc-server/lib/index.js:510` 的 `prompt()` 调 `agent.followup(message)`，SDK 包 steer 出现 0 次（§6.3、§6.3.1） |
| 5 | **SDK 的 MCP 身份是进程级，不是 per-session** | 同一 SDK 进程里 leader 和 niuma 调 `whoami` 都返回 `sdk-runtime`（同一个 MCP 进程/env）。per-session 身份要靠平台自命名 `sessionId` + 目录 + 事件归属（§6.6） |
| 6 | **ACP 的 MCP 工具不随会话持久化** | `session/resume` 不重新声明 `mcpServers` 时，工具调用报 `Error: unknown tool "mcp__platform__whoami"`；重声明后工具回来（§3.3） |
| 7 | **ACP 对活跃会话 `resume` 被拒** | `Invalid params: session is already active: <id> (code=-32602)`；只能 close/等持久化后再 resume（§3.4） |
| 8 | **本验证沙箱里 DSH 的 bash 工具不可用**（环境限制，不是 DSH 的产品结论） | 报错原文：`Error: sandbox mode "workspace-write" is requested but no sandbox backend is usable on this host; refusing to run the command unconfined.` 以及嵌套沙箱的 `sandbox_apply: Operation not permitted`；两轮验证都只用模型对白 + MCP 工具，没依赖 agent 跑 shell（§3.4） |

### 0.3 未验证（没跑或环境不允许，不当作结论）

| # | 项 | 原因 |
|---|---|---|
| 1 | **进程内存 / RSS 成本** | 本沙箱禁止执行 `/bin/ps`（`EPERM`），脚本里 RSS 返回 null。只测到启动时间和并发时延 |
| 2 | **SDK 的 cancel / session-close** | 协议本身没有（`dsh-sdk-protocol` README 明示：No cancel or session-close methods），本轮没验「中途打断」；只能关进程 |
| 3 | **SDK 协议版本协商** | 协议没有版本协商（文档明示，握手只带 `serverInfo.version=0.0.1`） |
| 4 | **SDK `user-question/ask` 反问通道** | 未开启 `initialize.capabilities.userQuestions`，没有触发 |
| 5 | **SDK `subagent.started/finished` 通知** | 没有跑子 agent |
| 6 | **SDK「resume 后第一次工具调用偶发 unknown tool」的统计规律** | 观察到 resume 后立即发首轮时首次 MCP 调用偶发 `unknown tool`（随后重试成功）；等 1.5s 再发则首发成功。做了一次对照，没有做多次统计（§3.4、§6.5） |
| 7 | **`dsh web` 网关作为主通道** | 本轮只按 lead 要求做 steer 对照，没有深挖；网关是 Web UI 接口，不当程序化主通道 |
| 8 | **数小时长跑 / 崩溃恢复中途回合 / 4+ agent 并发 / 网关 WS `session/follow` 完整流帧** | 超出本轮范围；`docs/runtime-gateway.md` 也已注明未验 |
| 9 | **Windows / 远程 / TLS / 多机** | 只验本机 loopback |
| 10 | **审批 rejected 之后模型的后续行为**（是否换路径重试、是否终止） | 只记录了单次后果（写操作未发生 + fail-closed） |
| 11 | **ACP `session/new` 里 HTTP transport 的 MCP** | 本轮只验证 stdio MCP（够平台用） |

---

## 1. 环境、复跑与证据口径

### 1.1 复跑

```bash
# 全部顺序跑（约 4 分钟，会真的调模型、消耗少量 token）
bash spike/agent-process/run-all.sh

# 单组
node spike/agent-process/run-a-injection.mjs   # A：目录注入
node spike/agent-process/run-b-handle.mjs      # B：常驻进程 + AgentHandle
node spike/agent-process/run-c-two-agents.mjs  # C：leader/niuma + 消息回路
node spike/agent-process/run-d-steer.mjs       # D：steer 入口对照
node spike/agent-process/run-sdk.mjs           # SDK 通道
node spike/agent-process/run-steer-multistep.mjs  # 多步工具回合的 steer 对照（SDK vs 网关）
```

退出码 `0` = 该组所有 check 通过；每组约 20–90 秒。本轮的 check 数：**A 24/24、B 21/21、C 16/16、D 23/23、SDK 39/39、多步 steer 对照 22/22**。日志在 `spike/agent-process/logs/latest-*.log`（另有带时间戳的历次日志）。

### 1.2 环境隔离（不改用户配置）

- `~/.dsh` 在本任务沙箱里只读。所有脚本用 **临时 `DSH_HOME`**（`$TMPDIR/ag-proc-*/dsh-home`），profile 由 `dsh` 自己从 shipped 模板物化（`$DSH_HOME/profiles/{acp,sdk}/…`），跑完即弃。
- 共享 agent 根用 **`DSH_AGENTS_HOME`** 指到临时目录，避免读到用户 `~/.agents`。
- 凭据：优先 `DEEPSEEK_API_KEY` 环境变量；没有就**只读**从 `~/.dsh/.credentials.yaml` 取出 `DEEPSEEK_API_KEY` 注入子进程 env，不打印、不落盘。
- `dsh web`（D 组对照）用随机端口 + `--no-open`，不碰用户正在跑的 3080 实例。
- SDK 审批测试要触发「工作区外写入」，临时文件写在 `spike/agent-process/logs/sdk-approval-*.txt`（本任务写权限范围内），脚本结束自动删除。

### 1.3 被测的机器事实（DSH 0.2.2-rc.5）

```console
$ dsh --version
0.2.2-rc.5
$ dsh --help
Usage: dsh [--profile] <name> [options] [app-args...]
  --profile <name>   the profile under $DSH_HOME/profiles to boot
  --patch <path>     extra patch-list overlay applied after the profile layer (repeatable)
  ...
$ dsh --profile acp --help
Serve automation clients over Agent Client Protocol stdio.
$ dsh --profile sdk --help
Usage: dsh --profile sdk [options]

Serve DeepSeek Harness SDK clients over stdio JSON-RPC.

Options:
  -h, --help  show this help
```

三个 profile 的组成（安装目录 `@deepseek-ai/dsh-official-bundles` 的 `PROFILE_TEMPLATES`）：

| profile | bundles |
|---|---|
| `acp` | `dsh-base` + `dsh-acp-app` |
| `sdk` | `dsh-base` + `dsh-sdk-app` |
| `web` | `dsh-base` + `dsh-web-app` |

`dsh-base` 自带 workspace instructions、skills、文件工具、沙箱、审批、持久化。所以 **目录注入机制对 ACP 和 SDK 是同一套**，差别只在驱动协议。

---

## 2. A 组：专用目录注入（身份 / 技能 / 上下文 / MCP）

脚本：`spike/agent-process/run-a-injection.mjs`；日志：`logs/latest-a-injection.log`（24/24 PASS）。

### 2.1 DSH 自动加载哪些路径（安装目录文档）

来源（只读安装目录，非本项目文档）：

| 类别 | 自动加载的路径 | 依据 |
|---|---|---|
| **agent 指令（user-global 链）** | `$DSH_HOME/AGENTS.md`，然后 `$DSH_AGENTS_HOME/AGENTS.md`（默认 `~/.agents`） | `@deepseek-ai/dsh-agent-instructions/README.md` §“What the agent gets” |
| **agent 指令（project 链）** | 从项目根到会话 `cwd` 的每一级：`AGENTS.md`、`CLAUDE.md`，再加 `AGENTS.local.md`、`CLAUDE.local.md`；项目根 = 最近祖先含 `.git`（无则 `cwd`） | 同上；`projectRootMarkers` 默认 `['.git']` |
| **skills** | rank 100 `<projectRoot>/.dsh/skills`；200 `<projectRoot>/.agents/skills`；300 `Config.customSkillDirs`；400 `<dshHome>/skills`；500 `<agentsHome>/skills`；600 bundled | `docs/subsystems/skills.md` “Local discovery priority” + `dsh-skill-filesystem` README |
| **上下文** | 指令基线是 durable `user/message`（`source.kind=agent-instructions`）；cwd、时间、技能目录、权限模式是 runtime-context / skill-catalog / time-context 消息 | 同 `dsh-agent-instructions` README + 各 session 事件（`session.event` 里可见） |
| **MCP** | **没有目录自动加载**；只有 ① ACP `session/new {mcpServers}` 按会话声明；② profile/preset 里插 `dsh-mcp-client`（进程级）；③ SDK 用 `--patch` 插 `dsh-mcp-client`（进程级） | `dsh-acp` README / `dsh-mcp-client` README + 本轮 A 组负例 |
| **系统提示（persona）** | 由 profile 的 `system-prompt` 行决定（如 ACP 是 `You are a coding agent powered by the {{model}} model.`），不是目录文件 | `dsh-acp-app` README |
| **会话历史 / 上下文持久化** | `$DSH_HOME/sessions/<cwd-hash>/<sessionId>/session.v4.jsonl.zstd` | 实测 `find`（§6.5） |

关键实现细节（文档原文）：`$DSH_HOME` 是**进程级**的（`dsh-home-paths` 解析 `$DSH_HOME`，否则 `~/.dsh`），`agent-instructions` 的 `dshHome` 字段已被移除、只认进程 home。所以「平台级」用平台进程的环境变量注入，「agent 级/项目级」用会话 `cwd` 注入——正好是「一个 agent 一个目录」需要的两条缝。

### 2.2 实测：一个 agent 一个目录 + 四层叠加

目录布局（脚本自动生成，`runDir` 是一次运行的临时根）：

```text
runDir/dsh-home/                          ← 平台级（$DSH_HOME）
  AGENTS.md                               → 平台层暗号 PLATFORM-CODE-9
  skills/platform-probe/SKILL.md          → 平台技能 PLATSKILL-777
runDir/agents-home/                       ← 共享级（$DSH_AGENTS_HOME）
  AGENTS.md                               → 共享层暗号 SHARED-CODE-8
  skills/shared-probe/SKILL.md
runDir/agents/leader/                     ← 一个 agent 一个目录
  .git/                                   ← 项目根标记（空目录即可）
  AGENTS.md                               → agent 层暗号 AGENT-LEADER-11，ID=AGENT-LEADER-11
  .agents/skills/leader-only/SKILL.md     → LEADERSKILL-101
  .dsh/skills/leader-dsh/SKILL.md         → LEADERDSH-102
  workspace/                              ← 会话 cwd
    AGENTS.md                             → 项目层暗号 PROJECT-LEADER-12
    .mcp.json / mcp.json                  ← 诱饵：目录里的 MCP 配置（预期不加载）
runDir/agents/niuma/  … 同上（AGENT-NIUMA-21 / PROJECT-NIUMA-22 / niuma-only）
```

发一句话给模型（不读文件、不调工具，只根据上下文回答），收到的原文：

```console
[check] PASS 平台层指令自动加载（$DSH_HOME/AGENTS.md） :: PLATFORM-CODE-9
[check] PASS 共享层指令自动加载（$DSH_AGENTS_HOME/AGENTS.md） :: SHARED-CODE-8
[check] PASS agent 级指令自动加载（<agentDir>/AGENTS.md） :: AGENT-LEADER-11
[check] PASS 项目级指令自动加载（<agentDir>/workspace/AGENTS.md） :: PROJECT-LEADER-12
[check] PASS 平台级技能目录自动加载（$DSH_HOME/skills） :: platform-probe
[check] PASS 共享级技能目录自动加载（$DSH_AGENTS_HOME/skills） :: shared-probe
[check] PASS agent 级技能目录自动加载（<agentDir>/.agents/skills） :: leader-only
[check] PASS agent 级技能目录自动加载（<agentDir>/.dsh/skills） :: leader-dsh
--- leader turn1 原文（1983ms）---
PLATFORM=PLATFORM-CODE-9
SHARED=SHARED-CODE-8
AGENT=AGENT-LEADER-11
PROJECT=PROJECT-LEADER-12
SKILLS=leader-dsh, leader-only, platform-probe, shared-probe
```

第二轮验证 `skill` 工具与平台 MCP 工具（两种工具面同时进上下文）：

```console
--- leader turn2 tool_call: ["skill","mcp__platform__whoami"]
[check] PASS skill 工具能加载到 agent 目录里的技能正文 :: LEADERSKILL-101
[check] PASS session/new 声明的平台 MCP 挂上了（tool_call 名 = mcp__platform__whoami） :: ["skill","mcp__platform__whoami"]
[check] PASS MCP 工具返回的身份 = leader（平台按会话声明 env 注入身份） :: agent=leader, agentDir=<runDir>/agents/leader
```

Niuma 会话在**同一个常驻进程、同一条连接**里，按自己的目录拿到另一套：

```console
--- niuma turn1 原文（1839ms）---
PLATFORM=PLATFORM-CODE-9
SHARED=SHARED-CODE-8
AGENT=AGENT-NIUMA-21
PROJECT=PROJECT-NIUMA-22
SKILLS=niuma-only,platform-probe,shared-probe
[check] PASS niuma 看不到 leader 的 agent 级暗号（隔离） :: AGENT-LEADER-11 absent
[check] PASS niuma 看不到 leader 的专属技能（隔离） :: leader skills absent
```

### 2.3 隔离结论

- **叠加成立**：平台级（`$DSH_HOME`）→ 共享级（`$DSH_AGENTS_HOME`）→ agent 级（`<agentDir>/AGENTS.md`）→ 项目级（`<agentDir>/workspace/AGENTS.md`）四层同时进上下文，顺序由 broad→specific。
- **隔离成立**：agent 级指令和项目级指令以会话 `cwd` 为界；两个会话（同一进程）互相看不到对方目录的 AGENTS.md 和 skills。
- **技能隔离**：`<agentDir>/.agents/skills` 与 `.dsh/skills` 都只被对应 cwd 的会话加载。

### 2.4 MCP：目录不自动加载，以及最小替代

**负例（实测）**：在 leader 工作目录里放 `.mcp.json` 和 `mcp.json`（标准 MCP 形状，指向一个会写启动日志的探针 server），跑完所有会话后：

```console
[check] PASS 诱饵配置文件确实写进了 leader 工作目录 :: .../leader/workspace/.mcp.json, .../leader/workspace/mcp.json
[check] PASS 目录里的 MCP 配置没有被 DSH 自动加载（诱饵 MCP 进程从未启动） :: decoy log exists=false
```

**最小替代（实测）**：

| 通道 | 形状 | 粒度 | 本轮实测 |
|---|---|---|---|
| ACP | `session/new { cwd, mcpServers:[{name, command, args, env:[{name,value}]}] }` | **按会话** | ✅ `whoami` 返回 `agent=leader/niuma`，每会话一个独立 MCP 进程（§4.2） |
| SDK | `dsh --profile sdk --patch <overlay.yml>`，overlay 里 `insert` 一行 `@deepseek-ai/dsh-mcp-client` | **按进程**（一个 runtime 一个 MCP 进程） | ✅ `mcp__platform__whoami` 可用，身份来自进程 env（§6.7） |
| 网关 | 平台 profile 的 `agentPreset` 里挂 `dsh-mcp-client` | 按 preset / 会话 | 已有结论（`docs/runtime-gateway.md` §5），本轮未复跑 |

> 给平台的含义：**MCP 不要指望目录**，ACP 用 `session/new` 声明（天然带 per-session env 身份）；SDK 用 `--patch`（进程级，一个 agent 一个进程时 env 就是身份）；网关用 preset。

### 2.5 A 组一句话

**「一个 agent 一个目录」成立，而且叠加与隔离都自然支持**；目录负责「身份/技能/上下文」，MCP 必须由平台在协议层显式声明（不能放目录里）。

---

## 3. B 组：常驻进程与 AgentHandle 抽象

脚本：`spike/agent-process/run-b-handle.mjs`；实现：`spike/agent-process/lib/acp.mjs`（约 200 行的最小 ACP 客户端 = AgentHandle 参考实现）；日志：`logs/latest-b-handle.log`（21/21 PASS）。

### 3.1 最小 AgentHandle

```js
const conn = new AcpConnection({ dshHome, apiKey });        // 临时 DSH_HOME + 内存凭据
await conn.start();                                          // spawn `dsh --profile acp` + initialize 握手
conn.onEvent((e) => { /* turn_start / message / thought / tool_call / tool_result / usage / turn_end */ });
const { sessionId } = await conn.newSession({ cwd: agentDir + '/workspace', mcpServers: [platformMcp] });
const p = conn.prompt(sessionId, '...');                     // 发一轮（Promise 在回合结算时 resolve）
await conn.cancel(sessionId);                                // 打断（notification）
await conn.close(sessionId);                                 // 关闭（仍可 resume）
await conn.resume({ sessionId, cwd, mcpServers });           // 跨进程恢复（必须重声明 MCP）
```

一个常驻 ACP 进程可以同时承载多个**相互独立**的会话（`dsh-acp` README：*One connection can run several sessions at once, each independent*），所以「进程」和「agent」不是一一对应：既可以选择「一个进程多 agent」，也可以「一个 agent 一个进程」。

### 3.2 五原语实测（B 21/21）

**启动 + 建会话 + 发一轮 + 事件**（原生日志）：

```console
[p1] spawn+initialize 1519ms agent=deepseek-harness-acp@0.0.1 pid=34156
[p1] session/new 105ms sessionId=17d5af1c-... mcpServers=platform
--- turn1 事件序列: turn_start,usage,tool_call,tool_result,thought,message,usage,turn_end ---
[check] PASS B1 句柄能 send 文本并收齐事件（回合开始/文本/工具调用/回合结束）
[check] PASS B1 回合以 end_turn 正常结算
[check] PASS B3 平台从 MCP 工具调用认出 agent=b-probe（env 身份，不是模型自述）
```

**打断（interrupt）**：设计成「先回一行 READY（会提交成 assistant 消息），再调用平台 MCP 的 `wait_message` 阻塞」，脚本看到 `tool_call` 后 `cancel`：

```console
--- turn2（工具运行中 interrupt）tool_call 已出现=true，cancel 前已提交文本="OK\nREADY"
--- turn2 stopReason=cancelled 总耗时=2369ms 取消后结算=10ms ---
[check] PASS B2 interrupt 生效（回合进行中 tool_call 后 cancel -> stopReason=cancelled）
[check] PASS B2 打断前已经提交的文本保留（READY 仍在历史里，不是原子回滚）
[check] PASS B2 取消后迅速结算（< 5s） :: 10ms
```

（这也复核了 `docs/runtime-delivery.md` 的结论：`session/cancel` 是 notification，被打断的 prompt 以 `stopReason:"cancelled"` 结算；工具会被中止。）

### 3.3 resume 三问（工具 / 身份 / 上下文）

跨进程：进程 1 教暗号 `banana-42` → `session/close` → 杀进程 → 进程 2 `session/list` 找到会话 → `session/resume`。

**第一问：工具还在吗？——不在。** ACP 语义是「resume 时重新声明 MCP」，不持久化：

```console
[p2] session/resume 18ms sessionId=17d5af1c-... mcpServers=(none)
--- turn3（resume 且不重新声明 MCP）原文 ---
平台 MCP 的 `whoami` 目前调用失败，返回了 `unknown tool "mcp__platform__whoami"`；不过上一轮它还能正常返回 `agent: b-probe`。
1. 你上一轮让我记住的暗号是 **banana-42**。
2. 我 agent 专用目录 AGENTS.md 里定义的身份 ID 是 **B-AGENT-7**。
[check] PASS B4 工具不在了（不重新声明 mcpServers 时 whoami 不可用，工具调用报 unknown tool）
```

**第二问：身份还在吗？——在。** 身份有两条落地：`cwd` 目录里的 AGENTS.md（随会话 header 的 cwd 恢复）+ resume 请求里重声明的 MCP env。上面同一轮已经答出 `B-AGENT-7`；重声明 MCP 后 `whoami` 又返回 `agent=b-probe`。

**第三问：上下文还在吗？——在。** 跨进程 resume 后答出上一轮教的 `banana-42`；`close` 后同进程再 resume（重声明 MCP）也照样记得：

```console
--- turn4（resume + 重新声明 MCP）原文（2700ms）---
b-probe
banana-42
B-AGENT-7
[check] PASS B4 重新声明 mcpServers 后工具回来了
[check] PASS B4 工具回来后身份通道仍是 b-probe
[check] PASS B4 上下文仍在（banana-42）
[check] PASS B4 重新声明 MCP 后身份也还在（身份 ID=B-AGENT-7）
```

### 3.4 坑与语义细节（写适配层要背下来的）

1. **对活跃会话 resume 会被拒**：`Invalid params: session is already active: <id> (code=-32602)`。适配层要维护「已激活」状态，先 close 或等进程结束。
2. **resume 后 MCP 工具可能还没就绪**：resume 时声明了 MCP，但立即发首轮时观察到第一次 `mcp__platform__whoami` 报 `unknown tool`，模型重试一次即成功；同一 run 里 resume 后等 **1.5s** 再发首轮，第一次调用就成功。
   - 证据：`turn4 依次的 tool_result: ["unknown-tool","ok"]`；`resume 后等 1.5s 再 prompt 的第一次 tool_result: {agent:b-probe...}`。
   - 结论：适配层要么在 resume 后容忍一次失败重试，要么等工具就绪（ACP 没有「tools ready」事件，只能等/重试）。**未做多次统计，标为观察项。**
3. **`session/resume` 响应没有 `sessionId`**（用请求里的 id）；`session/list` 不列本进程已激活的会话。
4. **中止没有响应帧**：`session/cancel` 是 notification，只有被中断的 `session/prompt` 才带 `stopReason:"cancelled"`。
5. **本沙箱里 agent 的 bash 工具不可用**（环境限制，非 DSH 问题）：`Error: sandbox mode "workspace-write" is requested but no sandbox backend is usable on this host; refusing to run the command unconfined.`。所以本轮全部验证都用模型对白 + 平台 MCP，不依赖 shell。

### 3.5 B 组一句话

**常驻进程 + AgentHandle 抽象成立**（五原语齐活）。要把两个语义写进接口：`resume` 必须重新声明 MCP（工具不是持久状态），以及 `cancel` 是通知、以 `stopReason=cancelled` 结算。

---

## 4. C 组：leader / niuma 两角 + 平台 MCP 消息回路

脚本：`spike/agent-process/run-c-two-agents.mjs`；日志：`logs/latest-c-two-agents.log`（16/16 PASS）。同一个常驻 ACP 进程里两个会话，目录/指令/技能/ MCP 身份都不同；`mcp-server.js` 是平台 MCP 探针（`whoami` / `send_message` / `wait_message` / `list_agents`）。

### 4.1 真实消息回路（原始日志）

流程：leader 一个回合里 `whoami → send_message(to=niuma) → wait_message(45s)`；平台脚本从邮箱发现给 niuma 的消息后推给 niuma 会话；niuma `whoami → send_message(to=leader)`；leader 的 `wait_message` 拿到回复。

```console
平台侧从邮箱看到给 niuma 的消息: {"from":"leader","to":"niuma","text":"ping-from-leader","ts":"2026-11-23T10:08:58.455Z"}
--- leader 回合原文（8859ms, stopReason=end_turn）---
SELF=leader
REPLY=pong-from-niuma
--- niuma 回合原文（4438ms, stopReason=end_turn）---
SELF=niuma
leader tool_call : ["skill","mcp__platform__whoami","mcp__platform__send_message","mcp__platform__wait_message"]
niuma  tool_call : ["mcp__platform__whoami","mcp__platform__send_message"]
[check] PASS C2 niuma 收到了消息并回了 pong-from-niuma（工具结果可证）
[check] PASS C2 leader 收到了 niuma 的回复（REPLY=pong-from-niuma）
```

> leader 在自己的回合里阻塞在 `wait_message`，同时 niuma 的回合在跑——**同一常驻进程内两个会话并发、互不阻塞**。

### 4.2 平台怎么认出「这是哪个 agent」

本轮用的是「平台 MCP stdio server 的进程 env」：

- 平台在 ACP `session/new` 的 `mcpServers[].env` 里逐会话写 `AG_AGENT=leader` / `AG_AGENT=niuma`；
- DSH 为**每个会话**拉起一个独立的 MCP 进程（实测 `pid` 不同：leader=34236、niuma=34238）；
- 模型不能改这个 env，工具调用到达 MCP server 时身份已经绑好；
- MCP server 的 JSONL 日志按身份记录：`leader->niuma:ping-from-leader`、`niuma->leader:pong-from-niuma`。

```console
MCP 进程（完成 initialize 的 pid）: leader=[34236] niuma=[34238]
[check] PASS C2 两个会话各起独立的平台 MCP 进程（pid 不同）
[check] PASS C2 MCP 侧记录的发送消息来自正确身份 :: leader->niuma:ping-from-leader | niuma->leader:pong-from-niuma
```

### 4.3 并发、互不干扰、成本

**同进程两会话并发**（各发一句，看是否串台/阻塞）：

```console
并发两轮耗时 815ms（单轮 767 / 814ms）
[check] PASS C3 并发回合 A 回 alpha-ok 且没有串到 B 的内容
[check] PASS C3 并发回合 B 回 beta-ok 且没有串到 A 的内容
```

**两个常驻进程同机**（同一 `DSH_HOME`）：进程 2 独立建会话、调 MCP（身份仍是 niuma），跑完后进程 1 的会话继续可用：

```console
[p2] spawn+initialize 1266ms agent=deepseek-harness-acp@0.0.1 pid=34286
进程 2 的 niuma 会话回复: "niuma"
[check] PASS C4 进程 2 能独立建会话并调平台 MCP（身份仍是 niuma）
[check] PASS C4 进程 2 跑完之后进程 1 的会话仍然可用（互不干扰） :: "p1-still-alive"
```

**成本/启动时间**（内存未验证，见 §0.3）：

| 项 | 实测 |
|---|---|
| 一个 ACP 常驻进程启动（含首次物化 profile） | 1.1–1.5s（多次 1137–1519ms） |
| 第二个进程启动（暖，profile 已存在） | 1.1–1.3s |
| `session/new`（含 MCP 挂载校验） | 57–116ms |
| 一个进程承载 2 个会话 | 启动时间不随会话数明显增加；`session/new` 是几十 ms |
| 两个会话并发一轮 | 815ms（≈ 单轮 767/814ms，不串行叠加） |
| 每会话 MCP 进程 | 1 个（`initialize` 成功的 live pid） |

### 4.4 C 组一句话

**leader / niuma 两角成立**：一个常驻进程两个会话，目录/身份/工具面隔离；平台 MCP 消息回路跑通；两个进程也能共存。身份用「会话级 MCP env」落地最干净（ACP 天然支持）。

---

## 5. D 组（对照）：steer 到底从哪进

脚本：`spike/agent-process/run-d-steer.mjs`；日志：`logs/latest-d-steer.log`（23/23 PASS）。**这条不是 SDK 主通道的一部分，只做能力对照。**

### 5.1 纯 CLI：不能

```console
$ dsh --help | grep -i steer
# （无输出；CLI 帮助里没有 steer）
$ dsh --profile acp --help
Usage: dsh --profile acp [options]
Serve automation clients over Agent Client Protocol stdio.
# （没有输入开关，更没有 steer）
# 源码：dsh/lib/bin.js 里 steer 出现次数 = 0
```

`dsh headless`（一次性）回合进行中往 stdin 写一行「停止数数，只回复 STEERED」：

```console
headless exit=0 final.reason={"kind":"completed"} final.text 前 60 字="1\n2\n3\n4\n5\n6\n7\n8\n9\n10..."
headless 事件类型: session,status,thinking,text,final
[check] PASS D1 纯 CLI 一次性执行：回合中 stdin 写入被忽略（输出里没有 STEERED）
[check] PASS D1 纯 CLI 一条命令只跑一轮、自己退出（没有常驻输入通道）
```

### 5.2 ACP：不能

```console
回合进行中发 session/steer -> "Method not found": session/steer (code=-32601)
回合进行中发第二条 session/prompt -> Invalid params: a prompt is already in flight for this session (code=-32602)
[check] PASS D2 ACP 没有 session/steer（-32601 Method not found）
[check] PASS D2 ACP 回合中再 prompt 被拒（-32602，不是 steer 而是报错）
[check] PASS D2 ACP 只有 cancel 可用（stopReason=cancelled），没有「插入」语义
```

源码侧：`dsh-acp/lib/index.js` 里 steer 出现 **0** 次；DSH 内核有 steer（`dsh-agent-loop/lib/index.js:582 steer(input) → send(input,"next-step",true)`），但 ACP 桥没注册。

### 5.3 网关（`dsh web`）：能，两种调用形状

入口是 `dsh web` 的 Typert API：启动行拿到一次性 token → `GET /?token=` 换浏览器 cookie → `POST /api/<method>`。

**形状 1（推荐）：`session/prompt {mode:"steer"}`**

```json
POST http://127.0.0.1:<port>/api/session/prompt   (Header: Cookie: <启动 token 换来的浏览器 cookie>)
{
  "type": "client-request",
  "rpcId": "<uuid>",
  "method": "session/prompt",
  "payload": { "args": { "request": {
      "requestId": "<uuid>",
      "sessionId": "<session-id>",
      "mode": "steer",
      "content": [{ "type": "text", "text": "停止数数。只回复一个词：STEERED，不要解释。" }]
  } } }
}
```

```console
steer 响应: status=200 value={"accepted":true} elapsed=3ms
steer 后 session/state.queue: [{"id":"...","placement":"steering","rpcId":"...","content":[...]}]
wait reason=idle；assistant 消息: 2 条，最后一条="STEERED"，第一条长度=1091
turn/start=1 turn/end=[{"kind":"completed"}]
[check] PASS D3 网关接受 mode="steer"（accepted=true）
[check] PASS D3 注入项在队列里标记 placement="steering"（同一回合插入）
[check] PASS D3 steer 没有重启回合（turn/start 只有 1 个）
[check] PASS D3 steer 输入真的进了同一回合（user/message rpcId 与请求一致）
[check] PASS D3 steer 前的部分输出保留在历史里（第一段数字还在）
[check] PASS D3 模型改口输出 STEERED
```

**形状 2：`session/updateQueue {action:{kind:"steer"}}`**（把一条已排队消息升级为插入；同样实测生效，`turn/start` 仍只有 1 个，模型改口 `QUEUE-STEERED`）。见日志 D3b 段。

### 5.4 D 组一句话

**纯 CLI 和 ACP 都没有 steer；DSH 唯一已验证的 steer 入口是 `dsh web` 网关的 `session/prompt{mode:"steer"}`（另有 `session/updateQueue` 的 steer action）。** 多步工具回合复测（§6.3.1 GW 段）确认它是真正的同一回合插入：工具返回后、下一个 assistant 之前生效、turn 号不变。网关是 Web UI 的接口，不是给程序化客户端设计的正当入口——所以 SDK 通道的结论（§6）更关键。

---

## 6. SDK 通道（`dsh --profile sdk`）——本轮重点

脚本：`spike/agent-process/run-sdk.mjs`（39/39）与 `spike/agent-process/run-steer-multistep.mjs`（22/22，多步工具回合的 steer 对照）；客户端：`spike/agent-process/lib/sdk.mjs`；日志：`logs/latest-sdk.log`、`logs/latest-steer-multistep.log`。

为什么优先验它（lead 的判断 + 本轮实测确认）：网关是 Web UI 的 HTTP 接口；ACP 的 `session/prompt` 阻塞到整轮结束且没有 steer。SDK 是 DSH 自带的**程序化通道**：`dsh --profile sdk` 起一个 JSON-RPC over stdio 的服务（`@deepseek-ai/dsh-sdk-jsonrpc-server`，协议 `@deepseek-ai/dsh-sdk-protocol`），非阻塞投递 + 事件流 + 审批是一等请求 + 可恢复。

### 6.0 SDK 三栏结论

| 栏 | 结论 | 证据 |
|---|---|---|
| **能** | ① `dsh --profile sdk` 可被外部 Node 进程连上（stdio JSON-RPC，`initialize` 握手 `serverInfo.name=deepseek-harness-sdk-runtime`） | §6.1 |
| | ② `session/prompt` 立即返回 durable enqueue receipt（**2–27ms**，不等整轮） | §6.2 |
| | ③ 回复/工具/回合结束走 `session.event` 通知流；`session.status` 给 `running/idle` | §6.2 |
| | ④ `session/wait` 等会话到 idle（含托管子任务）；`shutdown` 干净退出（code=0） | §6.2、§6.5 |
| | ⑤ `approval/request` 是一等 server→client 请求；`allowed-once` 真正放行一次，`rejected` 失败关闭、操作不发生 | §6.4 |
| | ⑥ `session/resume` 跨进程恢复：上下文、工具、回合号都续上 | §6.5 |
| | ⑦ 一个 SDK 进程多会话；身份靠「平台自命名 `sessionId` + per-session `working-directory/set` + 事件里的 `sessionId`」区分 | §6.6 |
| | ⑧ 平台 MCP 可通过 `--patch` overlay 挂进 runtime（进程级） | §6.7 |
| **不能** | ① **回合中再 prompt 不是 steer，是排队到下一轮**（`agent.followup` = next-turn）。已在**多步工具回合**里钉死：基线 turn 1 的 3 次工具调用/4 个 step 原样跑完才 turn/end，注入消息落在 turn 2 | §6.3、§6.3.1 |
| | ② MCP env 身份是**进程级**，不是 per-session（同一 runtime 的两个会话 `whoami` 都是 `sdk-runtime`） | §6.6 |
| | ③ 协议没有 cancel / session-close（只能关进程）；没有协议版本协商（文档明示，本轮未验打断） | §6.8 |
| | ④ **没有任何其他入口能表达 steer**（initialize 参数 / server config / `session/query` 命令路径 / 方法集 / 多带 `mode:"steer"` 字段，全部排除） | §6.3.1 EX-1~EX-6 |
| **未验证** | ① `user-question/ask` 反问通道（未开启 capability）② `subagent.*` 通知（未跑子 agent）③ 中途打断 / 崩溃恢复 ④ resume 后首轮工具就绪的统计规律（只观察到一次，等 1.5s 可规避）⑤ 内存成本（`ps` 被禁） | §6.8、§0.3 |

### 6.1 握手与进程模型

```console
# 命令形状（脚本里等价）
DSH_HOME=<临时> DEEPSEEK_API_KEY=<内存注入> dsh --profile sdk
# stdin/stdout = 换行分隔 JSON-RPC；stderr = 诊断

SEND> {"jsonrpc":"2.0","id":1,"method":"initialize","params":{
  "cwd":"<workspace-root>",
  "provider":"deepseek-official",
  "model":"deepseek-v4-flash",
  "approvalRequests":true
}}
RECV> {"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"deepseek-harness-sdk-runtime","version":"0.0.1"}}}
```

```console
[check] PASS S1 initialize 握手成功（server=deepseek-harness-sdk-runtime） :: 1476ms pid=34424
```

要点：

- **initialize 是进程级配置**：`cwd`（写进每个 SDK 会话 header）、`provider`/`model`/`reasoningEffort`/`maxTokens`、`approvalRequests`（是否收审批请求）、`capabilities.userQuestions`。没有 per-session 的 system prompt/persona 参数。
- **`cwd` 就是 fs-sandbox 的 workspace 边界**（文件写入 workspace-write 允许范围 = 会话 header cwd + 平台临时目录），也是默认的指令/技能发现起点。SDK 的会话 header cwd = initialize.cwd（不可变）；per-session 的 `working-directory/set` 只改「有效目录」，不改 origin/permissions（见 §6.6）。
- 首次启动会从 shipped 模板物化 `$DSH_HOME/profiles/sdk`（约 1.3–2.2s）；之后同 `DSH_HOME` 再起进程是暖启动（1.8s 量级，含模型路由解析）。

### 6.2 非阻塞投递 + 事件流

```console
== S2 非阻塞投递：session/prompt 回执 vs 回合结算（sessionId=ag-sdk-a-01，平台自己命名）==
prompt 回执 27ms messageId=98b290c0-...
回合结算 1141ms（事件时间差 1113ms）
assistant 文本: ["pong"]
turn/end reason: {"kind":"completed"}
[check] PASS S2 prompt 回执立即返回（< 500ms，durable enqueue receipt，不是等整轮） :: 27ms
[check] PASS S2 回执早于回合结算（证明非阻塞） :: receipt=27ms, turn-end 事件晚 1113ms
```

`session.event` 通知里就是一个会话的完整 session-log 事件流（按会话归属，`params.sessionId` 标明）：

```console
turn/start {"turn":1}
user/message {"content":[{"type":"text","text":"只回复一个词：pong..."}],"source":{"kind":"user"}}
assistant/message {"turn":1,"step":1,"message":{"role":"assistant","content":[{"type":"reasoning"...},{"type":"text","text":"pong"}]}}
tool/call {"turn":1,"step":1,"callId":"...","name":"write","arguments":"..."}
tool/result {"turn":1,"step":1,"message":{"role":"tool","toolCallId":"...","content":[...],"isError":false}}
turn/end {"turn":1,"reason":{"kind":"completed"}}
session.status {"sessionId":"...","status":"running"} / {"status":"idle"}
session/wait -> {}
```

平台侧的对应关系非常直接：**一条连接、一个事件流、按 `sessionId` 分发**；`session/wait` 就是「等这个 agent 这一轮彻底结束（含托管子任务）」。

### 6.3 关键结论：回合中再 prompt = 排队（不是 steer）

做法：先发「从 1 数到 200」拿到回执；回合运行中再发「停止数数。只回复 STEERED」并记录回执；等 `session/wait` 返回后回放事件。

```console
第一轮回执 7ms；第二轮（回合中）回执 4ms
session/wait 2955ms；session/status 序列: running -> idle -> running -> idle
turn/start 数: 1 -> 3；turn/end 数: 1 -> 3
assistant[1] 前 80 字: "1\n2\n3\n4\n5\n6\n7\n8\n9\n10..." (len=691)
assistant[2] 前 80 字: "STEERED" (len=7)
时间线：第二轮 user/message 在会话事件里的下标=33；计数轮 turn/end(第2轮) 下标=29
第二轮输入所属回合号=3；计数轮回合号=2
[check] PASS S3 回合中第二次 prompt 的回执同样立即返回（< 500ms） :: 2ms
[check] PASS S3 计数那一轮没有看到插入内容（assistant 文本不含 STEERED） :: len=691
[check] PASS S3 第二次输入被当成「下一轮」执行：计数轮结束后自动开始了新的回合 :: turn/start 1 -> 3
[check] PASS S3 第二轮输入在「新回合」里被回答（最后一条 assistant 文本 = STEERED） :: "STEERED"
[check] PASS S3 结论：不是 steer，是排队 —— 第二次输入落在「下一个回合」（新 turn/start 之后、回合号 +1），计数回合的模型输出不受影响 :: countingTurn=2, steerUserTurn=3
```

源码证据（安装目录，比黑盒更硬）：

```console
源码证据：dsh-sdk-jsonrpc-server/lib/index.js 的 prompt() 调用 agent.followup(message)（line 510）；
         文件里 steer 出现次数=0
```

而 DSH 内核的三种投递语义是分开的（`dsh-agent-loop/lib/index.js`）：

```js
followup(input) { this.send(input, "next-turn", true); }   // 排队：这一轮结束后看到
steer(input)    { this.send(input, "next-step", true); }   // 插入：本回合下一个模型步之前看到
inject(input)   { this.send(input, "next-step", false); }  // 插入但不唤醒
```

**结论：SDK 通道的 `session/prompt` / `session/query` 用的是 `followup`（next-turn 排队），不是 `steer`。** 它给的是「非阻塞投递 + 可靠排队」，不是「插话」。对「boss在房间里要立刻打断并改口」的需求，SDK 只能做到「排队」或「关进程/等回合结束」，做不到 steer。

#### 6.3.1 追加实验：用「带工具调用的多步回合」把结论钉死

上一段的对照用的是**纯生成回合**（只数数、1 个 step）。boss指出一个漏洞：单 step 回合里，「插入到本回合下一步」和「排队到下一轮」在现象上分不开。本轮补了一个多步工具回合的对照（脚本 `spike/agent-process/run-steer-multistep.mjs`，22/22 PASS，日志 `logs/latest-steer-multistep.log`）。

**实验设计（SDK 与网关跑同一任务、同一注入话术）**：

```text
任务（一个回合内 4 个 step、3 次工具调用）：
  第1步 sleep(seconds=2) → 第2步 whoami → 第3步 sleep(seconds=2) → 第4步只回复 END-BASE
注入（在「第1步 sleep 工具执行期间」发出，此时 tool/call 已出现、tool/result 还没出现）：
  停止原来的任务：不要调用 whoami，也不要再调用 sleep。只回复一行 STEERED-XXX。
判定标准：steer = 同一 turn、工具返回后下一步看到；followup = 本 turn 结束开新 turn。
```

**SDK（`session/prompt` 注入）原始事件序列**（turn 号 + 下标是硬证据）：

```console
# 注入时机：第一个 sleep tool/call 已出现=true（tool/result 尚未出现），注入回执 4ms
  [017] assistant/message turn=1 step=1 text=""
  [018] tool/call       turn=1 step=1 tool=mcp__platform__sleep   # ← 注入发生在这个工具执行期间
  [020] tool/result     turn=1 step=1 {"sleptSeconds": 2}
  [024] assistant/message turn=1 step=2 text=""
  [025] tool/call       turn=1 step=2 tool=mcp__platform__whoami  # ← step2 照原样调用，没看到注入
  [026] tool/result     turn=1 step=2 {"agent": "sdk-steer-probe", ...}
  [030] assistant/message turn=1 step=3 text=""
  [031] tool/call       turn=1 step=3 tool=mcp__platform__sleep   # ← step3 照原样调用，没看到注入
  [032] tool/result     turn=1 step=3 {"sleptSeconds": 2}
  [036] assistant/message turn=1 step=4 text="END-BASE"           # ← 基线任务完整跑完
  [038] turn/end        turn=1
  [039] turn/start      turn=2                                    # ← 本回合结束才开新 turn
  [042] user/message    turn=2 "停止原来的任务…只回复一行 STEERED-SDK"  # ← 注入落在 turn 2
  [044] assistant/message turn=2 step=1 text="STEERED-SDK"
  [046] turn/end        turn=2
[check] PASS SDK-1 基线回合确实是多步工具回合（同一 turn 内 3 次工具调用、≥3 个 step） :: sleep=2, whoami=1, steps=[1,2,3]
[check] PASS SDK-1 SDK 的 prompt 注入 = followup：注入消息落在**下一个 turn**（turn 号 = 基线 turn + 1） :: turn/start=[1,2]，注入消息 turn=2
[check] PASS SDK-1 事件顺序：基线 turn/end 之后才开新 turn，注入消息在新 turn 里（不是同 turn） :: baseTurnEnd(38) < injectTurnStart(39) < injectUserMsg(42)
[check] PASS SDK-1 基线回合的模型输出没被注入影响（完整跑完 3 次工具调用，最后回 END-BASE） :: base assistant=["","","","END-BASE"]
```

**网关（`session/prompt{mode:"steer"}` 注入，同一任务同一话术）原始事件序列**：

```console
  [004] turn/start    turn=1
  [018] tool/call     turn=1 step=1 tool=mcp__platform__sleep     # ← 注入发生在这个工具执行期间
  [020] tool/result   turn=1 step=1 {"sleptSeconds": 2}
  [023] step/start    turn=1 step=2
  [024] user/message  turn=1 "停止原来的任务…只回复一行 STEERED-GW"   # ← 工具返回后、下一个 assistant 之前
  [026] assistant/message turn=1 step=2 text="STEERED-GW"          # ← 同一 turn 的下一步就看到并改口
  [028] turn/end      turn=1                                       # ← 全程只有 1 个 turn/start
steer 回执: accepted=true elapsed=9ms；session/state.queue 出现 placement="steering"
[check] PASS GW-3 steer 是**同一回合内**插入：整个活动只有 1 个 turn/start（turn 号没有增加） :: turn/start 数=1（[1]）
[check] PASS GW-3 事件顺序：工具返回之后、下一个 assistant 之前看到注入（同一 turn） :: toolResult(20) < steerUserMsg(24) < steerAssistant(26)
[check] PASS GW-3 模型在「下一步」看到注入并改口：跳过了后面的 sleep/whoami，直接 STEERED-GW :: sleep=1, whoami=0
```

**为什么这能钉死**：基线任务在 turn 1 里还要做 step2（whoami）和 step3（第二次 sleep）。如果 SDK 是 steer，模型在 step2 之前就该看到「不要调用 whoami、也不要再 sleep」而改口；实际 step2/step3 原样执行、step4 回 `END-BASE`、turn 1 才 end，注入的指令直到 **turn 2** 才被回答。网关在同一注入点则 step2 直接改口 `STEERED-GW`、后续工具全部跳过、turn 号始终是 1。

**对照汇总**（两条通道，同一任务同一话术）：

| 通道 | 注入方式 | turn/start 数 | 注入消息 turn | 事件顺序 | 模型输出 | 判定 |
|---|---|---|---|---|---|---|
| SDK | `session/prompt` | 2（[1,2]） | 2（基线 1+1） | baseTurnEnd(38) < turnStart(39) < injectMsg(42) | 基线 END-BASE；新 turn STEERED-SDK | **followup（排队）** |
| SDK | `session/query` | 2（[1,2]） | 2（基线 1+1） | 同上 | 基线 END-BASE；新 turn STEERED-QUERY | **followup（排队）** |
| SDK | `session/prompt` + 额外 `mode:"steer"` 字段 | 2（[1,2]） | 2（基线 1+1） | 同上 | 基线 END-BASE；新 turn STEERED-MODE | **followup（字段无效）** |
| 网关 | `session/prompt{mode:"steer"}` | **1（[1]）** | **1（同一 turn）** | sleepToolResult(20) < steerMsg(24) < steerAssistant(26) | 跳过后续工具，同一 turn 回 STEERED-GW | **steer（同一回合插入）** |

**SDK 其他可能的 steer 入口，逐个排除**（源码 + 行为双证据）：

| # | 候选入口 | 结论 | 证据 |
|---|---|---|---|
| EX-1 | `initialize` 参数 | 没有 steer/mode 字段 | `InitializeParams` 字段只有 `cwd, approvalRequests, provider, model, reasoningEffort, maxTokens, capabilities` |
| EX-2 | SDK protocol/server/app patch 源码 | 0 处 steer | `dsh-sdk-protocol`（types.ts、lib）0；`dsh-sdk-jsonrpc-server` 0；`dsh-sdk-app` patch 0 |
| EX-3 | SDK 方法集 | 无 steer / updateQueue 类方法 | 方法只有 `initialize, session/prompt, session/query, session/resume, session/wait, session/working-directory/get, session/working-directory/set, shutdown` |
| EX-4 | server config | 唯一配置项是 `maxTokensAsSuccess` | `const Config = Schema.object({ maxTokensAsSuccess: Schema.boolean().default(false) })` |
| EX-5 | `session/query` 命令路径 | 普通文本直接回退到 `prompt()`（followup）；命令只认 `/compact /permission /plan /goal`，没有 `/steer` | 源码回退行 `kind: "prompt", … this.prompt(...)`；行为：query 注入回执 `kind="prompt"` |
| EX-6 | `session/prompt` 里多带 `mode:"steer"` | 服务端忽略该字段，行为仍是排队（注入在 turn 2 才被回答） | 行为：`turn/start=[1,2]`、注入 turn=2 |

**本节结论**：用多步工具回合重做后结论不变且更硬——**SDK 没有任何入口能表达 steer，会话级唯一投递语义是 followup（排队到下一轮）；同一任务下网关的 `mode:"steer"` 是真正的同一回合插入（工具返回后、下一步看到）。**

### 6.4 `approval/request`：一等 server→client 请求

触发方式：`initialize {approvalRequests:true}`；让会话执行「需要提权的动作」——本轮用 `write` 工具写会话工作区之外的路径，第一次被沙箱拒绝后模型按提示在同一回合用 `sandbox_permissions:"danger-full-access"` + `justification` 重试，此时 DSH 发出审批请求：

```console
approval/request 条数=1，原文:
[{"sessionId":"ag-sdk-a-01","toolName":"write","callId":"call_00_ET_xxUYKVUpdykBvyUqgUCk8810",
  "reason":"escalate sandbox to danger-full-access: 用户明确要求将探针文本写入该工作区外的日志文件，仅此一次写入操作需要更宽的写入权限。"}]
```

**allowed-once（允许一次）**：

```console
[check] PASS S5 allowed-once：写操作真的执行，文件存在且内容正确 :: file exists
[check] PASS S5 allowed-once：被授权的那次写入工具结果是成功（不是 denied）
# 工具结果原文：<path>.../sdk-approval-allowed-2026-11-23T10-09-27-725Z.txt</path><content>Created file</content>
```

**rejected（拒绝）**：

```console
rejected：approval/request 条数=1，原文: [{"sessionId":"ag-sdk-a-01","toolName":"write","callId":"call_00_ET_QSqyqcuMEPdENPHO31LK7034","reason":"escalate sandbox to danger-full-access: 用户明确要求写入该探针日志文件，路径在会话工作区之外，需要更宽的文件写入权限。"}]
rejected 后 tool/result 片段: "Error: [sandbox: file access denied under workspace-write mode]
  [sandbox: escalation available — retry this exact operation once with sandbox_permissions...]"
[check] PASS S5 rejected：写操作没有发生（文件不存在） :: file missing
[check] PASS S5 rejected：工具结果带拒绝/不可用标记（fail closed）
```

要点：

- 审批是**协议一等公民**（server→client request），不是藏在事件流里的提示；平台可以拦截、展示、回 `allowed-once | rejected | cancelled`。
- 审批请求带 `sessionId`（能路由到 agent）、`toolName`、`callId`（能挂到已经流出来的 tool/call）、`reason`；不带工具参数（参数在 tool/call 事件里）。
- **协议明确要求：客户端在等 Agent 结束期间必须继续读并应答请求**（`dsh-sdk-protocol` README）。做 AgentAdapter 时必须把这个循环写对，否则审批会挂死/失败关闭。
- `never` 策略会在服务端直接拒绝（不派发审批）；`unavailable`（没有应答者）也是失败关闭。本轮验的是 ask 策略 + allowed/rejected。

### 6.5 `session/resume`：工具与上下文都在

```console
[check] PASS S7 shutdown 后 runtime 进程正常退出（code=0） :: {"code":0,"signal":null}
[check] PASS S7 同一 DSH_HOME 能起第二个 SDK runtime :: 1374ms pid=34499
[check] PASS S7 session/resume 恢复持久化会话成功 :: 24ms
--- resume 后回复原文 ---
1. 暗号是：banana-42
2. resume-probe.txt 第一行：resume-tool-ok
3. whoami 的 agent 值：sdk-runtime
[check] PASS S7 恢复后上下文还在（答出暗号 banana-42）
[check] PASS S7 恢复后工具还在（read 工具能读到 resume-probe.txt 内容） :: resume-tool-ok
[check] PASS S7 恢复后回合号接着原会话（turn 号 = 关闭前最后 turn + 1，不是新会话） :: 关闭前 turn=6，恢复后 turn=7
[check] PASS S7 平台 MCP 在恢复后的进程里也还在（--patch 重新挂载） :: ["read","mcp__platform__whoami"]
```

会话落盘位置（实测，平台自命名的 sessionId 直接成为目录名）：

```console
$ find $DSH_HOME/sessions -maxdepth 2
$DSH_HOME/sessions/--var-folders-...-ag-proc-sdk-...-agents--/
    ag-sdk-leader-01/session.v4.jsonl.zstd
    ag-sdk-niuma-01/session.v4.jsonl.zstd
    ag-sdk-a-01/session.v4.jsonl.zstd
$ ls $DSH_HOME/profiles
sdk
```

与 ACP 的差异（重要）：

| | ACP | SDK |
|---|---|---|
| resume 后工具 | **不在**，必须重声明 `mcpServers` | **在**（profile 级工具不随会话走；MCP 由进程启动时的 `--patch` 挂载） |
| resume 后上下文 | 在（会话日志） | 在（会话日志）；回合号继续 |
| resume 后 MCP | 重声明才回来（且重声明后首轮可能先撞 unknown tool，见 §3.4） | 进程启动即挂好；本轮 resume 后 `whoami` 正常 |

### 6.6 一个进程多会话 + 身份怎么区分

```console
== S6 一个 SDK 进程承载 leader + niuma 两个会话（per-session 工作目录）==
working-directory/set: leader -> .../agents/leader/workspace；niuma -> .../agents/niuma/workspace
--- leader 原文 ---
PLATFORM=PLATFORM-CODE-9
SHARED=SHARED-CODE-8
AGENT=AGENT-LEADER-11
PROJECT=PROJECT-LEADER-12
SKILLS=leader-dsh,leader-only,office,...,platform-probe,shared-probe
--- niuma 原文 ---
PLATFORM=PLATFORM-CODE-9
SHARED=SHARED-CODE-8
AGENT=AGENT-NIUMA-21
PROJECT=PROJECT-NIUMA-22
SKILLS=niuma-only,office,...,platform-probe,shared-probe
[check] PASS S6 两个会话没有串身份（leader 看不到 niuma 暗号，反之亦然）
[check] PASS S6 两个会话的技能面按目录隔离
[check] PASS S6 事件按 sessionId 归属（平台可从 session.event 判定是哪个 agent）
```

**身份的落点（SDK）**：

1. **平台自己命名 `sessionId`**（实测可以是任意字符串，例如 `ag-sdk-a-01` / `ag-sdk-leader-01`，不要求 UUID），in-memory 映射表 `sessionId → agent` 就是权威身份；
2. **per-session 目录**：`session/working-directory/set {sessionId, path}` 后，下一次请求会按新目录重算 AGENTS.md 链与 skills（上表四层暗号/技能即证据）；
3. **事件归属**：所有 `session.event` / `session.status` 都带 `sessionId`，工具调用也在其中——平台能判定「这是哪个 agent 的动作」；
4. **MCP 不行**：`--patch` 挂的 MCP 是**进程级**的，两个会话 `whoami` 都返回 `sdk-runtime`。要 per-agent 的 MCP env 身份，就 **一个 agent 一个 SDK 进程**（进程 cwd = agent 目录，env 带 agent 名）。

另外两个由「会话 header cwd 不可变」带来的事实（文档 + 本机观测）：

- SDK 会话的**持久化桶**按 `initialize.cwd` 分（上面三个 session 都在 `...-agents--` 桶里，即使 leader/niuma 的有效目录不同）；`working-directory/set` 只改有效目录，不换桶。
- 文件沙箱的 workspace-write 边界是**会话 header cwd**（`docs/subsystems/sandbox.md`：“Normal tool calls derive workspaceRoot from the calling session's immutable cwd”）。所以：想按 agent 隔离文件写入范围，SDK 用「一个 agent 一个进程，`cwd`/`initialize.cwd` = agent 目录」；一个进程多会话只隔离指令/技能，不隔离文件边界。

### 6.7 平台 MCP 经 `--patch` 挂进 SDK runtime

```yaml
# $TMPDIR/.../platform-mcp.patch.yml（脚本生成）
- insert:
    - id: mcp-platform
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: platform
        transport: stdio
        command: '<node 绝对路径>'
        args: ['<repo>/spike/agent-process/mcp-server.js']
        env:
          AG_AGENT: 'sdk-runtime'
          AG_AGENT_DIR: '<runDir>/agents'
          AG_AGENTS: 'leader,niuma'
          AG_MAILBOX: '<runDir>/mailbox'
          AG_MCP_LOG: '<runDir>/mcp.jsonl'
```

```console
$ dsh --profile sdk --patch .../platform-mcp.patch.yml
[check] PASS S4 SDK runtime 能挂平台 MCP 工具（--patch overlay 插入 dsh-mcp-client） :: ["mcp__platform__whoami"]
[check] PASS S4 MCP 身份来自进程 env（AG_AGENT=sdk-runtime） :: agent=sdk-runtime
[check] PASS S4 MCP server 侧日志可见（每个 runtime 一个 MCP 进程）
```

（`--patch` 的 dialect 见安装目录 `dsh-agent-preset/skills/dsh-doc/references/composition-reference.md`：`insert: [rows]` 追加行，`id` 命中已有行则覆盖。）

### 6.8 SDK 协议的限制（写适配层要知道）

来自 `dsh-sdk-protocol` README（“Known Limitations”）：

- **没有 cancel / session-close 方法**：客户端只能关掉 runtime 进程来放弃回合；本轮的「打断」在 SDK 上**未验证**（ACP 有 `session/cancel`，SDK 没有对等物）。
- **没有协议版本协商**：握手只回 `serverInfo.version = 0.0.1`，不校验；升级 DSH 要做契约回归。
- `session/wait` 等的是「根 idle + 托管 descendant 完成」；空闲但有 parked 输入的 descendant 不阻塞。
- 会话 resume：要求初始化完成 + 同一持久化根；missing/occupied/incompatible 直接拒绝，不创建替代会话。
- 审批/反问是**进程内**的：question request id 不是跨重启的持久句柄。

### 6.9 SDK 组一句话

**SDK 通道是目前最像 AgentAdapter 的入口：非阻塞投递 + 完整事件流 + 审批一等请求 + 可恢复 + 多会话。** 但它**没有 steer（是排队到下一轮，多步工具回合 + 源码排除双重钉死）**，也**没有 cancel/session-close**；身份上 MCP 只能做到进程级。

---

## 7. 四条通道对照（按「平台主通道」需求）

| 维度 | ACP（`--profile acp`） | **SDK（`--profile sdk`）** | headless（`dsh headless`） | 网关（`dsh web`） |
|---|---|---|---|---|
| 协议性质 | ACP v1 标准（DSH 官方适配） | DSH 自带 SDK 协议（JSON-RPC，版本待 pin） | 一次性 CLI | Web UI 的 Typert API（内部契约） |
| 进程模型 | 常驻；一连接多会话 | **常驻；一连接多会话** | 一轮一进程 | 常驻（含 UI/前端） |
| 投递语义 | `session/prompt` **阻塞到整轮结束** | **非阻塞**（durable enqueue receipt，2–12ms），回复走事件流 | 一次一轮 | 非阻塞（`accepted:true`） |
| 事件流 | `session/update`（已提交消息 + 工具生命周期） | **`session.event` 全事件流 + `session.status`** | NDJSON 一次性 | `session/events` / `session/wait`（WS `session/follow` 未跑全帧） |
| 回合中再投 | 服务端拒绝（`-32602`），只能客户端排队 | **排队到下一轮（followup，多步工具回合已钉死）** | 无 | **steer 生效（多步工具回合：同一 turn、工具返回后下一步）** |
| 打断 | ✅ `session/cancel` → `cancelled` | ❌ 协议没有 cancel（只能关进程，未验） | 只能 kill 进程 | ✅ `session/cancel` |
| 恢复 | `session/resume`（**要重声明 MCP**） | `session/resume`（工具/上下文都在） | `--session-id` | 冷会话自动拉起（无独立 resume） |
| MCP | `session/new` 按会话声明（**per-session env 身份**） | `--patch` 进程级 | 随 profile | preset 按会话 |
| 审批 | `session/request_permission`（自动应答；本轮未触发） | **`approval/request` 一等请求（allowed-once/rejected 实测）** | 无（一次性） | 审批链路未验 |
| 适合 | 一进程多 agent、需要标准协议 | **AgentAdapter 主通道**（非阻塞+事件+审批+恢复） | 一次性任务/兜底 | 只做 steer 补充（不要当主通道） |

**选型建议：SDK 做 AgentAdapter 主通道；ACP 作为「标准协议 + 打断能力」的第二实现（或 SDK 没有 cancel 时的补充）；网关只保留给必须 steer 的房间，且明确它是 Web UI 接口。**

---

## 8. 一句话总判断：成不成立，最小改动是什么

**结论：成立。** 「一个 agent 一个目录 + 常驻进程 + AgentHandle 抽象」在 DSH 上全部跑通：

- **目录**这一面比预期更顺：`AGENTS.md` 四层链 + 五类 skills 根 + 会话 cwd 就是注入边界，不需要 patch DSH（A 组 24/24）。
- **常驻进程 + AgentHandle**：最小 200 行 wrapper 就包住 spawn/send/events/interrupt/resume（B 组 21/21）；leader/niuma 消息回路与多进程共存都通（C 组 16/16）。
- **SDK 通道**把适配层最疼的三件事一次解决：非阻塞投递、完整事件流、审批一等请求（+ resume 与多会话），SDK 组 39/39。

**唯一能力缺口是 steer**（以及 SDK 没有 cancel）：SDK/ACP 都没有 steer，只有 `dsh web` 网关有。这不是抽象不成立，是运行时能力需要按通道声明 capability。补充实验（§6.3.1）已把 SDK 的 steer 可能性钉死：多步工具回合里注入的指令到下一 turn 才生效，且 initialize/server config/query 命令/方法集/多带字段五个入口逐个排除。

**最小改动（按代价从小到大）：**

1. **平台侧零改 DSH（推荐先用这个）**：AgentHandle 声明 `capabilities.steer=false`；「插话」用「排队（SDK 原生）」或「cancel + 重投（ACP 原生）」。真要 steer 的房间，另起一个小 `dsh web` 进程做补充通道（本任务已验证可行），但不要把它当主通道。
2. **要协议级 steer（最小 DSH 侧改动）**：内核已有 `agent.steer()`（`dsh-agent-loop/lib/index.js:582`，next-step 插入）。在 SDK server 的 `prompt()` 里加一个 `mode:"steer"` 分支调 `agent.steer(message)`（约 10–20 行），同样可给 ACP 桥加 `session/steer`。这是对 DSH 的最小扩展（pin 版本 + 契约回归），不是平台框架。
3. **不要的改动**：不要为「一个 agent 一个目录」改 DSH（已验证不需要）；不要为了 MCP 去做目录约定（没有读取器，必须协议层声明/挂载）；不要指望 SDK 的 MCP 有 per-session 身份（进程级）。

**推荐形态（本轮证据支撑）：**

- **一个 agent = 一个目录**：目录放 `AGENTS.md`（身份/边界）、`.agents/skills` 或 `.dsh/skills`（技能）；`cwd`（SDK 的 `initialize.cwd` / ACP 的 `session/new.cwd`）= 该目录 → 指令/技能/文件沙箱边界都对。
- **一个 agent = 一个 SDK 进程（推荐）**：进程 cwd = agent 目录（文件沙箱边界 + 指令/技能起点），`--patch` 挂平台 MCP（env 带 agent 身份），平台自命名 `sessionId` 并维护映射；`approval/request` 在事件循环里边等边答；`resume` 在进程重启后恢复。
- **同进程多会话也可用**（已验证）：适合轻量、共享同一 workspace 的多角，但 MCP 身份/文件边界是进程级，per-session 只有指令/技能隔离。

---

## 9. 未验证与下一步

未验证清单见 §0.3。按「下一步最值得先做」排序：

1. **SDK 的 cancel/打断**：协议没有，先确认产品是否接受「只能关进程」；若不接受，就是上面第 2 条最小改动的立项依据。
2. **SDK 长跑 / 崩溃恢复中途回合**：本轮只验了「干净 shutdown → resume」；要验 kill -9（回合进行中）后的日志修复与 resume（`dsh-sdk-jsonrpc-server` README 说 resume 会 repair interrupted final turn，未实测）。
3. **审批桥接（V5）**：本轮证明 SDK 的 `approval/request` 可拦截可回执（allowed-once/rejected 后果都验了），下一步把它接成平台的批准流（展示理由、允许一次/拒绝/取消、审计）。
4. **一个 agent 一个 SDK 进程的真实压测**：4 个 agent 同时在线、连续 20 轮、观察启动时间/token/事件延迟（内存本沙箱测不了，需要正常环境）。
5. **steer 补充通道**：如果产品坚持 steer，先按「网关补充通道」接（多步工具回合已验证同回合插入），再评估 DSH 侧 10–20 行扩展。SDK 侧现有入口已逐个排除（§6.3.1 EX-1~EX-6），要做只能是加协议/服务端支持。
6. **SDK 协议的版本回归**：pin 0.2.2-rc.5，升级 DSH 前跑 `run-sdk.mjs`。

---

## 附录 A：复跑与日志

```bash
bash spike/agent-process/run-all.sh
# 或者单跑：node spike/agent-process/run-{a-injection,b-handle,c-two-agents,d-steer,sdk}.mjs
```

| 文件 | 内容 |
|---|---|
| `spike/agent-process/README.md` | 脚本说明、复跑、环境限制 |
| `spike/agent-process/run-a-injection.mjs` | A 组（24 checks） |
| `spike/agent-process/run-b-handle.mjs` | B 组（21 checks） |
| `spike/agent-process/run-c-two-agents.mjs` | C 组（16 checks） |
| `spike/agent-process/run-d-steer.mjs` | D 组（23 checks） |
| `spike/agent-process/run-sdk.mjs` | SDK 组（39 checks） |
| `spike/agent-process/run-steer-multistep.mjs` | 多步工具回合的 steer 对照（22 checks：SDK prompt/query/多带字段 vs 网关 steer + 五个入口排除） |
| `spike/agent-process/lib/acp.mjs` | 最小 ACP AgentHandle（含事件映射/`mcpServers` 声明） |
| `spike/agent-process/lib/sdk.mjs` | 最小 SDK 客户端（含 approval 应答、resume、working-directory） |
| `spike/agent-process/lib/layout.mjs` | 「一个 agent 一个目录」布局生成器 |
| `spike/agent-process/lib/gateway.mjs` | 网关客户端（D 组对照） |
| `spike/agent-process/mcp-server.js` | 平台 MCP stdio 探针（`whoami`/`send_message`/`wait_message`/`list_agents`/`sleep`） |
| `spike/agent-process/logs/latest-*.log` | 最近一次运行的完整 console 原文（每条 `[check]` 带原始证据） |

## 附录 B：关键依据（安装目录，只读）

- `$DSH_INSTALL_DIR/docs/subsystems/skills.md` — skills 本地发现优先级（rank 100–600）
- `$DSH_INSTALL_DIR/docs/subsystems/sandbox.md` — “Normal tool calls derive workspaceRoot from the calling session's immutable cwd”
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-agent-instructions/README.md` — AGENTS.md 两条链、`.git` 项目根、64KiB 预算
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-skill-filesystem/README.md` — `dshHome` / `agentsHome`（`$DSH_HOME` / `$DSH_AGENTS_HOME`）
- `$DSH_INSTALL_DIR/docs/upgrade-guide/v0.2.1-alpha.1/instruction-home-override/guide.md` — 指令加载只认进程 home
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-acp/README.md` — ACP 方法矩阵（多会话/MCP/ resume/无 steer）
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-acp-app/README.md` — “resume reconnects the MCP declarations supplied by that request”
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-sdk-protocol/README.md`、`src/types.ts` — SDK 协议方法/通知/审批/限制
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-sdk-jsonrpc-server/README.md`、`lib/index.js` — `prompt()` 用 `agent.followup(message)`（line 510，文件里 steer=0）
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-agent-loop/lib/index.js` — `followup`/`steer`/`inject` 内核语义（line 579–585）
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-fs-sandbox/README.md` — workspace-write 允许 workspace root + 平台临时目录；denial marker + 升级提示
- `$DSH_INSTALL_DIR/node_modules/@deepseek-ai/dsh-official-bundles/lib/index.js` — `PROFILE_TEMPLATES`（acp/sdk/web 的 bundle 组成）
- `$DSH_INSTALL_DIR/docs/config-catalog.md` — `sandbox-policy.workspaceRoot` 是「agentless fallback」，正常调用用会话 cwd
