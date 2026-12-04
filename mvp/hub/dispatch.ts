import crypto from 'node:crypto'
import type { Bus } from '../platform/bus.ts'
import type { Message } from '../platform/contracts.ts'
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'

/**
 * 把 delivery 队列里的批次渲染成信封并投给 agent（M1：立即 flush，无窗口）。
 */
export async function dispatchPending(services: Services, manager: AgentManager, bus: Bus): Promise<number> {
  const batches = services.delivery.flushDue()
  let delivered = 0
  for (const batch of batches) {
    const subscription = services.delivery.current(batch.agentId)
    if (!subscription || subscription.roomId !== batch.roomId || (batch.epoch !== null && subscription.epoch !== batch.epoch)) {
      services.delivery.discardStale(batch.agentId)
      continue
    }
    const messages = batch.messageIds
      .map((id) => services.rooms.getMessage(id))
      .filter((message): message is Message => message !== null)
    if (messages.length === 0) continue

    const room = services.rooms.getRoom(batch.roomId)
    const lines = messages.map((message) => {
      const member = services.rooms.getMember(message.authorId)
      const author = member?.displayName ?? message.authorId
      return `#${message.seq} · ${author}: ${message.text}`
    })
    const scope = batch.threadRootId ? `线程（根消息 ${batch.threadRootId}）` : '房间层'
    const text = [
      `[房间 ${room?.kind ?? ''} · ${room?.title ?? ''}]`,
      `你是 ${batch.agentId}`,
      `新消息 ${messages.length} 条（${scope}）：`,
      ...lines,
      '',
      `回复用 room_say({ roomId: "${batch.roomId}", text: "..." })${batch.threadRootId ? `；线程内用 thread_say` : ''}`,
    ].join('\n')

    const deliveryId = `d_${crypto.randomUUID()}`
    try {
      const result = await manager.deliver(batch.agentId, text, batch.mode, 30000, {
        deliveryId,
        roomId: batch.roomId,
        messageIds: batch.messageIds,
        batchSize: messages.length,
      })
      delivered += 1
      bus.publish('event', { topic: 'delivery.sent', data: { agentId: batch.agentId, roomId: batch.roomId, messages: messages.length, applied: result.applied } })
      services.store.db
        .prepare("INSERT INTO deliveries(id, agent_id, room_id, thread_root_id, message_ids, mode, status, created_at) VALUES(?,?,?,?,?,?,?,?)")
        .run(deliveryId, batch.agentId, batch.roomId, batch.threadRootId ?? null, JSON.stringify(batch.messageIds), result.applied ?? batch.mode, 'sent', new Date().toISOString())
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error)
      bus.publish('event', { topic: 'delivery.failed', data: { agentId: batch.agentId, roomId: batch.roomId, error: message } })
    }
  }
  return delivered
}
