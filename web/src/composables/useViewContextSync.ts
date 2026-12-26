import { computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  pageLabelForRoute,
  pageLabelForUrl,
  type PageContextRouteLike,
  type PageLabelSources,
} from '../lib/pageContext'
import { useAgentsStore } from '../stores/agents'
import { useProjectsStore } from '../stores/projects'
import { useRoomsStore } from '../stores/rooms'
import { useViewContextStore } from '../stores/viewContext'

/** Build label lookups from already-loaded Pinia stores (no extra fetching). */
export function usePageLabelSources(): PageLabelSources {
  const projects = useProjectsStore()
  const rooms = useRoomsStore()
  const agents = useAgentsStore()
  return {
    issueTitle: (projectId, issueId) => {
      const detail = projects.issueDetails[issueId]
      if (detail?.issue?.title) return detail.issue.title
      return projects.details[projectId]?.issues.find((issue) => issue.id === issueId)?.title
    },
    projectName: (projectId) =>
      projects.projects.find((project) => project.id === projectId)?.name ??
      projects.details[projectId]?.project.name,
    roomTitle: (roomId) =>
      rooms.roomsById[roomId]?.title ?? agents.byId.get(roomId)?.name,
    agentName: (agentId) => agents.byId.get(agentId)?.name,
  }
}

/**
 * Keep the memory-only page context in sync with the current route and the
 * loaded store data used for readable labels. Safe when no router is installed
 * (component tests): the route is simply absent and the existing store view is
 * left untouched.
 */
export function useViewContextSync() {
  const injectedRoute = useRoute() as PageContextRouteLike | undefined
  const viewContext = useViewContextStore()
  const sources = usePageLabelSources()

  const pageLabel = computed(() => {
    if (!injectedRoute) return viewContext.pageLabel || '页面'
    return pageLabelForRoute(injectedRoute, sources)
  })
  const routeFullPath = computed(() => injectedRoute?.fullPath ?? viewContext.viewFullPath)

  function sync(): void {
    if (!injectedRoute) return
    const path = injectedRoute.path || '/'
    const fullPath = injectedRoute.fullPath || path
    viewContext.setView({ path, fullPath, label: pageLabel.value })
  }

  watch([() => injectedRoute?.fullPath, () => injectedRoute?.path, pageLabel], sync, { immediate: true })

  return { pageLabel, viewContext, routeFullPath, sources }
}

export function pageLabelForMessageUrl(url: string, sources: PageLabelSources): string {
  return pageLabelForUrl(url, sources)
}
