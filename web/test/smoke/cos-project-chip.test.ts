import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import BossConversation from '../../src/components/BossConversation.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import type { LeaderMessage } from '../../src/lib/leaderView'
import type { CoS } from '../../src/types'

function mountBossBubble(props: Record<string, unknown> = {}) {
  return mount(MessageBubble, {
    props: {
      messageId: 'm1',
      name: '你',
      role: 'Boss',
      tone: 'boss',
      text: '这个先做',
      content: ['这个先做'],
      ...props,
    },
  })
}

describe('CoS Boss message project chip (#102 T2)', () => {
  it('shows the project chip from structured message data without touching the body', () => {
    const wrapper = mountBossBubble({
      data: { projectId: 'p2', projectName: 'Other Project' },
    })
    const chip = wrapper.get('[data-testid="message-project-chip"]')
    expect(chip.text()).toContain('Other Project')
    expect(chip.attributes('title')).toBe('项目：Other Project')
    expect(wrapper.get('[data-testid="message-text"]').text()).toBe('这个先做')
    expect(wrapper.text()).not.toContain('{project:')
  })

  it('strips a legacy {project: …} prefix from the body and renders the same chip', () => {
    const legacy = '{project: Agent Groups} 旧消息正文'
    const wrapper = mountBossBubble({ text: legacy, content: [legacy] })
    expect(wrapper.get('[data-testid="message-project-chip"]').text()).toContain('Agent Groups')
    const body = wrapper.get('[data-testid="message-text"]').text()
    expect(body).toBe('旧消息正文')
    expect(body).not.toContain('{project:')
    expect(wrapper.text()).not.toContain('{project:')
  })

  it('shows no chip for a message without project context', () => {
    const wrapper = mountBossBubble()
    expect(wrapper.find('[data-testid="message-project-chip"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-text"]').text()).toBe('这个先做')
  })

  it('only shows the chip on Boss messages', () => {
    const wrapper = mountBossBubble({
      tone: 'cos',
      name: 'CoS',
      role: 'CoS',
      data: { projectId: 'p1', projectName: 'Agent Groups' },
    })
    expect(wrapper.find('[data-testid="message-project-chip"]').exists()).toBe(false)
  })

  it('falls back to the project id when only projectId is present', () => {
    const wrapper = mountBossBubble({ data: { projectId: 'p9' } })
    expect(wrapper.get('[data-testid="message-project-chip"]').text()).toContain('p9')
  })
})

describe('BossConversation wires project context to Boss message chips', () => {
  const cos: CoS = {
    id: 'cos-1',
    name: 'CoS',
    runtime: 'dsh',
    skills: [],
    status: 'idle',
    messages: [],
  }

  it('shows the chip on a structured Boss message and hides legacy prefix text', () => {
    const legacy = '{project: Legacy Project} 老消息'
    const messages: LeaderMessage[] = [
      {
        id: 'm1',
        from: 'boss',
        name: '你',
        text: '新消息',
        content: ['新消息'],
        data: { projectId: 'p1', projectName: 'Agent Groups' },
        seq: 1,
      },
      { id: 'm2', from: 'boss', name: '你', text: legacy, content: [legacy], seq: 2 },
      { id: 'm3', from: 'cos', name: 'CoS', text: '收到', content: ['收到'], seq: 3 },
    ]
    const wrapper = mount(BossConversation, {
      props: { cos, roomId: 'room-boss', messages, onSend: vi.fn() },
    })
    expect(
      wrapper.get('[data-message-id="m1"] [data-testid="message-project-chip"]').text(),
    ).toContain('Agent Groups')
    expect(
      wrapper.get('[data-message-id="m2"] [data-testid="message-project-chip"]').text(),
    ).toContain('Legacy Project')
    expect(wrapper.get('[data-message-id="m2"] [data-testid="message-text"]').text()).toBe('老消息')
    expect(
      wrapper.find('[data-message-id="m3"] [data-testid="message-project-chip"]').exists(),
    ).toBe(false)
    expect(wrapper.text()).not.toContain('{project:')
  })
})
