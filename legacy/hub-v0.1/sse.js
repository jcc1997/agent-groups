// sse.js — SSE 订阅与广播。
//
// 契约事件类型（docs/api.md）：message / room / agent / hello。
// 批准状态变化契约没给类型，这里用扩展类型 approval（前端忽略未知类型即可）。
// 每个事件的 data 就是对象本身，不再套 {type,payload} 外壳。

const PING_INTERVAL_MS = 20_000;

/** 写一条 SSE 事件；写失败返回 false，调用方负责摘掉该连接。 */
function writeEvent(res, type, data) {
  try {
    res.write(`event: ${type}\ndata: ${JSON.stringify(data)}\n\n`);
    return true;
  } catch {
    return false;
  }
}

/** 把落盘事件映射成 SSE 事件；不对外推的内部事件返回 null。 */
export function toSseEvent(event) {
  const payload = event.payload || {};
  switch (event.type) {
    case 'message.created':
      return { type: 'message', data: payload.message, roomId: payload.message.roomId };
    case 'room.created':
    case 'room.closed':
      return { type: 'room', data: payload.room, roomId: payload.room.id };
    case 'agent.created':
    case 'agent.updated':
      return { type: 'agent', data: payload.agent, roomId: null };
    case 'agent.say':
      return { type: 'agent', data: payload, roomId: null };
    case 'approval.created':
    case 'approval.decided':
      return { type: 'approval', data: payload.approval, roomId: payload.approval.roomId || null };
    default:
      return null;
  }
}

export class SseHub {
  constructor(store) {
    this.store = store;
    this.clients = new Set();
    this.pingTimer = setInterval(() => this._ping(), PING_INTERVAL_MS);
    if (typeof this.pingTimer.unref === 'function') this.pingTimer.unref();
  }

  /**
   * 接入一个 SSE 客户端。
   * room 为 null 时订阅全部事件；否则只收该房间相关的事件。
   * 连接建立立刻发 hello：带 room 时给房间快照+历史消息，不带时给全局快照。
   */
  addClient(req, res, room) {
    res.writeHead(200, {
      'Content-Type': 'text/event-stream; charset=utf-8',
      'Cache-Control': 'no-cache, no-transform',
      Connection: 'keep-alive',
      'X-Accel-Buffering': 'no',
    });
    if (typeof res.flushHeaders === 'function') res.flushHeaders();

    const client = { res, roomId: room ? room.id : null };
    this.clients.add(client);

    const hello = room
      ? { room, messages: this.store.listMessages(room.id) }
      : { rooms: this.store.listRooms(), approvals: this.store.listApprovals(), agents: this.store.listAgents() };
    if (!writeEvent(res, 'hello', hello)) {
      this.clients.delete(client);
      return;
    }

    const cleanup = () => this.clients.delete(client);
    req.once('close', cleanup);
    res.once('close', cleanup);
    res.once('error', cleanup);
  }

  broadcast(event) {
    const mapped = toSseEvent(event);
    if (!mapped) return;
    for (const client of [...this.clients]) {
      // 房间订阅者只看本房间；全局订阅者看全部。
      if (client.roomId && mapped.roomId !== client.roomId) continue;
      if (!writeEvent(client.res, mapped.type, mapped.data)) this.clients.delete(client);
    }
  }

  /** 心跳注释行，顺便探活。 */
  _ping() {
    for (const client of [...this.clients]) {
      try {
        client.res.write(': ping\n\n');
      } catch {
        this.clients.delete(client);
      }
    }
  }

  close() {
    clearInterval(this.pingTimer);
    for (const client of [...this.clients]) {
      try {
        client.res.end();
      } catch {
        // 连接已经断了就忽略
      }
    }
    this.clients.clear();
  }
}
