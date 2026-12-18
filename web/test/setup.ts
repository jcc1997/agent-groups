import { afterEach, beforeEach, vi } from 'vitest'
import { enableAutoUnmount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

// Every test starts with a fresh Pinia. Store tests exercise the real stores;
// no store module is mocked, so leaked state shows up as a wrong assertion.
beforeEach(() => {
  setActivePinia(createPinia())

  // jsdom has no matchMedia; make the ui store's initial theme deterministic.
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    writable: true,
    value: (query: string): MediaQueryList =>
      ({
        matches: false,
        media: query,
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      }) as MediaQueryList,
  })

  localStorage.clear()
  sessionStorage.clear()

  // Unit tests must never depend on a Hub or the network. Tests that exercise
  // the API boundary opt in by stubbing `fetch` explicitly.
  vi.stubGlobal(
    'fetch',
    vi.fn(() => Promise.reject(new Error('Network access is disabled in unit tests; stub fetch explicitly.'))),
  )
})

// Unmount any component left mounted by a test, then restore the DOM/timers
// and globals so one test cannot affect the next file or a second full run.
enableAutoUnmount(afterEach)

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
  document.documentElement.removeAttribute('data-theme')
  localStorage.clear()
  sessionStorage.clear()
  setActivePinia(undefined)
})
