/**
 * PWA service-worker registration and update prompt (no framework deps).
 *
 * The worker itself never calls skipWaiting on install: a new version waits
 * until the boss confirms. The UI shows the prompt, the confirm callback posts
 * SKIP_WAITING, and the resulting `controllerchange` reloads once. Drafts are
 * stored in localStorage, so the reload does not lose them.
 *
 * The interfaces are structural (not the DOM's ServiceWorker types) so the
 * whole flow is unit-testable with plain fakes.
 */

export interface PwaWorkerLike {
  state: string
  postMessage(message: unknown): void
  addEventListener(type: string, listener: () => void): void
}

export interface PwaRegistrationLike {
  waiting: PwaWorkerLike | null
  installing: PwaWorkerLike | null
  addEventListener(type: string, listener: () => void): void
}

export interface PwaContainerLike {
  /** Non-null once a worker controls this page (not on the first install). */
  controller: unknown
  register(url: string, options?: { scope?: string }): Promise<PwaRegistrationLike>
  addEventListener(type: string, listener: () => void): void
  removeEventListener?(type: string, listener: () => void): void
}

export interface PwaOptions {
  /** Injectable for tests; defaults to navigator.serviceWorker when present. */
  container?: PwaContainerLike | null
  swUrl?: string
  scope?: string
  /** A new worker is installed and waiting: show the prompt with this confirm action. */
  onUpdateReady?: (apply: () => void) => void
  onError?: (error: unknown) => void
  /** Injectable for tests; defaults to window.location.reload. */
  reload?: () => void
}

export interface PwaHandle {
  /** Confirm the waiting update (same action the prompt passes to onUpdateReady). */
  applyUpdate(): void
  dispose(): void
}

function defaultContainer(): PwaContainerLike | null {
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return null
  return navigator.serviceWorker as unknown as PwaContainerLike
}

function defaultReload(): void {
  if (typeof window !== 'undefined') window.location.reload()
}

/**
 * Registers the worker and wires the update flow. Returns null when the
 * environment has no service worker support (or when registration never
 * produced a usable registration object).
 */
export function setupPwa(options: PwaOptions = {}): PwaHandle | null {
  const container = options.container === undefined ? defaultContainer() : options.container
  if (!container) return null
  const reload = options.reload ?? defaultReload
  let waiting: PwaWorkerLike | null = null
  let apply: (() => void) | null = null
  let reloaded = false

  const onControllerChange = (): void => {
    if (reloaded) return
    reloaded = true
    reload()
  }
  container.addEventListener('controllerchange', onControllerChange)

  const announce = (registration: PwaRegistrationLike): void => {
    // After `installed` the worker may still be exposed as installing for one
    // tick before the browser moves it to waiting; accept both.
    const worker =
      registration.waiting ??
      (registration.installing?.state === 'installed' ? registration.installing : null)
    // Without a controller this is the first install, not an update.
    if (!worker || !container.controller || apply) return
    waiting = worker
    apply = () => {
      const target = waiting
      if (!target) return
      waiting = null
      target.postMessage({ type: 'SKIP_WAITING' })
    }
    options.onUpdateReady?.(apply)
  }

  const registrationPromise = container
    .register(options.swUrl ?? '/sw.js', { scope: options.scope ?? '/' })
    .then((registration) => {
      announce(registration)
      registration.addEventListener('updatefound', () => {
        const installing = registration.installing
        if (!installing) return
        const onStateChange = (): void => {
          if (installing.state === 'installed') announce(registration)
        }
        installing.addEventListener('statechange', onStateChange)
        onStateChange()
      })
      return registration
    })
    .catch((error: unknown) => {
      options.onError?.(error)
      return null
    })

  void registrationPromise

  return {
    applyUpdate: () => apply?.(),
    dispose: () => container.removeEventListener?.('controllerchange', onControllerChange),
  }
}
