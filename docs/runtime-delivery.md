# 运行时投递语义：steer / queue / interrupt 在 DSH ACP 上的可行性判断

- 日期：2026-11-20
- 上下文：接 task-3（`runtime/index.js`、`runtime/dsh.js`、`docs/runtime-spike.md`）
- 问题：房间里多个会话，其中一个正在跑一轮（可能正在调工具），此时另一个参与者发来一条消息，该采用哪种投递策略
- 结论基于**真机实测日志 + DSH 0.2.2-rc.5 源码**，不是推测
- 只新增本文件，未改 `hub/`、`web/`、`runtime/` 代码

## 结论速览

| 策略 | ACP 路径可行性 | 真实语义 | 实现代价 |
|---|---|---|---|
| **steer**（插入当前轮，下一步前看到） | **不可行** | ACP 没有任何 steer 方法；DSH 内核有 `agent.steer()`，但 ACP 桥只暴露 `session/prompt`，而它在回合进行中直接拒绝 | 要么换传输（DSH web/gateway API），要么给 DSH 写自定义 ACP 扩展方法 → v0.2 决策 |
| **queue**（等这一轮结束再投） | **可行，但要客户端自己排队** | ACP 服务端没有队列：回合进行中再 `session/prompt` 直接报 `-32602 a prompt is already in flight`。客户端把消息存起来，等 `session/prompt` 结算（`stopReason`）后再发 | 适配层已实现（`runtime/dsh.js` 的 `_pump`/`queue`），实测通过 |
| **interrupt**（终止当前轮再投） | **可行** | `session/cancel` 是 notification；当前轮以 `stopReason:"cancelled"` 结算，**必须等结算后**才能再 `session/prompt`（提前发同样被 `-32602` 拒）。实测取消正在跑的工具只需 27ms | 适配层已实现组合：`interrupt()` + `send()`；已实测 |

一句话：**ACP 上只有「排队」和「打断后重投」两种真实语义，没有 steer。** 排队是客户端的事，打断是服务端支持的；两者都能收进同一个接口。建议默认排队、打断做成显式用户动作、steer 在 v0.1 不做。

## 0. 环境与复现

沙箱里 `~/.dsh` 只读，所以和 `docs/runtime-spike.md` 一样用 `DSH_HOME` 指到临时目录，凭据只从现有文件读进内存注入子进程 env：

```bash
mkdir -p /tmp/ag-delivery/{ws,dsh-home}
export DSH_HOME=/tmp/ag-delivery/dsh-home
export DEEPSEEK_API_KEY=$(node -e "const fs=require('fs');process.stdout.write((fs.readFileSync(process.env.HOME+'/.dsh/.credentials.yaml','utf8').match(/DEEPSEEK_API_KEY:\s*(\S+)/)||[])[1]||'')")
cd /tmp/ag-delivery/ws
# 后面各节命令都基于这个环境；完整 probe 脚本见文末附录 A
```

被测对象：`dsh --profile acp`（ACP v1 over JSON-RPC stdio），连接后 `session/new` 建会话，然后用 `session/prompt` / `session/cancel` 观察行为。所有命令和日志都是本机真实输出。

## A. ACP 路径上的三种策略

### A.0 先看 DSH 桥的实现（源码证据，比黑盒更硬）

ACP 桥在 `@deepseek-ai/dsh-acp/src/session.ts` 里对「一个会话同时只能有一个 prompt」有硬检查：

```ts
// packages/acp/acp/src/session.ts:225
async prompt(params: PromptRequest, imageEnabled: boolean, requestSignal?: AbortSignal): Promise<PromptResponse> {
    this.assertActive()
    if (this.inflight !== undefined) throw invalidParams('a prompt is already in flight for this session')
```

而客户端发来的这个 prompt，进的是 DSH 内核的 **next-turn 队列**：

```ts
// packages/acp/acp/src/session.ts:271
this.agent.followup(message)   // followup = 投到 next-turn，回合结束后才轮到
```

DSH 内核本身三种语义都有（`@deepseek-ai/dsh-agent-loop/lib/index.js`）：

```js
// lib/index.js:579-590
followup(input) {
    this.send(input, "next-turn", true);    // 排队：这一轮结束后看到
}
steer(input) {
    this.send(input, "next-step", true);    // 插入：本回合下一个模型步之前看到
}
inject(input) {
    this.send(input, "next-step", false);   // 插入但不唤醒
}
cancel(cause, options = {}) {
    if (!options.keepInbox) this.inbox.clear();   // 默认 cancel 会清 inbox
    ...
}
```

