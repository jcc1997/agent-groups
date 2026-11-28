import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'

/**
 * 通知投递：agent 在会议里时攒着；离开会议（切到别的房间 / 会议关闭）后合并成一条推送。
 * 通知不占房间 seq、不占水位（inbox 模块保证）。
 */
export async function flushNotices(services: Services, manager: AgentManager, agentId: string): Promise<boolean> {
  const subscription = services.delivery.current(agentId)
  if (subscription) {
    const room = services.rooms.getRoom(subscription.roomId)
    if (room?.kind === 'meeting') return false
  }
  const merged = services.inbox.merge(agentId)
  if (!merged.count) return false
  try {
    await manager.deliver(agentId, merged.text, 'followup')
    services.inbox.markDelivered(merged.ids)
    return true
  } catch {
    return false
  }
}
