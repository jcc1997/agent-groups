import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useUiStore } from '../../src/stores/ui'

// The store under test is the real `ui` store. `test/setup.ts` installs a
// fresh Pinia before every test, so assertions on the initial state also
// catch leaked state.
describe('ui store (real Pinia store)', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  it('toggles the theme, applies it to <html> and persists it', () => {
    const ui = useUiStore()
    expect(ui.dark).toBe(false)

    ui.toggleTheme()
    expect(ui.dark).toBe(true)
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(localStorage.getItem('ag.theme')).toBe('dark')

    ui.toggleTheme()
    expect(ui.dark).toBe(false)
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(localStorage.getItem('ag.theme')).toBe('light')
  })

  it('restores a persisted theme choice when the store is created', () => {
    localStorage.setItem('ag.theme', 'dark')

    const ui = useUiStore()

    expect(ui.dark).toBe(true)
  })

  it('adds toasts and auto-dismisses them after 2.6s, preserving the other tone', () => {
    const ui = useUiStore()
    expect(ui.toasts).toEqual([])

    ui.toast('已保存')
    vi.advanceTimersByTime(1000)
    ui.toast('保存失败', 'error')
    expect(ui.toasts).toMatchObject([
      { id: 1, message: '已保存', tone: 'ok' },
      { id: 2, message: '保存失败', tone: 'error' },
    ])

    vi.advanceTimersByTime(1599)
    expect(ui.toasts).toHaveLength(2)

    vi.advanceTimersByTime(1)
    expect(ui.toasts.map((item) => item.message)).toEqual(['保存失败'])

    vi.advanceTimersByTime(1000)
    expect(ui.toasts).toEqual([])
  })

  it('opens confirm with its options and resolves the pending promise', async () => {
    const ui = useUiStore()
    expect(ui.isConfirmOpen).toBe(false)

    const pending = ui.confirm({
      title: '删除这个 leader？',
      body: '会同时停止它的 leader 会话。',
      danger: true,
      note: { label: '原因', required: true },
    })

    expect(ui.isConfirmOpen).toBe(true)
    expect(ui.confirmRequest).toMatchObject({ title: '删除这个 leader？', danger: true })
    expect(ui.confirmRequest?.note).toEqual({ label: '原因', required: true })

    ui.resolveConfirm({ ok: true, note: '不再需要' })

    await expect(pending).resolves.toEqual({ ok: true, note: '不再需要' })
    expect(ui.isConfirmOpen).toBe(false)
    expect(ui.confirmRequest).toBeNull()
  })

  it('isolates independent Pinia instances from each other', () => {
    const first = useUiStore()
    first.toggleTheme()
    first.toast('first')
    expect(localStorage.getItem('ag.theme')).toBe('dark')

    // The theme preference is persisted by design, so clear it before checking
    // that the second Pinia instance has its own (unleaked) reactive state.
    localStorage.removeItem('ag.theme')
    setActivePinia(createPinia())
    const second = useUiStore()

    expect(second.dark).toBe(false)
    expect(second.toasts).toEqual([])
    second.toast('second')
    expect(second.toasts.map((item) => item.message)).toEqual(['second'])
    expect(first.toasts.map((item) => item.message)).toEqual(['first'])
  })

  it('starts the next test from clean Pinia, theme and storage state', () => {
    // Previous test -- and every test's afterEach in test/setup.ts -- must have
    // left no store, <html data-theme>, or localStorage value behind.
    const ui = useUiStore()
    expect(ui.dark).toBe(false)
    expect(ui.toasts).toEqual([])
    expect(ui.isConfirmOpen).toBe(false)
    expect(document.documentElement.dataset.theme).toBeUndefined()
    expect(localStorage.getItem('ag.theme')).toBeNull()
  })
})
