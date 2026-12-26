import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import SettingsPage from '../../src/components/SettingsPage.vue'
import { useSettingsStore } from '../../src/stores/settings'
import { useUiStore } from '../../src/stores/ui'
import { hasUnsaved, resetUnsavedRegistry } from '../../src/stores/unsaved'
import { clearPageSettled, waitForPageSettled } from '../../src/lib/pageSettled'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function settingsPayload(autogitEnabled = true) {
  return {
    server: { host: '127.0.0.1', port: 4517 },
    obs: { enabled: true, logLevel: 'info', retentionDays: 7, maxTotalMB: 500 },
    mcp: { toolTimeoutMs: 30000 },
    autogit: { enabled: autogitEnabled, debounceMs: 5000 },
    onboarding: { completed: true },
  }
}

async function mountSettings(
  options: {
    autogitEnabled?: boolean
    cachedSettings?: boolean
    /** Keep /agents pending so the page's initial load does not settle yet. */
    holdAgents?: Promise<void>
  } = {},
) {
  clearPageSettled()
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (url.includes('/settings') && init?.method === 'PATCH') {
      return jsonResponse(503, { ok: false, error: { code: 'INTERNAL', message: '磁盘只读' } })
    }
    if (url.includes('/settings')) {
      return jsonResponse(200, { ok: true, data: settingsPayload(options.autogitEnabled ?? true) })
    }
    if (url.includes('/agents') && options.holdAgents) {
      await options.holdAgents
    }
    return jsonResponse(200, { ok: true, data: {} })
  })
  vi.stubGlobal('fetch', fetchMock)
  if (options.cachedSettings) {
    // A previous visit to Settings already loaded the shared settings store.
    await useSettingsStore().load()
  }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings/:section?', name: 'settings', component: { template: '<div />' } },
      { path: '/rooms', name: 'leaders', component: { template: '<div />' } },
    ],
  })
  await router.push('/settings')
  await router.isReady()
  const onNavigate = vi.fn()
  const wrapper = mount(SettingsPage, {
    props: { route: { name: 'settings' }, onNavigate },
    global: { plugins: [router] },
  })
  await flushPromises()
  await nextTick()
  if (!options.holdAgents) {
    expect(await waitForPageSettled('/settings', { timeoutMs: 1000 })).toBe('ok')
  }
  return { wrapper, router, fetchMock }
}

afterEach(() => {
  resetUnsavedRegistry()
})

describe('SettingsPage unsaved changes', () => {
  it('asks before leaving when settings are dirty, blocks on stay and leaves on confirm', async () => {
    const { wrapper, router } = await mountSettings()
    await wrapper.get('[data-testid="settings-loglevel"]').setValue('debug')
    expect(wrapper.get('[data-testid="settings-dirty-state"]').text()).toContain('有未保存的修改')
    expect(hasUnsaved()).toBe(true)

    const ui = useUiStore()
    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: false })
    await router.push('/rooms')
    expect(ui.confirm).toHaveBeenCalledWith({
      title: '有未保存的修改，离开将丢失。',
      confirmLabel: '离开',
      cancelLabel: '留下',
      danger: true,
    })
    expect(router.currentRoute.value.path).toBe('/settings')
    expect(wrapper.get('[data-testid="settings-dirty-state"]').text()).toContain('有未保存的修改')

    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    await router.push('/rooms')
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('blocks leaving when a child section has unsaved edits', async () => {
    const { wrapper, router } = await mountSettings()
    await wrapper.get('[data-testid="cos-prompt"]').setValue('改过的 CoS 人格')
    expect(wrapper.find('[data-testid="cos-dirty"]').exists()).toBe(true)

    const ui = useUiStore()
    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: false })
    await router.push('/rooms')
    expect(ui.confirm).toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/settings')
  })

  it('does not prompt on leave after loading when saved settings differ from the defaults', async () => {
    // Feedback 145: autogit was saved off, so a clean page must not look dirty.
    const { wrapper, router } = await mountSettings({ autogitEnabled: false })
    expect(wrapper.get('[data-testid="settings-dirty-state"]').text()).toContain('已与 config.toml 同步')
    expect(hasUnsaved()).toBe(false)

    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    await router.push('/rooms')
    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('does not prompt on leave while a revisit reloads cached settings that differ from defaults', async () => {
    // Feedback 145: the store keeps the last visit's settings (autogit off);
    // mounting /settings must not flag the synthetic pending defaults as edits
    // while the page reloads.
    let releaseAgents: () => void = () => {}
    const holdAgents = new Promise<void>((resolve) => {
      releaseAgents = resolve
    })
    const { wrapper, router } = await mountSettings({
      autogitEnabled: false,
      cachedSettings: true,
      holdAgents,
    })
    expect(wrapper.get('[data-testid="settings-dirty-state"]').text()).toContain('已与 config.toml 同步')
    expect(hasUnsaved()).toBe(false)

    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    await router.push('/rooms')
    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/rooms')
    releaseAgents()
    await flushPromises()
  })

  it('does not prompt on leave while the first load is still pending', async () => {
    let releaseAgents: () => void = () => {}
    const holdAgents = new Promise<void>((resolve) => {
      releaseAgents = resolve
    })
    const { router } = await mountSettings({ autogitEnabled: false, holdAgents })
    expect(hasUnsaved()).toBe(false)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    await router.push('/rooms')
    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/rooms')
    releaseAgents()
    await flushPromises()
  })

  it('keeps the draft and shows a retryable error when saving fails', async () => {
    const { wrapper } = await mountSettings()
    const select = wrapper.get<HTMLSelectElement>('[data-testid="settings-loglevel"]')
    await select.setValue('debug')

    await wrapper.get('[data-testid="settings-save"]').trigger('click')
    await flushPromises()
    await nextTick()

    expect(wrapper.get('[data-testid="settings-save-error"]').text()).toContain('磁盘只读')
    expect(wrapper.get('[data-testid="settings-save-error"]').text()).toContain('重试')
    expect(select.element.value).toBe('debug')
    expect(wrapper.get('[data-testid="settings-dirty-state"]').text()).toContain('有未保存的修改')
  })
})
