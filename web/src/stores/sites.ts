import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { listSites } from '../api/sites'
import { errorMessage } from '../api/client'
import { buildSiteEntriesFromApi, siteLabelForSite } from '../lib/sites'
import type { AgentSite } from '../api/types'
import type { SiteEntry } from '../types'
import { useAgentsStore } from './agents'
import { useMeetingsStore } from './meetings'

/**
 * M7 site projection: `site = currentRoomId`, owned by the server.
 * The client never writes site; every `site.changed` event refetches `/sites`.
 */
export const useSitesStore = defineStore('sites', () => {
  const sites = ref<AgentSite[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  let pendingRefresh = false

  function leaderLikes(): {
    id: string
    name: string
    role?: string
    roomId?: string
    directRoomId?: string
    leaderId?: string
  }[] {
    const agents = useAgentsStore()
    return agents.agents.map((agent) => ({
      id: agent.id,
      name: agent.name,
      role: agent.role,
      roomId: agent.roomId,
      directRoomId: agent.directRoomId,
      leaderId: agent.leaderId,
    }))
  }

  function meetingLikes(): { id: string; title?: string; roomId?: string }[] {
    const meetings = useMeetingsStore()
    return meetings.meetings.map((meeting) => ({
      id: meeting.id,
      title: meeting.title,
      roomId: meeting.roomId,
    }))
  }

  const byAgentId = computed(() => new Map(sites.value.map((site) => [site.agentId, site])))

  const entries = computed<SiteEntry[]>(() =>
    buildSiteEntriesFromApi(sites.value, {
      leaders: leaderLikes(),
      meetings: meetingLikes(),
    }),
  )

  const bossSite = computed(() => sites.value.find((site) => site.role === 'boss'))
  const bossSiteId = computed(() => bossSite.value?.currentRoomId ?? '')
  const bossSiteLabel = computed(() => {
    if (!bossSite.value) return 'boss room'
    return siteLabelForSite(bossSite.value, leaderLikes(), meetingLikes())
  })
  const bossSiteText = computed(() => `site: ${bossSiteLabel.value}`)

  function siteLabelOf(agentId: string): string {
    const site = byAgentId.value.get(agentId)
    if (!site) return ''
    return siteLabelForSite(site, leaderLikes(), meetingLikes())
  }

  function entryFor(agentId: string): SiteEntry | undefined {
    return entries.value.find((entry) => entry.id === agentId)
  }

  async function load(force = false): Promise<AgentSite[]> {
    if (loaded.value && !force) return sites.value
    loading.value = true
    error.value = ''
    try {
      sites.value = await listSites()
      loaded.value = true
      return sites.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return sites.value
    } finally {
      loading.value = false
    }
  }

  /** SSE `site.changed`: refetch (coalesced while a load is in flight). */
  async function applySiteChanged(): Promise<void> {
    if (loading.value) {
      pendingRefresh = true
      return
    }
    await load(true)
    if (pendingRefresh) {
      pendingRefresh = false
      await load(true)
    }
  }

  function reset(): void {
    sites.value = []
    loaded.value = false
    error.value = ''
    pendingRefresh = false
  }

  return {
    sites,
    loading,
    loaded,
    error,
    byAgentId,
    entries,
    bossSite,
    bossSiteId,
    bossSiteLabel,
    bossSiteText,
    siteLabelOf,
    entryFor,
    load,
    applySiteChanged,
    reset,
  }
})
