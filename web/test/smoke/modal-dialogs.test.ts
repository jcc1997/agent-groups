import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listNodes, type ExecutionNode } from '../../src/api/nodes'
import { suggestAgentName } from '../../src/api/agents'
import type { Agent, RuntimeInfo, Skill } from '../../src/api/types'
import CreateLeaderDialog from '../../src/components/leader/CreateLeaderDialog.vue'
import CreateWorkerDialog from '../../src/components/leader/CreateWorkerDialog.vue'
import NiumaDialog from '../../src/components/skills/NiumaDialog.vue'
import SkillEditorDialog from '../../src/components/skills/SkillEditorDialog.vue'
import { useNodesStore } from '../../src/stores/nodes'

vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: vi.fn(), refreshNodeModels: vi.fn() }
})

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return { ...actual, suggestAgentName: vi.fn() }
})

const listNodesMock = vi.mocked(listNodes)
const suggestMock = vi.mocked(suggestAgentName)

const RUNTIMES: RuntimeInfo[] = [
  { id: 'opencode', name: 'OpenCode', state: 'ready', stateRaw: 'ready', models: ['opencode-go/hy4-flash'] },
]

function sampleNode(): ExecutionNode {
  return {
    id: 'node-a',
    name: 'Node A',
    status: 'online',
    version: '1.2.0',
    platform: 'linux',
    arch: 'amd64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    modelsRefresh: true,
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['opencode-go/hy4-flash'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
    ],
  }
}

function worker(): Agent {
  return {
    id: 'worker-1',
    name: '阿牛',
    role: 'niuma',
    runtime: 'OpenCode',
    model: 'opencode-go/hy4-flash',
    status: 'idle',
    statusRaw: 'idle',
    nodeId: 'node-a',
    effectiveConfig: {
      role: 'niuma',
      runtime: 'opencode',
      model: 'opencode-go/hy4-flash',
      prompt: '负责实现与自测',
      skills: [],
      inheritLeaderConfig: true,
    },
  } as unknown as Agent
}

function sampleSkill(): Skill {
  return {
    id: 'my-skill',
    slug: 'my-skill',
    name: 'My Skill',
    description: 'desc',
    body: 'body',
    defaultSelected: false,
    enabled: true,
  }
}

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

function tabbables(root: Element): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
    (element) => element.getAttribute('tabindex') !== '-1',
  )
}

function pressKey(key: string, init: KeyboardEventInit = {}): KeyboardEvent {
  const target = (document.activeElement as HTMLElement | null) ?? document.body
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init })
  target.dispatchEvent(event)
  return event
}

function createTrigger(): HTMLButtonElement {
  const button = document.createElement('button')
  button.type = 'button'
  button.textContent = '打开弹窗'
  document.body.appendChild(button)
  button.focus()
  expect(document.activeElement).toBe(button)
  return button
}

function newPinia(): Pinia {
  const pinia = createPinia()
  setActivePinia(pinia)
  return pinia
}

function currentDialog(): HTMLElement {
  const dialog = document.querySelector<HTMLElement>('[role="dialog"]')
  expect(dialog).not.toBeNull()
  return dialog!
}

function expectDialogSemantics(dialog: HTMLElement, title: string): void {
  expect(dialog.getAttribute('role')).toBe('dialog')
  expect(dialog.getAttribute('aria-modal')).toBe('true')
  const labelledBy = dialog.getAttribute('aria-labelledby')
  expect(labelledBy).toBeTruthy()
  const titleElement = document.getElementById(labelledBy!)
  expect(titleElement).not.toBeNull()
  expect(titleElement!.textContent).toContain(title)
}

async function expectTabTrap(dialog: HTMLElement): Promise<void> {
  const focusable = tabbables(dialog)
  expect(focusable.length).toBeGreaterThan(1)
  const first = focusable[0]!
  const last = focusable[focusable.length - 1]!

  last.focus()
  const forward = pressKey('Tab')
  expect(forward.defaultPrevented).toBe(true)
  expect(document.activeElement).toBe(first)

  first.focus()
  const backward = pressKey('Tab', { shiftKey: true })
  expect(backward.defaultPrevented).toBe(true)
  expect(document.activeElement).toBe(last)

  // Focus on an intermediate control keeps the browser's default Tab order.
  if (focusable.length > 2) {
    focusable[1]!.focus()
    const middle = pressKey('Tab')
    expect(middle.defaultPrevented).toBe(false)
  }

  // A stray focus outside the dialog is pulled back in on Tab / Shift+Tab.
  const outside = document.createElement('button')
  document.body.appendChild(outside)
  outside.focus()
  pressKey('Tab')
  expect(document.activeElement).toBe(first)
  outside.focus()
  pressKey('Tab', { shiftKey: true })
  expect(document.activeElement).toBe(last)
  outside.remove()
}

interface DialogScenario {
  name: string
  title: string
  initialFocusTestId: string
  mount: (onClose: () => void) => Promise<VueWrapper>
}

