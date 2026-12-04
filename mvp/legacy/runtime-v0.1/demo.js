'use strict';

/**
 * runtime/demo.js —— 运行时回路演示
 *
 * 默认跑 mock 后端：createAgent -> send -> 300ms 后收到回复 -> interrupt -> close，
 * 全程通过 onEvent 观察事件。退出码 0 表示回路跑通。
 *
 * 可选真机模式（会真的花 token）：
 *   node runtime/demo.js --dsh
 * 要求当前终端里 dsh 可用、~/.dsh 可写、DSH 凭据已配置。
 * 如果当前环境写不了 ~/.dsh，用 DSH_HOME 指到临时目录（见 docs/runtime-spike.md）：
 *   DSH_HOME=$(mktemp -d) DEEPSEEK_API_KEY=sk-... node runtime/demo.js --dsh
 */

const runtime = require('./index.js');

const MOCK_REPLY_TIMEOUT_MS = 30_000;
const DSH_REPLY_TIMEOUT_MS = 120_000;

function log(line) {
  console.log(line);
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * 等到这个 agent 的第一条 message 事件（或超时失败）。
 * @param {string} agentId
 * @param {{ timeoutMs?: number }} [options]
 */
function waitForMessage(agentId, { timeoutMs = MOCK_REPLY_TIMEOUT_MS } = {}) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      off();
      reject(new Error(`等待 ${agentId} 的回复超时（${timeoutMs}ms）`));
    }, timeoutMs);
    const off = runtime.onEvent((event) => {
      if (event.agentId !== agentId || event.type !== 'message') return;
      clearTimeout(timer);
      off();
      resolve(event);
    });
  });
}

/** 等到这个 agent 生命周期回到 idle（或超时失败）。 */
function waitForIdle(agentId, { timeoutMs = MOCK_REPLY_TIMEOUT_MS } = {}) {
  // 事件可能已经在等 message 的时候同步发完了，先查一次当前状态。
  const current = runtime.get(agentId);
  if (current && current.status === 'idle') return Promise.resolve({ agentId, status: 'idle' });
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      off();
      reject(new Error(`等待 ${agentId} 回到 idle 超时（${timeoutMs}ms）`));
    }, timeoutMs);
    const off = runtime.onEvent((event) => {
      if (event.agentId !== agentId || event.status !== 'idle') return;
      clearTimeout(timer);
      off();
      resolve(event);
    });
  });
}

function printEvent(event) {
  const statusPart = event.status ? ` status=${event.status}` : '';
  log(`[event] ${String(event.type).padEnd(7)} ${event.agentId}${statusPart}  ${event.text}`);
}

async function main() {
  const useDsh = process.argv.includes('--dsh');
  const mode = useDsh ? 'dsh' : 'mock';
  const timeoutMs = useDsh ? DSH_REPLY_TIMEOUT_MS : MOCK_REPLY_TIMEOUT_MS;
  const cwd = process.cwd();

  log(`[runtime] demo 开始 · mode=${mode} · cwd=${cwd}`);
  if (useDsh) {
    log('[runtime] 真机模式会调用真实模型并消耗 token；需要 ~/.dsh 可用且已配置凭据。');
  }

  const off = runtime.onEvent(printEvent);

  try {
    const handle = runtime.createAgent({
      name: useDsh ? 'DSH 小助' : '小助',
      runtime: mode,
      cwd,
    });
    log(`[create] ${handle.id} name=${handle.name} runtime=${handle.runtime} cwd=${handle.cwd}`);
    if (handle.ready) {
      await handle.ready;
      log(`[create] ${handle.id} 会话就绪 sessionId=${runtime.get(handle.id)?.sessionId || '-'}`);
    }

    // 1. 第一句话，等回复。
    //    真机模式刻意用不需要工具的一句话，避免 demo 去翻目录。
    const firstLine = useDsh
      ? '只回复一个词：pong。不要调用任何工具，不要解释。'
      : '帮我把今天的待办理一下';
    log(`[send]   第一句：${firstLine}`);
    await runtime.send(handle.id, firstLine);
    const first = await waitForMessage(handle.id, { timeoutMs });
    log(`[reply]  ${first.agentId} 说：${first.text}`);
    await waitForIdle(handle.id, { timeoutMs });

    // 2. 第二句话，确认会话能连续对话。
    const secondLine = useDsh ? '刚才你回复的是哪个词？只回答那个词。' : '第一步先做什么？';
    log(`[send]   第二句：${secondLine}`);
    await runtime.send(handle.id, secondLine);
    const second = await waitForMessage(handle.id, { timeoutMs });
    log(`[reply]  ${second.agentId} 说：${second.text}`);
    await waitForIdle(handle.id, { timeoutMs });

    // 3. 打断：投一条话后立刻 interrupt。
    const thirdLine = useDsh
      ? '从 1 数到 200，每行一个数字。不要调用任何工具，不要解释。'
      : '这句应该被打断';
    log(`[send]   第三句被立刻打断：${thirdLine}`);
    await runtime.send(handle.id, thirdLine);
    const interrupted = await runtime.interrupt(handle.id);
    log(`[interrupt] ${handle.id} interrupted=${interrupted.interrupted}`);

    // mock 是确定性的：300ms 计时器被清掉就不应该再有回复。
    // 真机模式下面这条只能观察，不能当断言（prompt 可能已经跑完才收到 cancel）。
    let leakedReply = null;
    const offProbe = runtime.onEvent((event) => {
      if (event.agentId === handle.id && event.type === 'message') leakedReply = event;
    });
    await sleep(useDsh ? 1500 : 500);
    offProbe();
    if (!useDsh && leakedReply) throw new Error('interrupt 之后仍然收到了被打断那句话的回复');
    log(
      useDsh
        ? `[interrupt] 观察到取消后${leakedReply ? '仍有' : '没有'} message（真机模式不作断言）`
        : '[interrupt] 打断后 500ms 内没有出现被打断那句话的回复',
    );

    // 4. 关闭。
    await runtime.close(handle.id);
    log(`[close]   ${handle.id} 已关闭`);

    const remaining = runtime.list().filter((agent) => agent.id === handle.id);
    if (remaining.length > 0) throw new Error('close 之后 agent 还在 list 里');
    log('[list]    close 之后 agent 已从列表移除');

    log(`[runtime] demo 跑通（${mode}）：建会话 -> 发话 -> 收回复 -> 打断 -> 关闭`);
    return 0;
  } catch (error) {
    console.error(`[runtime] demo 失败：${error && error.message ? error.message : error}`);
    if (useDsh) {
      console.error('[runtime] 真机模式失败先看 docs/runtime-spike.md；若报 EPERM / ~/.dsh / profile，');
      console.error('[runtime] 用 DSH_HOME 指到可写目录重跑（不改用户配置），或在你自己的终端里跑。');
    }
    return 1;
  } finally {
    // 出错也把会话和 dsh 子进程收干净，避免泄漏进程。
    await runtime.shutdown().catch(() => {});
    off();
  }
}

main().then(
  (code) => process.exit(code),
  (error) => {
    console.error('[runtime] demo 未捕获错误:', error);
    process.exit(1);
  },
);