**关键结论**：`steer` 在内核里存在，但 ACP 桥注册的方法里没有它。ACP 桥只注册了这些（`src/index.ts:379-390`）：`initialize`、`authenticate`、`session/new`、`session/list`、`session/resume`、`session/close`、`session/set_config_option`、`session/prompt`（请求）、`session/cancel`（通知）。没有 steer / queue / inject / 队列编辑类方法。

### A.1 `session/prompt` 是阻塞的吗？——是，直到整轮结束

`session/prompt` 的响应不是「已收到」，而是这一轮（含子 agent、含输出排空）结束后的结算：

```console
[+  2754ms] SEND session/prompt id=3
[+  3255ms] S1: prompt#1 still pending after 500ms, sending prompt#2 now
[+  5298ms] UPDATE agent_message_chunk "1\n2\n3...200"
[+  5299ms] S1: prompt#1 final = {"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}
```

回合进行中，`session/update` 通知会持续流出来（正式发言、工具生命周期、usage 等），但 `session/prompt` 的响应要等 `stopReason`。这对我们接口的含义：**`send(id,text)` 不能等 `session/prompt` 的响应，否则一次 send 要挂一整轮**——`runtime/dsh.js` 现在的做法是对的（`send` 只保证投递，回复走事件）。

### A.2 一轮进行中再发一条 prompt 会怎样？——被服务端拒绝，不排队

```console
[+  3256ms] SEND session/prompt id=4
[+  3258ms] S1: prompt#2 immediate response = {"jsonrpc":"2.0","id":4,"error":{"code":-32602,"message":"Invalid params: a prompt is already in flight for this session"}}
```

- 错误码 `-32602`（Invalid params），不是「排队等待」，也不是「合并」；
- 第一条 prompt **不受影响**，继续正常跑到 `end_turn`；
- 所以 queue 只能由客户端实现：存住消息，等第一条的 `session/prompt` 结算后再发第二条。

`runtime/dsh.js` 已经是这个实现（`_pump`：`inflight` 时把消息推进 `agent.queue`；prompt 结算后 `.finally` 里再 pump 下一条）。适配层实测：

```console
[+  2849ms] EVENT status=running running          # 第一条开始
[+  3151ms] 两条 send 都返回了；等第一条回合结束后第二条才会进模型
[+  4840ms] EVENT message "1\n2\n...80"           # 第一条的完整回复
[+  4841ms] EVENT status=idle idle                # 第一条结算
[+  4841ms] EVENT status=running running          # 第二条紧接着开始
[+  5712ms] EVENT message "second"
[+  5713ms] EVENT status=idle idle
```

两条 `send` 的 Promise 都立刻返回 `{ok:true}`，但第二条的模型调用严格发生在第一条结算之后。这就是 queue 语义。

### A.3 打断之后能不能马上再 prompt？——必须等 cancel 结算

`session/cancel` 是 notification（没有 id、不需要响应）。发送后当前 prompt 会以 `stopReason:"cancelled"` 结算：

```console
[+  5801ms] S2: sending session/cancel notification
[+  5813ms] S2: prompt#3 settled = {"jsonrpc":"2.0","id":5,"result":{"stopReason":"cancelled"}}
[+  5813ms] S2: prompt#4 after cancel = ...   # 结算后再发，成功
[+  7461ms] UPDATE agent_message_chunk "again"
[+  7462ms] S2: prompt#4 after cancel = {"jsonrpc":"2.0","id":6,"result":{"stopReason":"end_turn"}}
```

从 cancel 到结算只用了 **12ms**。但有一条硬规则：**cancel 发出后、结算返回前，再发 prompt 依然被拒**（和 A.2 同一个守卫）：

```console
[+  7963ms] S3: sending session/cancel notification
[+  7964ms] SEND session/prompt id=8
[+  7966ms] S3: prompt#6 (while cancelling) response = {"jsonrpc":"2.0","id":8,"error":{"code":-32602,"message":"Invalid params: a prompt is already in flight for this session"}}
[+  7969ms] S3: prompt#5 final = {"jsonrpc":"2.0","id":7,"result":{"stopReason":"cancelled"}}
```

