import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { Agent, AgentStatus, ChatMessage } from '../../src/api/types'
import { buildLeaderViews, isArchivedAgent, messageViews, resolveActiveLeaderId } from '../../src/lib/leaderView'
import DesktopLeaderIndex from '../../src/components/leader/DesktopLeaderIndex.vue'
import MobileLeaderIndex from '../../src/components/leader/MobileLeaderIndex.vue'

function makeAgent(id: string, role: string, statusRaw: string, status: AgentStatus = 'idle'): Agent {
  return {
    id,
    name: id.toUpperCase(),
    role,
    runtime: 'dsh',
    status,
    statusRaw,
  }
}

const active = makeAgent('active-leader', 'leader', 'idle')
const archived = makeAgent('archived-leader', 'leader', 'archived', 'stopped')
const stopped = makeAgent('stopped-leader', 'leader', 'stopped', 'stopped')
const niuma = makeAgent('niuma-1', 'niuma', 'idle')
const secretary = makeAgent('secretary', 'secretary', 'idle')

describe('buildLeaderViews archived filter', () => {
  it('hides archived leaders by default but keeps active/stopped ones', () => {
    const views = buildLeaderViews([active, archived, stopped, niuma, secretary])
    expect(views.map((view) => view.id)).toEqual(['active-leader', 'stopped-leader'])
  })

  it('includes archived leaders on request (with an archived marker) and still excludes niuma/secretary', () => {
    const views = buildLeaderViews([active, archived, niuma, secretary], [], {}, { includeArchived: true })
    expect(views.map((view) => view.id)).toEqual(['active-leader', 'archived-leader'])
    expect(views[0].archived).toBe(false)
    expect(views[1].archived).toBe(true)
  })

  it('treats only statusRaw=archived as archived, case-insensitively', () => {
    expect(isArchivedAgent({ statusRaw: 'archived' })).toBe(true)
    expect(isArchivedAgent({ statusRaw: 'Archived' })).toBe(true)
    expect(isArchivedAgent({ statusRaw: 'stopped' })).toBe(false)
    expect(isArchivedAgent({ statusRaw: 'idle' })).toBe(false)
    expect(isArchivedAgent({ statusRaw: '' })).toBe(false)
  })
})

describe('resolveActiveLeaderId', () => {
  const rows = buildLeaderViews([active, stopped])

  it('keeps an explicit route leader even when the row list hides it', () => {
    // The e2e regression: the open leader is archived, so it leaves the rows;
    // the selection must not silently fall back to another agent.
    expect(resolveActiveLeaderId(rows, 'active-leader', 'archived-leader')).toBe('archived-leader')
    expect(resolveActiveLeaderId([], '', 'archived-leader')).toBe('archived-leader')
  })

  it('keeps the current selection while it is visible', () => {
    expect(resolveActiveLeaderId(rows, 'stopped-leader')).toBe('stopped-leader')
  })

  it('falls back to the first row only without a route id', () => {
    expect(resolveActiveLeaderId(rows, 'archived-leader')).toBe('active-leader')
    expect(resolveActiveLeaderId(rows, '')).toBe('active-leader')
    expect(resolveActiveLeaderId([], '')).toBe('')
  })
})

describe('leader index archived toggle', () => {
  const archivedView = buildLeaderViews([archived], [], {}, { includeArchived: true })[0]

  const baseProps = () => ({
    leaders: [archivedView],
    leaderSites: {},
    secretary: null,
    activeId: '',
    showArchived: false,
    archivedCount: 1,
    onToggleArchived: vi.fn(),
    onSelect: vi.fn(),
    onSelectSecretary: vi.fn(),
    onCreateSecretary: vi.fn(),
  })

  function mountDesktop(props: Record<string, unknown>) {
    return mount(DesktopLeaderIndex, {
      props: { ...props, onClickIndex: vi.fn(), onFocusList: vi.fn(), onPointerDown: vi.fn() },
    })
  }

  it('desktop: renders the toggle and toggles on click', async () => {
    const props = baseProps()
    const wrapper = mountDesktop(props)
    const toggle = wrapper.get('[data-testid="leader-toggle-archived"]')
    expect(toggle.text()).toBe('显示已归档 (1)')
    await toggle.trigger('click')
    expect(props.onToggleArchived).toHaveBeenCalledTimes(1)
  })

  it('desktop: marks archived rows only while the archived filter is on', async () => {
    const wrapper = mountDesktop(baseProps())
    expect(wrapper.find('[data-testid="leader-archived"]').exists()).toBe(false)
    await wrapper.setProps({ showArchived: true })
    expect(wrapper.get('[data-testid="leader-archived"]').text()).toBe('已归档')
  })

  it('mobile: renders the toggle in its "hide" state and archived badge', () => {
    const wrapper = mount(MobileLeaderIndex, {
      props: { ...baseProps(), showArchived: true },
    })
    expect(wrapper.get('[data-testid="leader-toggle-archived"]').text()).toBe('隐藏已归档')
    expect(wrapper.get('[data-testid="leader-archived"]').text()).toBe('已归档')
  })

  it('hides the toggle when there is nothing archived', () => {
    const wrapper = mount(MobileLeaderIndex, {
      props: { ...baseProps(), leaders: [buildLeaderViews([active])[0]], archivedCount: 0 },
    })
    expect(wrapper.find('[data-testid="leader-toggle-archived"]').exists()).toBe(false)
  })
})

describe('messageViews acceptance decision absorption', () => {
  const ctx = { leaderId: 'leader-1', leaderName: 'Leader' }

  function chatMessage(partial: Partial<ChatMessage> & Pick<ChatMessage, 'id' | 'kind'>): ChatMessage {
    return { seq: 1, author: 'leader-1', text: '', data: {}, ...partial }
  }

  it('hides a settled decision that resolved an acceptance card in the same stream', () => {
    const views = messageViews(
      [
        chatMessage({
          id: 'msg_acc',
          kind: 'acceptance',
          card: { kind: 'acceptance', id: 'msg_acc', title: '验收：X', status: 'approved' },
        }),
        chatMessage({
          id: 'msg_dec',
          kind: 'decision',
          author: 'boss',
          authorKind: 'boss',
          data: { refMessageId: 'msg_acc', decision: 'approved', note: 'ok' },
        }),
      ],
      ctx,
    )
    expect(views.top.map((m) => m.id)).toEqual(['msg_acc'])
  })

  it('keeps optimistic/failed decisions and decisions without a matching card', () => {
    const pending = chatMessage({ id: 'msg_pending', kind: 'decision', data: { refMessageId: 'msg_acc' }, pending: true })
    const failed = chatMessage({ id: 'msg_failed', kind: 'decision', data: { refMessageId: 'msg_acc' }, failed: true })
    const unmatched = chatMessage({ id: 'msg_other', kind: 'decision', data: { refMessageId: 'msg_missing' } })
    const views = messageViews(
      [
        chatMessage({
          id: 'msg_acc',
          kind: 'acceptance',
          card: { kind: 'acceptance', id: 'msg_acc', title: '验收：X', status: 'pending' },
        }),
        pending,
        failed,
        unmatched,
      ],
      ctx,
    )
    expect(views.top.map((m) => m.id)).toEqual(['msg_acc', 'msg_pending', 'msg_failed', 'msg_other'])
  })
})
