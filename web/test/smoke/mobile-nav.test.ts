import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { MetaInfo } from '../../src/api/types'
import AppTopbar from '../../src/components/AppTopbar.vue'
import DesktopShell from '../../src/components/DesktopShell.vue'
import MobileNav from '../../src/components/MobileNav.vue'
import { setDashboardAccess } from '../../src/lib/dashboardAccess'
import { navItems } from '../../src/lib/nav'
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

function mountMobileNav(overrides: Record<string, unknown> = {}) {
  return mount(MobileNav, {
    props: { active: 'projects', onNavigate: vi.fn(), ...overrides },
  })
}

function mountShell(overrides: Record<string, unknown> = {}) {
  return mount(DesktopShell, {
    props: {
      detail: false,
      page: 'projects',
      section: 'projects',
      active: 'projects',
      connected: true,
      connectionStatus: 'live' as const,
      onTheme: vi.fn(),
      onNavigate: vi.fn(),
      version: '1.2.3',
      nodes: [],
      ...overrides,
    },
    slots: { default: '<div data-testid="page-content">page</div>' },
  })
}

describe('mobile bottom navigation (issue #125 A-01/M1)', () => {
  it('renders the primary tabs and marks the active section with aria-current', () => {
    const wrapper = mountMobileNav({ active: 'projects' })
    const nav = wrapper.get('[data-testid="mobile-nav"]')
    expect(nav.attributes('aria-label')).toBe('主导航')
    expect(nav.findAll('[data-testid^="mobile-nav-"]').map((el) => el.attributes('data-testid'))).toEqual(
      navItems.map((item) => `mobile-nav-${item.id}`),
    )
    const current = wrapper.findAll('[aria-current="page"]')
    expect(current).toHaveLength(1)
    expect(current[0]!.attributes('data-testid')).toBe('mobile-nav-projects')
    // Non-active tabs carry no aria-current.
    expect(wrapper.get('[data-testid="mobile-nav-settings"]').attributes('aria-current')).toBeUndefined()
  })

  it('navigates through the same paths as the desktop sidebar', async () => {
    const onNavigate = vi.fn()
    const wrapper = mountMobileNav({ onNavigate })
    for (const item of navItems) {
      await wrapper.get(`[data-testid="mobile-nav-${item.id}"]`).trigger('click')
      expect(onNavigate).toHaveBeenLastCalledWith(item.path)
    }
  })

  it('hides the Dashboard tab for non Boss/CoS viewers, like GlobalNav', () => {
    setViewer('leader', 'agent')
    expect(mountMobileNav().find('[data-testid="mobile-nav-dashboard"]').exists()).toBe(false)
    expect(mountMobileNav().find('[data-testid="mobile-nav-projects"]').exists()).toBe(true)
    setViewer('boss', 'boss')
    expect(mountMobileNav().find('[data-testid="mobile-nav-dashboard"]').exists()).toBe(true)
  })

  it('is mounted by the shell (desktop keeps the sidebar; <=720 CSS swaps in the tab bar)', () => {
    const wrapper = mountShell()
    expect(wrapper.find('[data-testid="mobile-nav"]').exists()).toBe(true)
    expect(wrapper.find('.global-nav').exists()).toBe(true)
    const src = readFileSync(resolve(process.cwd(), 'src/components/MobileNav.vue'), 'utf8')
    // Hidden by default (desktop), shown only at <=720.
    expect(src).toMatch(/\.mobile-nav \{\s*display:\s*none;/)
    expect(src).toMatch(/@media \(max-width: 720px\)/)
    expect(src).toMatch(/position:\s*fixed/)
    expect(src).toMatch(/height:\s*calc\(56px \+ var\(--safe-bottom, 0px\)\)/)
    expect(src).toMatch(/min-width:\s*44px/)
    expect(src).toMatch(/min-height:\s*44px/)
  })
})

describe('topbar mobile entry (issue #125 A-01 brand / A-02 CoS / A-07 resizer)', () => {
  it('brand is a home link button that navigates to the default home', async () => {
    setDashboardAccess(true)
    const onNavigate = vi.fn()
    const wrapper = mount(AppTopbar, { props: { connected: true, onTheme: vi.fn(), onNavigate } })
    const brand = wrapper.get('[data-testid="brand-home"]')
    expect(brand.element.tagName).toBe('BUTTON')
    expect(brand.attributes('aria-label')).toBe('回到首页')
    expect(brand.text()).toContain('Agent Groups')
    await brand.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/dashboard')
  })

  it('does not throw when onNavigate is omitted (legacy callers)', async () => {
    const wrapper = mount(AppTopbar, { props: { connected: true, onTheme: vi.fn() } })
    await wrapper.get('[data-testid="brand-home"]').trigger('click')
    expect(wrapper.get('[data-testid="brand-home"]').exists()).toBe(true)
  })

  it('<=720 keeps the CoS pill visible and tappable, and hides the sidebar resizer', () => {
    const topbar = readFileSync(resolve(process.cwd(), 'src/components/AppTopbar.vue'), 'utf8')
    expect(topbar).toMatch(/@media \(max-width: 720px\)[\s\S]*\.cos-status \{[\s\S]*height:\s*44px/)
    expect(topbar).toMatch(/\.cos-status \.cos-status-shortcut[\s\S]*display:\s*none/)
    expect(topbar).toMatch(/\.cos-status \.cos-status-phase-text[\s\S]*display:\s*none/)
    expect(topbar).toMatch(/max-width:\s*calc\(100% - 220px\)/)

    const css = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    expect(css).toMatch(
      /@media \(max-width: 720px\) \{\s*\.app-desktop \.nav-resizer \{ display: none; \}/,
    )
    // Mobile main scrolls clear of the 56px tab bar + safe area.
    expect(css).toMatch(/\.main \{ padding-bottom: calc\(56px \+ var\(--space-4\) \+ var\(--safe-bottom, 0px\)\); \}/)
  })
})