所以「打断后重投」的正确顺序是：**cancel → 等当前 prompt 结算（拿到 `cancelled`）→ 再发新 prompt**。适配层实测（`interrupt()` + `send()` 组合）：

```console
[+  6257ms] interrupt -> {"ok":true,"interrupted":true}
[+  6263ms] EVENT status=idle idle
[+  6263ms] EVENT status=- 回合结束原因：cancelled     # 被取消的那轮结算
[+  6263ms] EVENT status=running running              # 排队的/新投的消息立刻开始
[+  8235ms] EVENT message "after-interrupt"
[+  8236ms] EVENT status=idle idle
```

注意：`session/prompt` 的响应是**结算信号**，所以客户端不需要额外轮询；等它的 Promise resolve 后立刻发下一条即可（实测无 100ms 级窗口问题）。

### A.4 工具正在跑的时候打断，要等工具跑完吗？——不用，工具会被中止

这是「打断」在房间场景最关键的一点。让 dsh 用 bash 跑 `sleep 8`，在 `tool_call` 出现后立刻 cancel：

```console
[+  9303ms] UPDATE tool_call status="in_progress" title="bash"
[+  9303ms] S6: tool_call seen at +1515ms after prompt, now cancel
[+  9328ms] UPDATE tool_call_update status="failed" title="call_00_ET_ra53..."
[+  9331ms] S6: prompt settled 27ms after cancel (turn ran 1543ms) = {"stopReason":"cancelled"}
[+  9904ms] UPDATE agent_message_chunk "after-tool-cancel"
[+  9905ms] S6: prompt after tool-cancel = {"stopReason":"end_turn"}
```

- cancel 后 **27ms** 结算，没有等 `sleep 8` 跑完；
- 正在跑的工具收到 `tool_call_update status="failed"`（被中止）；
- 立刻再 prompt 正常。

顺带：空闲时发 `session/cancel` 是 no-op，不影响后续 prompt（S5 实测：cancel 后 `session/prompt` 仍返回 `idle-cancel-ok`）。

### A.5 steer 到底有没有口子？——ACP 没有

实测两条路都堵死：

```console
--- 尝试 session/steer（ACP 标准里没有这个方法）---
SEND session/steer
session/steer => {"jsonrpc":"2.0","id":4,"error":{"code":-32601,"message":"\"Method not found\": session/steer","data":{"method":"session/steer"}}}
--- 尝试把 steer 塞进 session/prompt 的 _meta ---
prompt+_meta => {"jsonrpc":"2.0","id":5,"error":{"code":-32602,"message":"Invalid params: a prompt is already in flight for this session"}}
```

`_meta` 是 ACP 的扩展位，但 DSH 桥在 `_meta` 之前就做了 in-flight 检查，所以没有用。

不过 DSH **产品自身**（web GUI / gateway API）是支持 steer 的，只是不在 ACP 表面：

```js
// @deepseek-ai/dsh-acp/src/session.ts —— ACP 桥只有 followup
this.agent.followup(message)

// @deepseek-ai/dsh-api-session-controller/lib/index.js:932 —— web 侧可以选模式
if (request.mode === "steer") agent.steer(message);
else agent.followup(message);

// :1035 —— steer 不是永远可用，只在回合还在跑、且消息还在 next-turn 队列时才允许
if (request.action.kind === "steer" && (target !== "next-turn" || agent.status !== "running"))
  throw new RemoteError("session/steer-unavailable", "current turn no longer accepts steering", { itemId: request.itemId });
```

也就是：如果以后真要 steer，有两条路——(a) 把运行时传输换成 DSH 的 web/gateway API（它支持 `mode:"queue"|"steer"`，但等于放弃 ACP 的干净边界，多耦合一套内部 API）；(b) 自己写一个 DSH profile/plugin，在 ACP 上注册自定义扩展方法（比如 `x-agent-groups/session/steer`）内部调 `agent.steer()`（要维护 DSH bundle，每次升级要回归）。两条都是 v0.2 的决策，v0.1 不做。

### A.6 A 小结

