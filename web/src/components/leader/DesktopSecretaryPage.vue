<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { PageProps, Leader } from '../../types'
import { consumeListFocusPending, markListFocusPending } from '../../lib/listFocusIntent'
import { useBossRoom } from '../../composables/useLeaderRoom'
import { useViewport } from '../../composables/useViewport'
import {
  bossSiteKind,
  buildLeaderViews,
  isArchivedAgent,
  leaderSiteKinds,
  nodeMetaFor,
  secretaryLatestText,
  secretaryPresence,
  type LeaderView,
} from '../../lib/leaderView'
import { errorMessage } from '../../api/client'
import { listNodes, type ExecutionNode } from '../../api/nodes'
import { routePath } from '../../router'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useMeetingsStore } from '../../stores/meetings'
import { useMetaStore } from '../../stores/meta'
import { useRoomsStore } from '../../stores/rooms'
import { useSecretaryStore } from '../../stores/secretary'
import { useSitesStore } from '../../stores/sites'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import BossRoom from '../BossRoom.vue'
import Button from '../ui/Button.vue'
import CreateLeaderDialog from './CreateLeaderDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../Icon.vue'
import PageHeader from '../ui/PageHeader.vue'
import SplitLayout from '../ui/SplitLayout.vue'
import DesktopLeaderIndex from './DesktopLeaderIndex.vue'

const props = defineProps<PageProps>()

const agents = useAgentsStore()
const rooms = useRoomsStore()
const sites = useSitesStore()
const secretaryStore = useSecretaryStore()
const skills = useSkillsStore()
const meetings = useMeetingsStore()
const metaStore = useMetaStore()
const events = useEventsStore()
const ui = useUiStore()

const { width } = useViewport()
/** 721–900 is a compact page stack: the boss room page with a back link only. */
const isCompact = computed(() => width.value > 720 && width.value <= 900)
const paneMode = ref<'closed' | 'narrow' | 'open'>('open')
const viewState = computed<'closed' | 'narrow' | 'open'>(() => (isCompact.value ? 'open' : paneMode.value))

const nodes = ref<ExecutionNode[]>([])
const pageError = ref('')
const showCreate = ref(false)
const createError = ref('')
const creating = ref(false)
/** Archived leaders are hidden by default; the index header toggles them in. */
const showArchived = ref(false)

const archivedLeaderCount = computed(
  () =>
    agents.agents.filter(
      (agent) => agent.role !== 'niuma' && agent.role !== 'secretary' && isArchivedAgent(agent),
    ).length,
)

const leaders = computed<LeaderView[]>(() => {
  const directIds: Record<string, string> = {}
  for (const agent of agents.agents) {
    if (agent.role === 'niuma' || agent.role === 'secretary') continue
    const direct = rooms.roomsOf(agent.id).find((room) => room.kind === 'leader' || room.kind === 'direct')
    if (direct) directIds[agent.id] = direct.id
  }
  return buildLeaderViews(agents.agents, nodes.value, directIds, {
    includeArchived: showArchived.value,
  })
})

const {
  messages: bossMessages,
  loading: bossLoading,
  initialised: bossInitialised,
  error: bossError,
  reload: reloadBoss,
  thinking: secretaryThinking,
  skillOptions: bossSkillOptions,
  send: sendBoss,
  retrySend: retryBossSend,
  secretary: secretaryView,
  hasEarlierMessages: bossHasEarlier,
  loadingEarlier: bossLoadingEarlier,
  loadEarlierMessages: loadEarlierBossMessages,
} = useBossRoom()

const leaderSites = computed(() => leaderSiteKinds(sites.sites))
const secretaryNode = computed(() => nodeMetaFor(nodes.value, secretaryView.value?.nodeId))
const secretaryUnread = computed(() => (secretaryView.value?.unreadCount ?? 0) > 0)
const secretaryPresenceValue = computed(() =>
  secretaryPresence(secretaryView.value?.status, bossSiteKind(sites.sites)),
)
const secretaryLatest = computed(() => secretaryLatestText(secretaryView.value))
const bossSiteText = computed(() => sites.bossSiteText)
const missingSecretary = computed(() => secretaryStore.loaded && secretaryStore.notCreated)

async function loadNodes(): Promise<void> {
  try {
    nodes.value = await listNodes()
  } catch {
    // Node labels degrade to nodeId / 未分配.
  }
}

async function loadData(force = false): Promise<void> {
  pageError.value = ''
  try {
    await Promise.allSettled([
      agents.load(force),
      metaStore.load(),
      sites.load(),
      skills.load(true),
      meetings.load(),
    ])
    if (agents.error) pageError.value = agents.error
    // Preload rooms for every leader (archived included) so toggling the
    // archived filter on never shows rows without their direct room id.
    const list = buildLeaderViews(agents.agents, nodes.value, {}, { includeArchived: true })
    await Promise.allSettled(list.map((item) => rooms.loadAgentRooms(item.id, force)))
  } catch (cause) {
    pageError.value = errorMessage(cause)
  }
}

onMounted(() => {
  // Arriving from a leader-list row keeps the list focused (narrow).
  // A deep link to #/secretary has no intent and opens the boss room.
  if (consumeListFocusPending()) paneMode.value = 'narrow'
  void loadData()
  void loadNodes()
  void reloadBoss()
})

watch(
  () => events.resyncEpoch,
  () => {
    if (!events.resyncEpoch) return
    void loadData(true)
    void loadNodes()
    void reloadBoss()
  },
)

