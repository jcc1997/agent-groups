import { computed, nextTick, onBeforeUnmount, onMounted, watch, type Ref } from 'vue'

/**
 * Shared modal accessibility for dialog components.
 *
 * Provides:
 * - dialog semantics (`role="dialog"`, `aria-modal="true"`, `aria-labelledby`),
 * - initial focus inside the dialog (explicit selector, `[data-modal-autofocus]`
 *   / `[autofocus]`, then the first focusable control, then the container),
 * - document-level Escape (only while the dialog is open and topmost),
 * - a Tab / Shift+Tab focus trap confined to the dialog,
 * - focus restoration to the element focused before the dialog opened.
 *
 * Stacked dialogs share one module-level stack: only the topmost dialog
 * handles Escape and Tab. Foreign dialogs that do not use this composable
 * (for example a Teleport rendered inside a dialog) keep focus handling while
 * they hold focus, so the underlying dialog never steals keys or focus.
 */
const FOCUSABLE_SELECTOR = [
  'a[href]',
  'area[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  'iframe',
  'object',
  'embed',
  '[contenteditable="true"]',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

function isHidden(element: HTMLElement): boolean {
  for (let node: HTMLElement | null = element; node; node = node.parentElement) {
    if (node.hidden) return true
    if (node.getAttribute('aria-hidden') === 'true') return true
    if (node.hasAttribute('inert')) return true
    const style = window.getComputedStyle(node)
    if (style.display === 'none' || style.visibility === 'hidden') return true
  }
  return false
}

export function getFocusableElements(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter((element) => {
    if (element.hasAttribute('disabled')) return false
    if (element.getAttribute('tabindex') === '-1') return false
    if (element.getAttribute('aria-disabled') === 'true') return false
    return !isHidden(element)
  })
}

interface ModalStackEntry {
  container: () => HTMLElement | null
  onEscape?: () => void
}

const stack: ModalStackEntry[] = []
let documentListenerAttached = false

function topEntry(): ModalStackEntry | undefined {
  for (let index = stack.length - 1; index >= 0; index -= 1) {
    const entry = stack[index]!
    if (entry.container()) return entry
  }
  return undefined
}

/** A separately rendered modal (e.g. a nested Teleport) currently owns focus. */
function hasForeignDialogFocus(container: HTMLElement): boolean {
  const active = document.activeElement
  if (!(active instanceof HTMLElement) || container.contains(active)) return false
  const dialog = active.closest<HTMLElement>('[role="dialog"], [aria-modal="true"]')
  return Boolean(dialog && dialog !== container && !container.contains(dialog))
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (event.defaultPrevented) return
  const entry = topEntry()
  if (!entry) return
  const container = entry.container()
  if (!container) return
  if (hasForeignDialogFocus(container)) return

  if (event.key === 'Escape') {
    if (!entry.onEscape) return
    event.preventDefault()
    // Keep lower dialogs (including legacy window-level handlers) from also
    // reacting to this Escape.
    event.stopPropagation()
    entry.onEscape()
    return
  }
  if (event.key !== 'Tab') return

  const focusable = getFocusableElements(container)
  if (!focusable.length) {
    event.preventDefault()
    event.stopPropagation()
    container.focus()
    return
  }
  const first = focusable[0]!
  const last = focusable[focusable.length - 1]!
  const active = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const inside = Boolean(active && active !== container && container.contains(active))
  if (event.shiftKey) {
    if (!inside || active === first) {
      event.preventDefault()
      event.stopPropagation()
      last.focus()
    }
  } else if (!inside || active === last) {
    event.preventDefault()
    event.stopPropagation()
    first.focus()
  }
}

function attachDocumentListener(): void {
  if (documentListenerAttached) return
  document.addEventListener('keydown', onDocumentKeydown)
  documentListenerAttached = true
}

function detachDocumentListenerIfIdle(): void {
  if (stack.length > 0 || !documentListenerAttached) return
  document.removeEventListener('keydown', onDocumentKeydown)
  documentListenerAttached = false
}

function restoreFocus(element: HTMLElement | null): void {
  if (!element || !element.isConnected) return
  if (element.hasAttribute('disabled')) return
  if (isHidden(element)) return
  element.focus()
}

export interface UseModalFocusOptions {
  /** Ref to the dialog container (the element that holds the form/content). */
  container: Ref<HTMLElement | null>
  /** Element id used for `aria-labelledby`. */
  titleId: string
  /**
   * Reactive open state. Omit for dialogs that are mounted only while open
   * (the usual `v-if` parent pattern).
   */
  open?: () => boolean
  /** Called when Escape is pressed while this dialog is topmost. */
  onEscape?: () => void
  /** Preferred initial focus selector, checked before the generic fallbacks. */
  initialFocus?: string
  /** Reactive key that re-applies initial focus while the dialog stays open. */
  focusKey?: () => unknown
  /** Optional dynamic `aria-describedby` id. */
  describedById?: () => string | undefined
  /** Restore focus to the previously focused element on close. Default true. */
  restoreFocus?: boolean
}

export interface ModalDialogAttrs {
  role: 'dialog'
  'aria-modal': 'true'
  'aria-labelledby': string
  'aria-describedby'?: string
}

export function useModalFocus(options: UseModalFocusOptions) {
  const entry: ModalStackEntry = {
    container: () => options.container.value,
    onEscape: options.onEscape,
  }
  let active = false
  let previousFocus: HTMLElement | null = null

  function focusInitial(): void {
    const container = options.container.value
    if (!container) return
    const selectors = [options.initialFocus, '[data-modal-autofocus]', '[autofocus]'].filter(
      (selector): selector is string => Boolean(selector),
    )
    for (const selector of selectors) {
      const candidate = container.querySelector<HTMLElement>(selector)
      if (candidate && !candidate.hasAttribute('disabled') && !isHidden(candidate)) {
        candidate.focus()
        return
      }
    }
    const first = getFocusableElements(container)[0]
    if (first) {
      first.focus()
      return
    }
    if (!container.hasAttribute('tabindex')) container.setAttribute('tabindex', '-1')
    container.focus()
  }

  function activate(): void {
    if (active) return
    active = true
    const current = document.activeElement
    previousFocus = current instanceof HTMLElement && current !== document.body ? current : null
    stack.push(entry)
    attachDocumentListener()
    void nextTick(() => {
      if (active) focusInitial()
    })
  }

  function deactivate(): void {
    if (!active) return
    active = false
    const index = stack.indexOf(entry)
    let wasTop = false
    if (index >= 0) {
      wasTop = index === stack.length - 1
      stack.splice(index, 1)
    }
    detachDocumentListenerIfIdle()
    if (wasTop && options.restoreFocus !== false) restoreFocus(previousFocus)
    previousFocus = null
  }

  if (options.open) {
    const open = options.open
    watch(
      [() => open(), () => options.focusKey?.()],
      ([isOpen]) => {
        if (!isOpen) {
          deactivate()
          return
        }
        if (active) {
          void nextTick(() => {
            if (active) focusInitial()
          })
        } else {
          activate()
        }
      },
      { immediate: true, flush: 'post' },
    )
  } else {
    onMounted(() => activate())
  }

  onBeforeUnmount(() => deactivate())

  const dialogAttrs = computed<ModalDialogAttrs>(() => {
    const describedBy = options.describedById?.()
    return {
      role: 'dialog',
      'aria-modal': 'true',
      'aria-labelledby': options.titleId,
      ...(describedBy ? { 'aria-describedby': describedBy } : {}),
    }
  })

  return { dialogAttrs }
}
