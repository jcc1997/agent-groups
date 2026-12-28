import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

export interface ToastItem {
  id: number
  message: string
  tone: 'ok' | 'error' | 'info'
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

  function toast(message: string, tone: ToastItem['tone'] = 'ok'): void {
    const id = nextToastId++
    toasts.value.push({ id, message, tone })
    window.setTimeout(() => dismissToast(id), 2600)
  }

  function dismissToast(id: number): void {
    toasts.value = toasts.value.filter((item) => item.id !== id)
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
    confirm,
    resolveConfirm,
  }
})
