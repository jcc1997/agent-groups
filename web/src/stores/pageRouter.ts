import { defineStore } from 'pinia'
import router from '../router'
import { postUiCommandResult } from '../api/ui'
import { createPageRouter } from '../lib/pageRouter'
import { hasUnsaved } from './unsaved'
import { useViewContextStore } from './viewContext'

/**
 * Singleton page_router executor wired to the app router, current memory
 * viewId and Boss API result callback. `events.ts` forwards `ui.navigate`
 * frames here (never through the global event switch).
 */
export const usePageRouterStore = defineStore('pageRouter', () => {
  const viewContext = useViewContextStore()
  const executor = createPageRouter({
    router,
    getViewId: () => viewContext.viewId,
    hasUnsaved,
    reportResult: (commandId, body) => postUiCommandResult(commandId, body),
  })

  return {
    enqueue: executor.enqueue,
    enqueueCommand: executor.enqueueCommand,
    waitForIdle: executor.waitForIdle,
    pendingCount: executor.pendingCount,
    isProcessing: executor.isProcessing,
  }
})
