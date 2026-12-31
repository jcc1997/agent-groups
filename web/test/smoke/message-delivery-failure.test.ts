import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import { useDeliveryFailuresStore } from '../../src/stores/deliveryFailures'

function mountBubble(messageId = 'm-1') {
  return mount(MessageBubble, {
    props: {
      messageId,
      name: '小周',
      text: '消息正文',
      content: ['消息正文'],
    },
  })
}

function recordFailure(overrides: Record<string, unknown> = {}) {
  return useDeliveryFailuresStore().record({
    deliveryId: 'dlv-1',
    agentId: 'niuma-1',
    agentName: '阿牛',
    roomId: 'room-1',
    messageId: 'm-1',
    messageIds: ['m-1'],
    error: 'agent is error: model unavailable',
    agentStatus: 'error',
    hint: '按管理链处理',
    ...overrides,
  })
}

describe('MessageBubble delivery failure marker (#93 T2)', () => {
  it('does not show a failure marker for a normally sent message', () => {
    const wrapper = mountBubble()
    expect(wrapper.find('[data-testid="message-delivery-failure"]').exists()).toBe(false)
    expect(wrapper.classes()).not.toContain('delivery-failed')
  })

  it('marks the failed message by messageId with reason, recipient status and next-step hint', async () => {
    recordFailure()
    const wrapper = mountBubble()
    const marker = wrapper.get('[data-testid="message-delivery-failure"]')
    expect(marker.attributes('role')).toBe('alert')
    expect(wrapper.classes()).toContain('delivery-failed')

    const summary = marker.get('[data-testid="message-delivery-failure-summary"]')
    expect(summary.text()).toContain('阿牛')
    expect(summary.text()).toContain('未送达')
    expect(summary.text()).toContain('agent is error: model unavailable')
    const toggle = marker.get('[data-testid="message-delivery-failure-toggle"]')
    expect(toggle.attributes('title')).toContain('agent is error: model unavailable')
    expect(marker.find('[data-testid="message-delivery-failure-detail"]').exists()).toBe(false)

    await toggle.trigger('click')
    const detail = marker.get('[data-testid="message-delivery-failure-detail"]')
    expect(detail.get('[data-testid="message-delivery-failure-status"]').text()).toBe('出错')
    expect(detail.text()).toContain('agent is error: model unavailable')
    const hint = detail.get('[data-testid="message-delivery-failure-hint"]').text()
    expect(hint).toContain('管理者')
    expect(hint).toContain('不会自动重启')
  })

  it('marks a Boss -> CoS undelivered message with reason, recipient status and next-step hint', async () => {
    recordFailure({
      deliveryId: 'dlv-cos-1',
      agentId: 'cos-1',
      agentName: 'CoS',
      role: 'cos',
      roomId: 'room-boss',
      messageId: 'm-1',
      messageIds: ['m-1'],
      error: 'agent is error: provider down',
      agentStatus: 'error',
      hint: '由 CoS 管理者处理',
    })
    const wrapper = mountBubble('m-1')
    const marker = wrapper.get('[data-testid="message-delivery-failure"]')
    expect(marker.attributes('role')).toBe('alert')
    expect(wrapper.classes()).toContain('delivery-failed')

    const summary = marker.get('[data-testid="message-delivery-failure-summary"]')
    expect(summary.text()).toContain('CoS')
    expect(summary.text()).toContain('未送达')
    expect(summary.text()).toContain('agent is error: provider down')

    await marker.get('[data-testid="message-delivery-failure-toggle"]').trigger('click')
    const detail = marker.get('[data-testid="message-delivery-failure-detail"]')
    expect(detail.get('[data-testid="message-delivery-failure-status"]').text()).toBe('出错')
    expect(detail.text()).toContain('agent is error: provider down')
    const hint = detail.get('[data-testid="message-delivery-failure-hint"]').text()
    expect(hint).toContain('管理者')
    expect(hint).toContain('不会自动重启')
  })

  it('only marks the message whose id was in messageIds', () => {
    recordFailure({ deliveryId: 'dlv-2', messageId: 'm-2', messageIds: ['m-2'] })
    const other = mountBubble('m-1')
    const target = mountBubble('m-2')
    expect(other.find('[data-testid="message-delivery-failure"]').exists()).toBe(false)
    expect(target.find('[data-testid="message-delivery-failure"]').exists()).toBe(true)
  })

  it('lists every failed recipient of one message and clears once the recipient recovers', async () => {
    recordFailure()
    recordFailure({
      deliveryId: 'dlv-2',
      agentId: 'niuma-2',
      agentName: '阿花',
      agentStatus: 'stopped',
      error: 'agent is stopped',
    })
    const wrapper = mountBubble()
    expect(wrapper.get('[data-testid="message-delivery-failure-summary"]').text()).toContain('阿牛、阿花 未送达')

    await wrapper.get('[data-testid="message-delivery-failure-toggle"]').trigger('click')
    expect(wrapper.findAll('[data-testid="message-delivery-failure-line"]')).toHaveLength(2)
    expect(
      wrapper.findAll('[data-testid="message-delivery-failure-status"]').map((node) => node.text()),
    ).toEqual(['出错', '已停止'])

    useDeliveryFailuresStore().clearAgent('niuma-1')
    useDeliveryFailuresStore().clearAgent('niuma-2')
    await nextTick()
    expect(wrapper.find('[data-testid="message-delivery-failure"]').exists()).toBe(false)
    expect(wrapper.classes()).not.toContain('delivery-failed')
  })

  it('persists the failure across a page refresh (fresh pinia reads localStorage)', () => {
    recordFailure()
    expect(localStorage.getItem('ag.deliveryFailures.v1')).toContain('m-1')

    setActivePinia(createPinia())
    const reloaded = mountBubble('m-1')
    expect(reloaded.find('[data-testid="message-delivery-failure"]').exists()).toBe(true)
    expect(reloaded.get('[data-testid="message-delivery-failure-summary"]').text()).toContain('阿牛 未送达')
  })
})