| 策略 | 服务端支持 | 正确用法 | 实测证据 |
|---|---|---|---|
| steer | ❌ 无方法；in-flight prompt 被拒；`_meta` 无效 | 不可用 | `-32601 Method not found: session/steer`；`-32602 a prompt is already in flight` |
| queue | ❌ 无服务端队列 | 客户端存队列；等 `session/prompt` 结算后再发 | 连发两条 → 第二条在第一条 `idle` 后才进模型，回复顺序正确 |
| interrupt | ✅ `session/cancel` + 等结算 | cancel → 等 `stopReason:"cancelled"` → 再 prompt | cancel 到结算 12ms；工具运行中打断 27ms，工具被标 failed |

## B. mock 和 dsh 能不能统一在一个接口后面？

### B.1 现在的 mock 语义和 dsh 不一样（这是一个真 bug 级差异）

当前 `runtime/index.js` 的 mock 对同一 agent 连发两条会**并行两个 300ms 计时器**，不是排队：

```console
[+    0ms] EVENT status=idle idle
[+    4ms] EVENT status=running running
[+   27ms] EVENT status=running running          # 第二条 send 又发了一次 running
[+   27ms] 两条 send 都已返回
[+  305ms] EVENT message "收到：「第一条」..."
[+  327ms] EVENT message "这个我记下了。当前工作目录是 ..."   # 两条回复几乎同时到，顺序也没保证
[+  328ms] EVENT status=idle idle
```

dsh 侧是严格串行的（A.1/A.2）。如果 hub 先在 mock 上联调、再切 dsh，会看到完全不同的时序，联调结论不可信。**mock 必须改成和 dsh 一样的「单回合 + FIFO 队列」状态机。**

### B.2 可以统一的部分（queue + interrupt）

建议接口语义收敛成这样（都能在 mock 和 dsh 上同构实现）：

```js
// 统一语义：
// 1) 每个 agent 同时只有一个回合（turn）在执行；send 只是把消息投进该 agent 的 inbox。
//    inbox 是 FIFO，回合结束后才轮到下一条。
send(id, text) -> Promise<{ok:true, queued:number}>   // queued = 前面还有几条
// 2) 取消当前回合；已经排队但还没开始的消息默认保留（不丢话）
interrupt(id) -> Promise<{ok:true, interrupted:boolean}>
// 3) 打断当前回合并把这条消息放到队首（= 打断后立刻投）
send(id, text, {mode:'interrupt'}) -> Promise<{ok:true}>
// 4) steer：不在 v0.1 基础接口里；如果加，必须带能力探测
capabilities = { steer:false }   // dsh(ACP)=false；mock 可以模拟 true，但会掩盖真实限制
```

统一后的差异只剩**实现细节**，不是语义：

| 维度 | mock | dsh（ACP） | 统一后怎么处理 |
|---|---|---|---|
| 回合模型 | 本地 300ms 计时器 | `session/prompt` 一整轮（含工具） | 都用「single in-flight + FIFO」状态机 |
| 队列位置 | mock 进程内 | `runtime/dsh.js` 客户端队列（服务端无队列） | 都在适配层，对 hub 不可见 |
| 打断 | 清计时器 | `session/cancel` → 等 `cancelled` 结算 | 适配层内部处理；对外只是 `interrupt` 返回 interrupted |
| 打断延迟 | ~0 | 实测 12–27ms（工具中 27ms） | 不强求一致；UI 不要假设瞬时 |
| 回复粒度 | 每条 send 一条回复 | 一轮可能提交多条 assistant 消息 | 事件语义统一为「一条 message 事件 = 一条正式发言」，允许一轮多条 |
| 失败面 | 不会失败 | 模型/进程可能失败（`回合失败：…`、`offline`） | mock 至少覆盖 `offline` 路径，hub 两种都要处理 |

### B.3 统一不了的部分（必须显式承认）

1. **steer**：mock 可以假装支持（在内核里插队），dsh(ACP) 做不到。如果基础接口里放了 steer，mock 的绿灯会骗人。建议不放；将来真要做，用 `capabilities.steer` 门控，且 hub 必须处理「当前运行时说不支持」。
2. **队列可观测性**：DSH web API 能列出队列 item（`placement: queued|steering|context`，`session-controller` lib:2494），ACP 看不到。如果产品要在房间里显示「排队中 2 条」，要么适配层自己记 cron（我们现在就是这样，`queued` 计数可以返回），要么换 web API。自己的队列足够 v0.1 用。
3. **cancel 的损失面**：ACP `session/cancel` 会中止正在跑的工具（实测工具被标 failed），mock 只是不回复。语义上「打断会丢当前轮未完成的工作」两边一致，但「丢多少」不同，UI 文案要保守。

