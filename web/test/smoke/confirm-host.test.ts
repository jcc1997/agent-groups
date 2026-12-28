import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import ConfirmHost from '../../src/components/ui/ConfirmHost.vue'
import SkillEditorDialog from '../../src/components/skills/SkillEditorDialog.vue'
import { useUiStore } from '../../src/stores/ui'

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
  button.textContent = '触发确认'
  document.body.appendChild(button)
  button.focus()
  expect(document.activeElement).toBe(button)
  return button
}

function setup() {
  const pinia = createPinia()
  setActivePinia(pinia)
  const ui = useUiStore(pinia)
  const host = mount(ConfirmHost, {
    global: { plugins: [pinia] },
    attachTo: document.body,
  })
  return { pinia, ui, host }
}

function currentDialog(): HTMLElement {
  const dialog = document.querySelector<HTMLElement>('[role="dialog"]')
  expect(dialog).not.toBeNull()
  return dialog!
}

describe('ConfirmHost modal accessibility', () => {
  it('focuses the note field, labels the dialog, and Escape cancels', async () => {
    const { ui, host } = setup()
    const trigger = createTrigger()
    const pending = ui.confirm({
      title: '停止 Leader？',
      body: '进行中的回复会中断。',
      danger: true,
      note: { label: '原因', required: true },
    })
    await flushPromises()

    const dialog = currentDialog()
    expect(dialog.getAttribute('aria-modal')).toBe('true')
    const labelledBy = dialog.getAttribute('aria-labelledby')
    expect(labelledBy).toBeTruthy()
    expect(document.getElementById(labelledBy!)?.textContent).toContain('停止 Leader？')
    const describedBy = dialog.getAttribute('aria-describedby')
    expect(describedBy).toBeTruthy()
    expect(document.getElementById(describedBy!)?.textContent).toContain('进行中的回复会中断。')

    const note = dialog.querySelector<HTMLElement>('[data-testid="confirm-note-input"]')
    expect(note).not.toBeNull()
    expect(document.activeElement).toBe(note)
    expect(document.activeElement).not.toBe(trigger)

    const event = pressKey('Escape')
    expect(event.defaultPrevented).toBe(true)
    await expect(pending).resolves.toEqual({ ok: false })
    await flushPromises()
    expect(document.querySelector('[data-testid="confirm-dialog"]')).toBeNull()
    expect(document.activeElement).toBe(trigger)
    host.unmount()
  })

  it('without a note moves initial focus to the first focusable control inside the dialog', async () => {
    const { ui, host } = setup()
    const trigger = createTrigger()
    const pending = ui.confirm({ title: '归档 issue？', body: '可以在归档中恢复。' })
    await flushPromises()

    const dialog = currentDialog()
    const focusable = tabbables(dialog)
    expect(focusable.length).toBeGreaterThan(0)
    expect(document.activeElement).toBe(focusable[0])
    expect(document.activeElement).not.toBe(trigger)
    expect(dialog.contains(document.activeElement)).toBe(true)

    ui.resolveConfirm({ ok: false })
    await pending
    host.unmount()
  })

  it('traps Tab and Shift+Tab inside the confirm dialog', async () => {
    const { ui, host } = setup()
    createTrigger()
    const pending = ui.confirm({ title: '删除 skill？', body: '删除后不可恢复。', danger: true })
    await flushPromises()

    const dialog = currentDialog()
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

    if (focusable.length > 2) {
      focusable[1]!.focus()
      const middle = pressKey('Tab')
      expect(middle.defaultPrevented).toBe(false)
    }

    const outside = document.createElement('button')
    document.body.appendChild(outside)
    outside.focus()
    pressKey('Tab')
    expect(document.activeElement).toBe(first)
    outside.focus()
    pressKey('Tab', { shiftKey: true })
    expect(document.activeElement).toBe(last)
    outside.remove()

    ui.resolveConfirm({ ok: false })
    await pending
    host.unmount()
  })

  it('re-focuses the new request when one confirm replaces another', async () => {
    const { ui, host } = setup()
    createTrigger()
    const first = ui.confirm({ title: '第一个确认', note: { label: '原因' } })
    await flushPromises()
    expect(document.activeElement).toBe(
      currentDialog().querySelector('[data-testid="confirm-note-input"]'),
    )

    const second = ui.confirm({ title: '第二个确认' })
    await flushPromises()
    await expect(first).resolves.toEqual({ ok: false })
    const dialog = currentDialog()
    const labelledBy = dialog.getAttribute('aria-labelledby')!
    expect(document.getElementById(labelledBy)?.textContent).toContain('第二个确认')
    expect(document.activeElement).toBe(tabbables(dialog)[0])

    ui.resolveConfirm({ ok: false })
    await second
    host.unmount()
  })

  it('resolves cancel and restores focus when the cancel button is clicked', async () => {
    const { ui, host } = setup()
    const trigger = createTrigger()
    const pending = ui.confirm({ title: '重启？' })
    await flushPromises()

    const dialog = currentDialog()
    const cancel = dialog.querySelector<HTMLButtonElement>('[data-testid="confirm-cancel"]')
    expect(cancel).not.toBeNull()
    cancel!.click()
    await expect(pending).resolves.toEqual({ ok: false })
    await flushPromises()
    expect(document.activeElement).toBe(trigger)
    host.unmount()
  })

  it('calls onDismiss only for close/backdrop/Escape, not the cancel button', async () => {
    const { ui, host } = setup()
    const onDismiss = vi.fn()

    const first = ui.confirm({ title: '选择', cancelLabel: '等它空下来', onDismiss })
    await flushPromises()
    currentDialog().querySelector<HTMLButtonElement>('[data-testid="confirm-cancel"]')!.click()
    await expect(first).resolves.toEqual({ ok: false })
    expect(onDismiss).not.toHaveBeenCalled()

    const second = ui.confirm({ title: '选择', onDismiss })
    await flushPromises()
    pressKey('Escape')
    await expect(second).resolves.toEqual({ ok: false })
    expect(onDismiss).toHaveBeenCalledTimes(1)

    const third = ui.confirm({ title: '选择', onDismiss })
    await flushPromises()
    document.querySelector<HTMLButtonElement>('[data-testid="confirm-dialog"] .create-close')!.click()
    await expect(third).resolves.toEqual({ ok: false })
    expect(onDismiss).toHaveBeenCalledTimes(2)

    const fourth = ui.confirm({ title: '选择', onDismiss })
    await flushPromises()
    const backdrop = document.querySelector<HTMLElement>('[data-testid="confirm-dialog"]')!
    backdrop.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await expect(fourth).resolves.toEqual({ ok: false })
    expect(onDismiss).toHaveBeenCalledTimes(3)
    host.unmount()
  })

  it('stacks above a dialog: Escape closes only the top confirm and restores its trigger', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const ui = useUiStore(pinia)
    const mountHost = mount(ConfirmHost, {
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    const onClose = vi.fn()
    const editor = mount(SkillEditorDialog, {
      props: { skill: null, onClose, onSaved: vi.fn() },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    await flushPromises()

    const cancel = editor.find('[data-testid="skill-cancel"]')
    const trigger = cancel.element as HTMLElement
    trigger.focus()
    expect(document.activeElement).toBe(trigger)

    const pending = ui.confirm({ title: '放弃编辑？', body: '未保存的修改会丢失。' })
    await flushPromises()

    const confirmDialog = currentDialog()
    expect(document.activeElement).not.toBe(trigger)
    expect(confirmDialog.contains(document.activeElement)).toBe(true)

    // Tab stays trapped in the top confirm dialog.
    const focusable = tabbables(confirmDialog)
    focusable[focusable.length - 1]!.focus()
    pressKey('Tab')
    expect(document.activeElement).toBe(focusable[0])

    // First Escape only cancels the confirm; the editor stays open.
    pressKey('Escape')
    await expect(pending).resolves.toEqual({ ok: false })
    await flushPromises()
    expect(onClose).not.toHaveBeenCalled()
    expect(document.querySelector('[data-testid="skill-editor"]')).not.toBeNull()
    expect(document.activeElement).toBe(trigger)

    // Second Escape reaches the editor dialog underneath.
    pressKey('Escape')
    expect(onClose).toHaveBeenCalledTimes(1)

    mountHost.unmount()
    editor.unmount()
  })
})
