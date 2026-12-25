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
  cosLatestText,
  cosPresence,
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
import { useCoSStore } from '../../stores/cos'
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
const cosStore = useCoSStore()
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
      (agent) => agent.role !== 'niuma' && agent.role !== 'cos' && isArchivedAgent(agent),
    ).length,
)

const leaders = computed<LeaderView[]>(() => {
  const directIds: Record<string, string> = {}
  for (const agent of agents.agents) {
    if (agent.role === 'niuma' || agent.role === 'cos') continue
    const direct = rooms.roomsOf(agent.id).find((room) => room.kind === 'leader' || room.kind === 'direct')
    if (direct) directIds[agent.id] = direct.id
  }
  return buildLeaderViews(agents.agents, nodes.value, directIds, {
    includeArchived: showArchived.value,
  })
})

const {
  bossRoomId,
  messages: bossMessages,
  loading: bossLoading,
  initialised: bossInitialised,
  error: bossError,
  reload: reloadBoss,
  thinking: cosThinking,
  skillOptions: bossSkillOptions,
  send: sendBoss,
  retrySend: retryBossSend,
  deleteMessage: deleteBossMessage,
  cos: cosView,
  hasEarlierMessages: bossHasEarlier,
  hasLaterMessages: bossHasLater,
  loadingEarlier: bossLoadingEarlier,
  loadingLaterMessages: bossLoadingLater,
  loadEarlierMessages: loadEarlierBossMessages,
  loadLaterMessages: loadLaterBossMessages,
  unreadFromSeq: bossUnreadFromSeq,
} = useBossRoom()

const leaderSites = computed(() => leaderSiteKinds(sites.sites))
const cosNode = computed(() => nodeMetaFor(nodes.value, cosView.value?.nodeId))
const cosUnread = computed(() => (cosView.value?.unreadCount ?? 0) > 0)
const cosPresenceValue = computed(() =>
  cosPresence(cosView.value?.status, bossSiteKind(sites.sites)),
)
const cosLatest = computed(() => cosLatestText(cosView.value))
const bossSiteText = computed(() => sites.bossSiteText)
const missingCoS = computed(() => cosStore.loaded && cosStore.notCreated)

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
  // A deep link to #/cos has no intent and opens the boss room.
  if (consumeListFocusPending()) paneMode.value = 'narrow'
  void loadData()
  void loadNodes()
  void reloadBoss()
})

watch(
  () => events.resyncEpoch,
  () => {
    if (!events.resyncEpoch) return
    // useBossRoom appends after the highest loaded seq on reconnect; don't
    // force-reload the page projection / room window here.
    void loadNodes()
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
function selectCoS(): void {
  if (isCompact.value) return
  if (props.route.name === 'cos') {
    paneMode.value = 'narrow'
    return
  }
  props.onNavigate(routePath({ name: 'cos' }))
}
function backToList(): void {
  props.onNavigate(routePath({ name: 'leaders' }))
}
function createCoS(): void {
  props.onNavigate('/settings/cos')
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
function openCoSSettings(): void {
  props.onNavigate('/settings/cos')
}
</script>

<template>
  <section class="leader-page cos-page">
    <PageHeader v-if="!isCompact" title="Leader">
      <template #actions>
        <Button data-testid="create-leader" :on-click="() => (showCreate = true)">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="pageError"
      :message="pageError"
      :on-retry="() => loadData(true)"
      test-id="cos-page-error"
    />

    <SplitLayout variant="leader" :state="viewState" :class="{ 'is-compact': isCompact }">
      <template #index>
        <DesktopLeaderIndex
          :leaders="leaders"
          :leader-sites="leaderSites"
          :cos="cosView"
          :cos-unread="cosUnread"
          :cos-presence="cosPresenceValue"
          :cos-latest-text="cosLatest"
          :cos-node="cosNode"
          :cos-loading="cosStore.loading && !cosStore.loaded"
          active-id="cos"
          :show-archived="showArchived"
          :archived-count="archivedLeaderCount"
          :on-toggle-archived="() => (showArchived = !showArchived)"
          :on-select="selectLeader"
          :on-select-co-s="selectCoS"
          :on-create-co-s="createCoS"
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
        <div v-if="missingCoS" class="cos-missing-host" data-testid="cos-missing-page">
          <EmptyState title="还没有 CoS" description="旧实例还没有 CoS；创建后即可使用老板房。">
            <Button variant="solid" data-testid="cos-create" :on-click="createCoS">创建 CoS</Button>
          </EmptyState>
        </div>
        <BossRoom
          v-else-if="cosView"
          :cos="cosView"
          :room-id="bossRoomId"
          :messages="bossMessages"
          :thinking="cosThinking"
          :site-text="bossSiteText"
          :loading="bossLoading && !bossInitialised"
          :error="bossError"
          :skill-options="bossSkillOptions"
          :has-earlier="bossHasEarlier"
          :has-later="bossHasLater"
          :loading-earlier="bossLoadingEarlier"
          :loading-later="bossLoadingLater"
          :unread-from-seq="bossUnreadFromSeq"
          :on-load-earlier="loadEarlierBossMessages"
          :on-load-later="loadLaterBossMessages"
          :on-retry="reloadBoss"
          :on-retry-message="retryMessage"
          :on-delete-message="deleteBossMessage"
          :on-send="sendBoss"
          :on-open-settings="openCoSSettings"
        />
        <div v-else class="cos-waiting" aria-hidden="true">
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
.cos-missing-host { display: flex; align-items: center; justify-content: center; min-height: 360px; padding: var(--space-5); }
.cos-waiting { display: grid; gap: var(--space-2); padding: var(--space-6) var(--space-7); }
</style>