function scenarios(): DialogScenario[] {
  return [
    {
      name: 'CreateLeaderDialog',
      title: '创建 leader',
      initialFocusTestId: 'dialog-name-input',
      mount: async (onClose) => {
        const pinia = newPinia()
        listNodesMock.mockResolvedValue([sampleNode()])
        const store = useNodesStore(pinia)
        store.nodes = [sampleNode()]
        store.loaded = true
        const wrapper = mount(CreateLeaderDialog, {
          props: { runtimes: RUNTIMES, submitting: false, error: '', onClose, onSubmit: vi.fn() },
          global: { plugins: [pinia] },
          attachTo: document.body,
        })
        await flushPromises()
        return wrapper
      },
    },
    {
      name: 'CreateWorkerDialog',
      title: '创建 niuma',
      initialFocusTestId: 'worker-name-input',
      mount: async (onClose) => {
        const pinia = newPinia()
        listNodesMock.mockResolvedValue([sampleNode()])
        const wrapper = mount(CreateWorkerDialog, {
          props: { leader: worker(), runtimes: RUNTIMES, onClose },
          global: { plugins: [pinia] },
          attachTo: document.body,
        })
        await flushPromises()
        return wrapper
      },
    },
    {
      name: 'NiumaDialog',
      title: '配置 niuma',
      initialFocusTestId: 'niuma-config-name',
      mount: async (onClose) => {
        const pinia = newPinia()
        listNodesMock.mockResolvedValue([sampleNode()])
        const wrapper = mount(NiumaDialog, {
          props: {
            member: worker(),
            runtimes: RUNTIMES,
            projects: [],
            skills: [],
            submitting: false,
            error: '',
            onClose,
            onSubmit: vi.fn(),
          },
          global: { plugins: [pinia] },
          attachTo: document.body,
        })
        await flushPromises()
        return wrapper
      },
    },
    {
      name: 'SkillEditorDialog',
      title: '新建 skill',
      initialFocusTestId: 'skill-name-input',
      mount: async (onClose) => {
        const pinia = newPinia()
        const wrapper = mount(SkillEditorDialog, {
          props: { skill: null, onClose, onSaved: vi.fn() },
          global: { plugins: [pinia] },
          attachTo: document.body,
        })
        await flushPromises()
        return wrapper
      },
    },
  ]
}

beforeEach(() => {
  listNodesMock.mockResolvedValue([sampleNode()])
  suggestMock.mockResolvedValue({ slug: 'gen', name: 'Generated' })
})

for (const scenario of scenarios()) {
  describe(`${scenario.name} modal accessibility`, () => {
    it('exposes dialog semantics and moves initial focus inside the dialog', async () => {
      const trigger = createTrigger()
      const wrapper = await scenario.mount(vi.fn())
      await flushPromises()
      const dialog = currentDialog()
      expectDialogSemantics(dialog, scenario.title)
      const target = dialog.querySelector<HTMLElement>(
        `[data-testid="${scenario.initialFocusTestId}"]`,
      )
      expect(target).not.toBeNull()
      expect(document.activeElement).toBe(target)
      expect(document.activeElement).not.toBe(trigger)
      wrapper.unmount()
    })

    it('closes on Escape and restores focus to the trigger after unmount', async () => {
      const trigger = createTrigger()
      const onClose = vi.fn()
      const wrapper = await scenario.mount(onClose)
      await flushPromises()
      const dialog = currentDialog()
      expect(dialog.contains(document.activeElement)).toBe(true)

      const event = pressKey('Escape')
      expect(event.defaultPrevented).toBe(true)
      expect(onClose).toHaveBeenCalledTimes(1)

      wrapper.unmount()
      await nextTick()
      expect(document.activeElement).toBe(trigger)
    })

    it('traps Tab and Shift+Tab inside the dialog', async () => {
      createTrigger()
      const wrapper = await scenario.mount(vi.fn())
      await flushPromises()
      await expectTabTrap(currentDialog())
      wrapper.unmount()
    })
  })
}

describe('SkillEditorDialog modal accessibility in edit mode', () => {
  it('labels the dialog as editing and focuses the title input', async () => {
    const pinia = newPinia()
    const trigger = createTrigger()
    const onClose = vi.fn()
    const wrapper = mount(SkillEditorDialog, {
      props: { skill: sampleSkill(), onClose, onSaved: vi.fn() },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    await flushPromises()
    const dialog = currentDialog()
    expectDialogSemantics(dialog, '编辑 skill')
    const title = dialog.querySelector<HTMLElement>('[data-testid="skill-name-input"]')
    expect(document.activeElement).toBe(title)

    pressKey('Escape')
    expect(onClose).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    await nextTick()
    expect(document.activeElement).toBe(trigger)
  })
})

describe('modal stacking with a separately rendered dialog', () => {
  it('ignores Escape and Tab while a foreign dialog above holds focus', async () => {
    const pinia = newPinia()
    createTrigger()
    const onClose = vi.fn()
    const wrapper = mount(SkillEditorDialog, {
      props: { skill: null, onClose, onSaved: vi.fn() },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    await flushPromises()

    const foreign = document.createElement('div')
    foreign.setAttribute('role', 'dialog')
    foreign.setAttribute('aria-modal', 'true')
    const foreignButton = document.createElement('button')
    foreignButton.type = 'button'
    foreignButton.textContent = '嵌套弹窗'
    foreign.appendChild(foreignButton)
    document.body.appendChild(foreign)
    foreignButton.focus()

    const escape = pressKey('Escape')
    expect(escape.defaultPrevented).toBe(false)
    expect(onClose).not.toHaveBeenCalled()

    const tab = pressKey('Tab')
    expect(tab.defaultPrevented).toBe(false)
    expect(document.activeElement).toBe(foreignButton)

    wrapper.unmount()
  })
})
