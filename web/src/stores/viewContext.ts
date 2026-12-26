import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { createViewId, normalizeViewUrl } from '../lib/pageContext'

/**
 * Current page context (PRD 4.9). Memory only: `viewId` is generated once per
 * page instance and is never written to sessionStorage/localStorage (a copied
 * tab would inherit it and two windows would be indistinguishable). T5 reuses
 * this store when connecting SSE and executing `ui.navigate`.
 */
export const useViewContextStore = defineStore('viewContext', () => {
  const viewId = createViewId()
  const viewPath = ref('/')
  const viewFullPath = ref('/')
  const pageLabel = ref('页面')

  const viewUrl = computed(() => normalizeViewUrl(viewFullPath.value || viewPath.value || '/'))
  const label = computed(() => pageLabel.value)

  function setView(input: { path?: string; fullPath?: string; label?: string }): void {
    const nextPath = input.path?.trim() || '/'
    const nextFullPath = normalizeViewUrl(input.fullPath || nextPath)
    if (viewPath.value !== nextPath) viewPath.value = nextPath
    if (viewFullPath.value !== nextFullPath) viewFullPath.value = nextFullPath
    if (typeof input.label === 'string' && input.label.trim() && pageLabel.value !== input.label.trim()) {
      pageLabel.value = input.label.trim()
    }
  }

  function setPageLabel(value: string): void {
    const next = value.trim()
    if (next) pageLabel.value = next
  }

  function setViewPath(path: string): void {
    const next = path.trim() || '/'
    setView({ path: next, fullPath: viewFullPath.value || next })
  }

  function setViewFullPath(fullPath: string): void {
    const next = normalizeViewUrl(fullPath)
    const path = next.split(/[?#]/)[0] || '/'
    setView({ path, fullPath: next })
  }

  return {
    viewId,
    viewPath,
    viewFullPath,
    viewUrl,
    pageLabel,
    label,
    setView,
    setViewContext: setView,
    setPageLabel,
    setViewPath,
    setViewFullPath,
  }
})