## C. 建议的默认策略

### C.1 默认 = 排队（queue），打断 = 显式动作，steer v0.1 不做

理由：

1. **ACP 上 steer 物理不可行**（A.5）：与其在接口里放一个假 steer，不如明确「v0.1 只有 queue 和 interrupt」。
2. **排队不丢话、顺序确定**：房间里其他人说的话，等 leader 这一轮结束再统一看到，和人类开会的「等他说完再插话」一致；不会有消息被静默吞掉或合并。
3. **打断是破坏性的**：ACP cancel 会中止正在跑的工具（A.4 实测 tool 被标 failed）、丢掉当前轮进度。它是用户主动按「停」的动作，不该是后台消息的默认投递方式。
4. **DSH 自己的产品默认也是 queue**：web/gateway 的提交要显式传 `mode:"queue"|"steer"`，且 steer 只在「回合还在跑」时可用、否则报 `session/steer-unavailable`（源码证据 A.5）。连 DSH 自己都不敢把 steer 当默认，我们更不该。对房间来说，默认 steer 意味着任何人的一句话都可能改变 leader 正在执行的计划，风险不可控。
5. **打断的延迟足够小**：实测 12–27ms 就能结算（比模型下一步快得多），需要「立刻改方向」时用打断完全来得及。

### C.2 建议的 hub/房间交互

- 默认：消息进该会话的 inbox，UI 显示「已排队，等当前回合结束」；leader 回合结束后按序看到并回复。
- 打断：UI 上做成显式动作（长按/按钮「打断并说」），要提示「当前回合会被终止，正在执行的操作会中断」；对应 `send(id, text, {mode:'interrupt'})`。
- 打断时机：只在 `status === 'running'` 时提供；idle 时 `interrupt` 是 no-op（实测 S5），不要给用户假按钮。
- 「队首插队」：打断后的新消息必须放到队首（不要排在已有队列后面），否则用户按了打断却还要等前面几条，体验反直觉。
- steer 的替代：如果只是「紧急提醒」，走 `mode:'interrupt'` 或排队 + 高亮；如果产品明确需要「不打断、但下一步就看到」，那要单独立项换传输（见下）。

### C.3 如果产品坚持要 steer：两条路，都要单独立项

| 路线 | 做法 | 代价 |
|---|---|---|
| 换传输 | 运行时改用 DSH web/gateway API（`session/submit` 支持 `mode:"steer"`） | 放弃 ACP 的标准边界；耦合 DSH 内部 API 与会话控制流；需要重新验证 auth/事件/恢复 |
| 自定义 ACP 扩展 | 写一个 DSH profile/plugin，在 `dsh-acp` 旁边注册 `x-~/session/steer` 内部调 `agent.steer()` | 维护一个 DSH bundle；每次 DSH 升级回归；`steer` 本身也有「回合已结束就不可用」的竞态要处理 |

在这两条落地之前，**v0.1 的房间协议就按「queue 默认 + interrupt 显式」定**，并把 `capabilities.steer = false` 写进契约，免得 hub 先按 steer 设计。

## 附录 A：完整复现脚本（保存为 /tmp/ag-delivery/probe.mjs 后运行）

