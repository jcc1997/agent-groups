import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { MetaInfo } from '../../src/api/types'
import GlobalNav from '../../src/components/GlobalNav.vue'
import {
  canViewDashboardRole,
  defaultHomePath,
  setDashboardAccess,
} from '../../src/lib/dashboardAccess'
import router, { routeMeta } from '../../src/router'
import { useMetaStore } from '../../src/stores/meta'

function setViewer(role?: string, kind?: string): void {
  const store = useMetaStore()
  store.meta = {
    version: '1',
    logs: {},
    runtimes: [],
    ...(role || kind ? { viewer: { ...(kind ? { kind } : {}), ...(role ? { role } : {}) } } : {}),
  } as MetaInfo
}

function mountNav() {
  return mount(GlobalNav, { props: { active: 'leaders', onNavigate: vi.fn() } })
}

afterEach(() => {
  setDashboardAccess(true)
  useMetaStore().reset()
})

describe('dashboard access rules', () => {
  it('allows Boss/CoS and keeps the Boss UI default when the hub has no viewer info', () => {
    expect(canViewDashboardRole('boss')).toBe(true)
    expect(canViewDashboardRole('cos')).toBe(true)
    expect(canViewDashboardRole('COS')).toBe(true)
    expect(canViewDashboardRole('')).toBe(true)
    expect(canViewDashboardRole(undefined)).toBe(true)
    expect(canViewDashboardRole('leader')).toBe(false)
    expect(canViewDashboardRole('niuma')).toBe(false)
  })

  it('shows the nav entry only for Boss/CoS and hides it for other roles', () => {
    setViewer('boss', 'boss')
    expect(mountNav().find('[data-testid="nav-dashboard"]').exists()).toBe(true)

    setViewer('cos', 'agent')
    expect(mountNav().find('[data-testid="nav-dashboard"]').exists()).toBe(true)

    setViewer(undefined, undefined)
    expect(mountNav().find('[data-testid="nav-dashboard"]').exists()).toBe(true)

    setViewer('leader', 'agent')
    expect(mountNav().find('[data-testid="nav-dashboard"]').exists()).toBe(false)

    setViewer('niuma', 'agent')
    expect(mountNav().find('[data-testid="nav-dashboard"]').exists()).toBe(false)
  })

  it('routes the root to /dashboard by default and to /rooms for non-Boss/CoS viewers', async () => {
    setDashboardAccess(true)
    expect(defaultHomePath()).toBe('/dashboard')
    await router.push('/rooms')
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/dashboard')
    expect(router.currentRoute.value.name).toBe('dashboard')
    expect(routeMeta({ name: 'dashboard' }).section).toBe('dashboard')

    setDashboardAccess(false)
    expect(defaultHomePath()).toBe('/rooms')
    await router.push('/rooms')
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/rooms')
  })
})
