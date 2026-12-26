import { defineComponent, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useUnsavedChanges } from '../../src/composables/useUnsavedChanges'
import { useUiStore } from '../../src/stores/ui'
import {
  hasUnsaved,
  anyDirty,
  resetUnsavedRegistry,
  unsavedRegistrationCount,
} from '../../src/stores/unsaved'

const CONFIRM_TITLE = '有未保存的修改，离开将丢失。'

async function mountHost(initialDirty: boolean) {
  const dirty = ref(initialDirty)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: { template: '<div />' } },
      { path: '/next', name: 'next', component: { template: '<div />' } },
    ],
  })
  await router.push('/')
  await router.isReady()
  const Host = defineComponent({
    setup() {
      return { dirty, ...useUnsavedChanges(dirty) }
    },
    template: '<div />',
  })
  const wrapper = mount(Host, { global: { plugins: [router] } })
  const ui = useUiStore()
  return { dirty, router, wrapper, ui }
}

type HostVm = { confirmLeave: (overrides?: Record<string, unknown>) => Promise<boolean>; allowLeave: boolean }

describe('useUnsavedChanges', () => {
  it('asks before leaving while dirty and blocks navigation when the boss stays', async () => {
    const { router, ui } = await mountHost(true)
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: false })

    await router.push('/next')

    expect(confirm).toHaveBeenCalledWith({
      title: CONFIRM_TITLE,
      confirmLabel: '离开',
      cancelLabel: '留下',
      danger: true,
    })
    expect(router.currentRoute.value.path).toBe('/')
  })

  it('lets navigation through once the boss confirms leaving', async () => {
    const { router, ui, wrapper } = await mountHost(true)
    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })

    await router.push('/next')

    expect(router.currentRoute.value.path).toBe('/next')
    expect((wrapper.vm as unknown as HostVm).allowLeave).toBe(true)
  })

  it('does not prompt when there are no unsaved changes', async () => {
    const { router, ui } = await mountHost(false)
    const confirm = vi.spyOn(ui, 'confirm')

    await router.push('/next')

    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/next')
  })

  it('uses the same confirmation for non-route leave actions', async () => {
    const { ui, wrapper } = await mountHost(true)
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValueOnce({ ok: false }).mockResolvedValueOnce({ ok: true })
    const vm = wrapper.vm as unknown as HostVm

    await expect(vm.confirmLeave()).resolves.toBe(false)
    await expect(vm.confirmLeave()).resolves.toBe(true)
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(confirm).toHaveBeenNthCalledWith(1, {
      title: CONFIRM_TITLE,
      confirmLabel: '离开',
      cancelLabel: '留下',
      danger: true,
    })
  })

  it('prevents beforeunload while dirty and stops after unmount', async () => {
    const { wrapper, dirty } = await mountHost(true)

    const blocked = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(blocked)
    expect(blocked.defaultPrevented).toBe(true)

    dirty.value = false
    const clean = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(clean)
    expect(clean.defaultPrevented).toBe(false)

    dirty.value = true
    wrapper.unmount()
    const afterUnmount = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(afterUnmount)
    expect(afterUnmount.defaultPrevented).toBe(false)
  })

  it('removes the route guard on unmount', async () => {
    const { wrapper, router, ui } = await mountHost(true)
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })

    wrapper.unmount()
    await router.push('/next')

    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/next')
  })
})


describe('global unsaved registry', () => {
  afterEach(() => {
    resetUnsavedRegistry()
  })

  it('registers a mounted dirty getter and unregisters it on unmount', async () => {
    const { dirty, wrapper } = await mountHost(true)
    expect(hasUnsaved()).toBe(true)
    expect(anyDirty()).toBe(true)
    expect(unsavedRegistrationCount()).toBe(1)

    dirty.value = false
    expect(hasUnsaved()).toBe(false)
    dirty.value = true
    expect(hasUnsaved()).toBe(true)

    wrapper.unmount()
    expect(hasUnsaved()).toBe(false)
    expect(unsavedRegistrationCount()).toBe(0)
  })

  it('reports clean when allowLeave was granted, so confirmed navigation proceeds without a second prompt', async () => {
    const { dirty, wrapper, ui, router } = await mountHost(true)
    const vm = wrapper.vm as unknown as HostVm
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    expect(hasUnsaved()).toBe(true)
    expect(dirty.value).toBe(true)

    await expect(vm.confirmLeave()).resolves.toBe(true)
    expect(hasUnsaved()).toBe(false)
    await router.push('/next')
    expect(router.currentRoute.value.path).toBe('/next')
    expect(confirm).toHaveBeenCalledTimes(1)
  })
})