function focusList(event: FocusEvent): void {
  if (isCompact.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function onListPointerDown(): void {
  if (isCompact.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
function clickIndex(event: MouseEvent): void {
  if (isCompact.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom(): void {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
}

function selectLeader(leaderItem: Leader): void {
  if (!isCompact.value) markListFocusPending()
  props.onNavigate(routePath({ name: 'leader', leaderId: leaderItem.id, room: 'direct' }))
}
function selectSecretary(): void {
  if (isCompact.value) return
  if (props.route.name === 'secretary') {
    paneMode.value = 'narrow'
    return
  }
  props.onNavigate(routePath({ name: 'secretary' }))
}
function backToList(): void {
  props.onNavigate(routePath({ name: 'leaders' }))
}
function createSecretary(): void {
  props.onNavigate('/settings/secretary')
}

interface CreateValue {
  name: string
  runtime: string
  model?: string
  nodeId?: string
  prompt?: string
  skills?: string[]
  personaTemplateId?: string
}

async function createLeader(value: CreateValue): Promise<void> {
  creating.value = true
  createError.value = ''
  try {
    const created = await agents.createLeader({
      name: value.name.trim() || undefined,
      runtime: value.runtime,
      model: value.model?.trim() || undefined,
      nodeId: value.nodeId || undefined,
      prompt: value.prompt?.trim() || undefined,
      personaTemplateId: value.personaTemplateId || undefined,
      skills: value.skills?.length ? value.skills : undefined,
    })
    if (!created?.id) throw new Error('创建失败：hub 未返回 leader id。')
    try {
      await agents.start(created.id)
    } catch (cause) {
      ui.toast(`leader 已创建，但启动失败：${errorMessage(cause)}`, 'error')
    }
    showCreate.value = false
    await loadData(true)
    props.onNavigate(routePath({ name: 'leader', leaderId: created.id, room: 'direct' }))
  } catch (cause) {
    createError.value = errorMessage(cause)
  } finally {
    creating.value = false
  }
}

function retryMessage(localId: string): void {
  void retryBossSend(localId)
}
function openSecretarySettings(): void {
  props.onNavigate('/settings/secretary')
}
</script>

<template>
  <section class="leader-page secretary-page">
    <PageHeader v-if="!isCompact" title="Leader">
      <template #actions>
        <Button data-testid="create-leader" :on-click="() => (showCreate = true)">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="pageError"
      :message="pageError"
      :on-retry="() => loadData(true)"
      test-id="secretary-page-error"
    />

    <SplitLayout variant="leader" :state="viewState" :class="{ 'is-compact': isCompact }">
      <template #index>
        <DesktopLeaderIndex
          :leaders="leaders"
          :leader-sites="leaderSites"
          :secretary="secretaryView"
          :secretary-unread="secretaryUnread"
          :secretary-presence="secretaryPresenceValue"
          :secretary-latest-text="secretaryLatest"
          :secretary-node="secretaryNode"
          :secretary-loading="secretaryStore.loading && !secretaryStore.loaded"
          active-id="secretary"
          :show-archived="showArchived"
          :archived-count="archivedLeaderCount"
          :on-toggle-archived="() => (showArchived = !showArchived)"
          :on-select="selectLeader"
          :on-select-secretary="selectSecretary"
          :on-create-secretary="createSecretary"
          :on-click-index="clickIndex"
          :on-focus-list="focusList"
          :on-pointer-down="onListPointerDown"
        />
      </template>

      <div v-if="isCompact" class="compact-room-bar">
        <button type="button" class="compact-room-back" aria-label="返回 Leader 列表" @click="backToList">
          <Icon name="arrow-left" :size="16" />
          <span>返回 Leader 列表</span>
        </button>
      </div>

      <section class="room boss-room-host" @focusin="focusRoom" @click="focusRoom">
        <div v-if="missingSecretary" class="secretary-missing-host" data-testid="secretary-missing-page">
          <EmptyState title="还没有秘书" description="旧实例还没有 Secretary；创建后即可使用老板房。">
            <Button variant="solid" data-testid="secretary-create" :on-click="createSecretary">创建秘书</Button>
          </EmptyState>
        </div>
        <BossRoom
          v-else-if="secretaryView"
          :secretary="secretaryView"
          :messages="bossMessages"
          :thinking="secretaryThinking"
          :site-text="bossSiteText"
          :loading="bossLoading && !bossInitialised"
          :error="bossError"
          :skill-options="bossSkillOptions"
          :has-earlier="bossHasEarlier"
          :loading-earlier="bossLoadingEarlier"
          :on-load-earlier="loadEarlierBossMessages"
          :on-retry="reloadBoss"
          :on-retry-message="retryMessage"
          :on-send="sendBoss"
          :on-open-settings="openSecretarySettings"
        />
        <div v-else class="secretary-waiting" aria-hidden="true">
          <span class="skeleton-line"></span>
          <span class="skeleton-line short"></span>
        </div>
      </section>
    </SplitLayout>

    <CreateLeaderDialog
      v-if="showCreate"
      :runtimes="metaStore.runtimes"
      :nodes="nodes"
      :submitting="creating"
      :error="createError"
      :on-close="() => { showCreate = false; createError = '' }"
      :on-submit="createLeader"
    />
  </section>
</template>

<style scoped>
.secretary-missing-host { display: flex; align-items: center; justify-content: center; min-height: 360px; padding: var(--space-5); }
.secretary-waiting { display: grid; gap: var(--space-2); padding: var(--space-6) var(--space-7); }
</style>