```js
// probe.mjs —— 一条 dsh --profile acp 连接，跑 S1/S2/S3/S5 场景
import { spawn } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { homedir } from 'node:os';
const home = process.env.DSH_HOME;
const cwd = process.env.PROBE_CWD || process.cwd();
const creds = readFileSync(homedir() + '/.dsh/.credentials.yaml', 'utf8');
const env = { ...process.env, DSH_HOME: home };
const km = creds.match(/DEEPSEEK_API_KEY:\s*(\S+)/); if (km) env.DEEPSEEK_API_KEY = km[1];
const child = spawn('dsh', ['--profile', 'acp'], { cwd, env, stdio: ['pipe', 'pipe', 'pipe'] });
let buf = ''; const pending = new Map(); const t0 = Date.now();
const log = (s) => console.log(`[+${String(Date.now() - t0).padStart(6)}ms] ${s}`);
child.stdout.setEncoding('utf8');
child.stdout.on('data', (c) => {
  buf += c; let i;
  while ((i = buf.indexOf('\n')) >= 0) {
    const line = buf.slice(0, i).trim(); buf = buf.slice(i + 1);
    if (!line) continue;
    let m; try { m = JSON.parse(line); } catch { continue; }
    if (m.method === 'session/update') {
      const u = m.params.update || {};
      if (u.sessionUpdate === 'agent_message_chunk') log(`UPDATE agent_message_chunk ${JSON.stringify(u.content?.text)?.slice(0, 80)}`);
      if (u.sessionUpdate === 'tool_call') log('UPDATE tool_call ' + JSON.stringify(u.title));
    }
    if (m.id !== undefined && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); continue; }
    if (m.method && m.id !== undefined) send({ jsonrpc: '2.0', id: m.id, result: {} });
  }
});
function send(o) { child.stdin.write(JSON.stringify(o) + '\n'); }
function request(id, method, params, ms = 180000) {
  return new Promise((res, rej) => {
    const t = setTimeout(() => rej(new Error('timeout ' + method)), ms);
    pending.set(id, (m) => { clearTimeout(t); res(m); });
    log(`SEND ${method} id=${id}`); send({ jsonrpc: '2.0', id, method, params });
  });
}
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
try {
  await request(1, 'initialize', { protocolVersion: 1, clientCapabilities: {}, clientInfo: { name: 'delivery-probe', version: '0.1' } });
  const s = await request(2, 'session/new', { cwd, mcpServers: [] });
  const sessionId = s.result.sessionId;
  // S1: 回合进行中再 prompt
  const p1 = request(3, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '从 1 数到 200，每行一个数字。不要调用任何工具，不要解释。' }] });
  await wait(500);
  log('S1 prompt#2 => ' + JSON.stringify(await request(4, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '这条应该被拒绝' }] }).catch((e) => e)));
  log('S1 prompt#1 final = ' + JSON.stringify(await p1));
  // S2: cancel 后等结算再 prompt
  const p3 = request(5, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '从 1 数到 200，每行一个数字。不要调用任何工具，不要解释。' }] });
  await wait(500);
  send({ jsonrpc: '2.0', method: 'session/cancel', params: { sessionId } });
  log('S2 prompt#3 settled = ' + JSON.stringify(await p3));
  log('S2 prompt#4 => ' + JSON.stringify(await request(6, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '只回复一个词：again。' }] })));
  // S3: cancel 还没结算就 prompt
  const p5 = request(7, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '从 1 数到 200，每行一个数字。不要调用任何工具。' }] });
  await wait(500);
  send({ jsonrpc: '2.0', method: 'session/cancel', params: { sessionId } });
  log('S3 prompt#6 (while cancelling) => ' + JSON.stringify(await request(8, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '这条在 cancel 未结算时发送' }] }).catch((e) => e)));
  log('S3 prompt#5 final = ' + JSON.stringify(await p5));
  // S5: 空闲 cancel
  send({ jsonrpc: '2.0', method: 'session/cancel', params: { sessionId } }); await wait(300);
  log('S5 prompt after idle cancel => ' + JSON.stringify(await request(9, 'session/prompt', { sessionId, prompt: [{ type: 'text', text: '只回复一个词：idle-cancel-ok。' }] })));
  await request(10, 'session/close', { sessionId }).catch(() => {});
  child.kill('SIGTERM'); setTimeout(() => process.exit(0), 1500);
} catch (e) { console.error(e); child.kill('SIGKILL'); process.exit(1); }
```

运行与观察：

```bash
cd /tmp/ag-delivery/ws
DSH_HOME=/tmp/ag-delivery/dsh-home PROBE_CWD=$PWD node ../probe.mjs
```

「工具中打断」的场景（S6）把 `session/prompt` 换成 `请用 bash 执行 sleep 8 ...`，收到 `tool_call` 通知后发 `session/cancel` 并计时即可（完整版逻辑同上文 A.4 日志）。

## 附录 B：关键原始日志（完整版）

### B1. 回合进行中再 prompt 被拒（S1）

```console
[+  2754ms] SEND session/prompt id=3
[+  3255ms] S1: prompt#1 still pending after 500ms, sending prompt#2 now
[+  3256ms] SEND session/prompt id=4
[+  3258ms] S1: prompt#2 immediate response = {"jsonrpc":"2.0","id":4,"error":{"code":-32602,"message":"Invalid params: a prompt is already in flight for this session"}}
[+  5298ms] UPDATE agent_message_chunk "1\n2\n3...200"
[+  5299ms] S1: prompt#1 final = {"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}
```

