import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

export type ToastTone = 'ok' | 'error' | 'info'
export type ToastPauseReason = 'hover' | 'focus'

export interface ToastItem {
  id: number
  message: string
  tone: ToastTone
}

/** Per-tone auto-dismiss windows; errors stay long enough to read/copy. */
export const TOAST_DURATIONS: Record<ToastTone, number> = {
  ok: 2600,
  info: 4000,
  error: 8000,
}

interface ToastTimer {
  handle: number | null
  remaining: number
  startedAt: number
  pauses: Set<ToastPauseReason>
}

export interface ConfirmNoteOptions {
  label: string
  placeholder?: string
  required?: boolean
}

export interface ConfirmOptions {
  title: string
  body?: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
  note?: ConfirmNoteOptions
  /** Optional e2e hooks for host-rendered confirm controls. */
  confirmTestId?: string
  cancelTestId?: string
  noteTestId?: string
  /**
   * Fires when the dialog is dismissed without choosing (×, backdrop, Escape),
   * as opposed to clicking the cancel button (which resolves `{ok:false}`).
   * Lets a 2-button choice tell "cancel label" apart from "close".
   */
  onDismiss?: () => void
}

export interface ConfirmResult {
  ok: boolean
  note?: string
}

interface ConfirmRequest extends ConfirmOptions {
  id: number
}

const THEME_KEY = 'ag.theme'

function initialDark(): boolean {
  try {
    const stored = localStorage.getItem(THEME_KEY)
    if (stored === 'dark') return true
    if (stored === 'light') return false
  } catch {
    // ignore
  }
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false
}

export const useUiStore = defineStore('ui', () => {
  const dark = ref(initialDark())
  const toasts = ref<ToastItem[]>([])
  const confirmRequest = ref<ConfirmRequest | null>(null)
  let nextToastId = 1
  let nextConfirmId = 1
  let pendingResolve: ((result: ConfirmResult) => void) | null = null
  const toastTimers = new Map<number, ToastTimer>()

  function applyTheme(): void {
    document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
    try {
      localStorage.setItem(THEME_KEY, dark.value ? 'dark' : 'light')
    } catch {
      // ignore
    }
  }

  function toggleTheme(): void {
    dark.value = !dark.value
    applyTheme()
  }

  function scheduleToastTimer(id: number, delay: number): void {
    const timer = toastTimers.get(id)
    if (!timer) return
    timer.remaining = delay
    timer.startedAt = Date.now()
    timer.handle = window.setTimeout(() => {
      toastTimers.delete(id)
      toasts.value = toasts.value.filter((item) => item.id !== id)
    }, delay)
  }

  function toast(message: string, tone: ToastTone = 'ok'): void {
    const id = nextToastId++
    toasts.value.push({ id, message, tone })
    const duration = TOAST_DURATIONS[tone]
    toastTimers.set(id, {
      handle: null,
      remaining: duration,
      startedAt: Date.now(),
      pauses: new Set(),
    })
    scheduleToastTimer(id, duration)
  }

  function dismissToast(id: number): void {
    const timer = toastTimers.get(id)
    if (timer) {
      if (timer.handle !== null) window.clearTimeout(timer.handle)
      toastTimers.delete(id)
    }
    toasts.value = toasts.value.filter((item) => item.id !== id)
  }

  /** Stop the auto-dismiss countdown while the pointer or keyboard focus is on the toast. */
  function pauseToast(id: number, reason: ToastPauseReason = 'hover'): void {
    const timer = toastTimers.get(id)
    if (!timer || timer.pauses.has(reason)) return
    timer.pauses.add(reason)
    if (timer.pauses.size > 1) return
    if (timer.handle !== null) {
      window.clearTimeout(timer.handle)
      timer.handle = null
    }
    timer.remaining = Math.max(0, timer.remaining - (Date.now() - timer.startedAt))
  }

  /** Resume with the remaining time once every pause reason has ended. */
  function resumeToast(id: number, reason: ToastPauseReason = 'hover'): void {
    const timer = toastTimers.get(id)
    if (!timer || !timer.pauses.has(reason)) return
    timer.pauses.delete(reason)
    if (timer.pauses.size > 0 || timer.handle !== null) return
    if (timer.remaining <= 0) {
      toastTimers.delete(id)
      toasts.value = toasts.value.filter((item) => item.id !== id)
      return
    }
    scheduleToastTimer(id, timer.remaining)
  }

  /** Promise-based confirm dialog, rendered once by ConfirmHost. */
  function confirm(options: ConfirmOptions): Promise<ConfirmResult> {
    if (pendingResolve) {
      pendingResolve({ ok: false })
      pendingResolve = null
    }
    return new Promise<ConfirmResult>((resolve) => {
      pendingResolve = resolve
      confirmRequest.value = { id: nextConfirmId++, ...options }
    })
  }

  function resolveConfirm(result: ConfirmResult): void {
    const resolve = pendingResolve
    pendingResolve = null
    confirmRequest.value = null
    resolve?.(result)
  }

  const isConfirmOpen = computed(() => confirmRequest.value !== null)

  return {
    dark,
    toasts,
    confirmRequest,
    isConfirmOpen,
    applyTheme,
    toggleTheme,
    toast,
    dismissToast,
    pauseToast,
    resumeToast,
    confirm,
    resolveConfirm,
  }
})
