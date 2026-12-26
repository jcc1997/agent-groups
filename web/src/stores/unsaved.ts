/**
 * Global unsaved-changes registry (T5).
 *
 * Every editable page registers its dirty getter through `useUnsavedChanges`;
 * the page_router executor checks `anyDirty()` / `hasUnsaved()` before it
 * navigates and reports `unsaved` without opening the leave confirmation.
 */

export type UnsavedDirtyGetter = () => boolean

const getters = new Map<symbol, UnsavedDirtyGetter>()

/** Register one dirty getter; returns an unregister disposer. */
export function registerUnsavedChanges(getter: UnsavedDirtyGetter): () => void {
  const token = Symbol('unsaved')
  getters.set(token, getter)
  return () => {
    getters.delete(token)
  }
}

/** True when any mounted editable surface has unsaved changes. */
export function anyDirty(): boolean {
  for (const getter of getters.values()) {
    try {
      if (getter()) return true
    } catch {
      // A torn-down component must not break navigation checks.
    }
  }
  return false
}

/** Alias used by the page_router executor. */
export function hasUnsaved(): boolean {
  return anyDirty()
}

export function hasUnsavedChanges(): boolean {
  return anyDirty()
}

export function unsavedRegistrationCount(): number {
  return getters.size
}

/** Test-only: clear leftover registrations after an abnormal unmount. */
export function resetUnsavedRegistry(): void {
  getters.clear()
}