### B2. cancel 后等结算再 prompt 成功（S2）

```console
[+  5801ms] S2: sending session/cancel notification
[+  5813ms] S2: prompt#3 settled = {"jsonrpc":"2.0","id":5,"result":{"stopReason":"cancelled"}}
[+  5813ms] SEND session/prompt id=6
[+  7461ms] UPDATE agent_message_chunk "again"
[+  7462ms] S2: prompt#4 after cancel = {"jsonrpc":"2.0","id":6,"result":{"stopReason":"end_turn"}}
```

### B3. cancel 未结算就 prompt 被拒（S3）

```console
[+  7963ms] S3: sending session/cancel notification
[+  7964ms] SEND session/prompt id=8
[+  7966ms] S3: prompt#6 (while cancelling) response = {"jsonrpc":"2.0","id":8,"error":{"code":-32602,"message":"Invalid params: a prompt is already in flight for this session"}}
[+  7969ms] S3: prompt#5 final = {"jsonrpc":"2.0","id":7,"result":{"stopReason":"cancelled"}}
```

### B4. 工具运行中打断（S6）

```console
[+  9303ms] UPDATE tool_call status="in_progress" title="bash"
[+  9303ms] S6: tool_call seen at +1515ms after prompt, now cancel
[+  9328ms] UPDATE tool_call_update status="failed" title="call_00_ET_ra53..."
[+  9331ms] S6: prompt settled 27ms after cancel (turn ran 1543ms) = {"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}
[+  9904ms] UPDATE agent_message_chunk "after-tool-cancel"
[+  9905ms] S6: prompt after tool-cancel = {"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}
```

### B5. steer 不存在（`session/steer` + `_meta` 两种尝试）

```console
session/steer => {"jsonrpc":"2.0","id":4,"error":{"code":-32601,"message":"\"Method not found\": session/steer","data":{"method":"session/steer"}}}
prompt+_meta => {"jsonrpc":"2.0","id":5,"error":{"code":-32602,"message":"Invalid params: a prompt is already in flight for this session"}}
```

### B6. 适配层：排队（Q1）与打断后重投（Q2）

```console
==== Q1: 一轮进行中连发两条（适配层内部排队）====
[+  2849ms] EVENT status=running running
[+  3151ms] 两条 send 都返回了；等第一条回合结束后第二条才会进模型
[+  4840ms] EVENT message "1\n2\n...80"
[+  4841ms] EVENT status=idle idle
[+  4841ms] EVENT status=running running
[+  5712ms] EVENT message "second"
[+  5713ms] EVENT status=idle idle
==== Q2: 打断当前轮 + 立刻投新消息 ====
[+  5756ms] EVENT status=running running
[+  6257ms] interrupt -> {"ok":true,"interrupted":true}
[+  6263ms] EVENT status=idle idle
[+  6263ms] EVENT status=- 回合结束原因：cancelled
[+  6263ms] EVENT status=running running
[+  8235ms] EVENT message "after-interrupt"
[+  8236ms] EVENT status=idle idle
```

### B7. mock 当前是「并行」而不是「排队」（需要改）

```console
[+    4ms] EVENT status=running running
[+   27ms] EVENT status=running running
[+  305ms] EVENT message "收到：「第一条」..."
[+  327ms] EVENT message "这个我记下了。当前工作目录是 ..."
[+  328ms] EVENT status=idle idle
```

## 下一步

1. **定契约**：`docs/api.md`/运行时接口补上投递语义——`send` 默认排队、返回 `queued` 计数；`interrupt` 取消当前轮；`send(...,{mode:'interrupt'})` 打断后队首投递；`capabilities.steer=false`。
2. **改 mock**：把 `runtime/index.js` 的 mock 改成和 dsh 同构的 single-in-flight + FIFO 队列（当前并行是联调陷阱），并补 `offline`/失败路径。
3. **改适配层**：给 `runtime/dsh.js` 加 `mode:'interrupt'`（cancel → 等结算 → 队首投递、清掉旧队列），把打断延迟和工具中止作为已知行为写进注释。
4. **hub UI**：需要「已排队 N 条 / 打断并说」两种状态；打断只在 `running` 时出现。
5. **v0.2 再议 steer**：只有产品确认「不打断但下一步就要看到」是硬需求时，才评估换传输或写 ACP 扩展。
