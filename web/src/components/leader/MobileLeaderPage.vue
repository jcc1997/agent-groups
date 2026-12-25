<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import type { PageProps, Leader } from '../../types'
import type { ReferenceCard } from '../../lib/referenceCards'
import { useLeaderRoom } from '../../composables/useLeaderRoom'
import { useChatScroll } from '../../composables/useChatScroll'
import { useComposerInset } from '../../composables/useComposerInset'
import { leaderPresence, leaderPresenceLabel } from '../../lib/leader'
import {
  bossSiteKind,
  buildLeaderViews,
  buildCoSView,
  isArchivedAgent,
  leaderSiteKinds,
  nodeMetaFor,
  cosLatestText,
  cosPresence,
  type LeaderMessage,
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
import Button from '../ui/Button.vue'
import Composer from '../ui/Composer.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../Icon.vue'
import IconButton from '../ui/IconButton.vue'
import MessageBubble from '../ui/MessageBubble.vue'
import MessageCard from '../MessageCard.vue'
import ThreadPanel from '../ui/ThreadPanel.vue'
import PageHeader from '../ui/PageHeader.vue'
import AcceptanceCard from '../room/AcceptanceCard.vue'
import WorkingIndicator from '../room/WorkingIndicator.vue'
import LeaderConfig from '../LeaderConfig.vue'
import CreateLeaderDialog from './CreateLeaderDialog.vue'
import MobileLeaderIndex from './MobileLeaderIndex.vue'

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

const nodes = ref<ExecutionNode[]>([])
const pageLoaded = ref(false)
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

const directRoomIds = computed<Record<string, string>>(() => {
  const directIds: Record<string, string> = {}
  for (const agent of agents.agents) {
    if (agent.role === 'niuma' || agent.role === 'cos') continue
    const direct = rooms.roomsOf(agent.id).find((room) => room.kind === 'leader' || room.kind === 'direct')
    if (direct) directIds[agent.id] = direct.id
  }
  return directIds
})

/** Every leader, archived included: the routed room must stay resolvable. */
const allLeaders = computed<LeaderView[]>(() =>
  buildLeaderViews(agents.agents, nodes.value, directRoomIds.value, { includeArchived: true }),
)

/** Row list: archived leaders follow the header toggle (hidden by default). */
const leaders = computed<LeaderView[]>(() =>
  buildLeaderViews(agents.agents, nodes.value, directRoomIds.value, {
    includeArchived: showArchived.value,
  }),
)

const cosView = computed(() => buildCoSView(cosStore.info, []))
const cosNode = computed(() => nodeMetaFor(nodes.value, cosView.value?.nodeId))
const leaderSites = computed(() => leaderSiteKinds(sites.sites))
const cosUnread = computed(() => (cosView.value?.unreadCount ?? 0) > 0)
const cosPresenceValue = computed(() =>
  cosPresence(cosView.value?.status, bossSiteKind(sites.sites)),
)
const cosLatest = computed(() => cosLatestText(cosView.value))
const bossSiteText = computed(() => sites.bossSiteText)

async function loadNodes(): Promise<void> {
  try {
    nodes.value = await listNodes()
  } catch {
    // Node labels degrade to the raw nodeId / 未分配; not a page error.
  }
}

async function loadData(force = false): Promise<void> {
  pageError.value = ''
  try {
    await Promise.allSettled([
      agents.load(force),
      metaStore.load(),
      sites.load(),
      cosStore.load(),
      skills.load(true),
      meetings.load(),
    ])
    if (agents.error) pageError.value = agents.error
    // Preload rooms for every leader (archived included) so toggling the
    // archived filter on never shows rows without their direct room id.
    const list = buildLeaderViews(agents.agents, nodes.value, {}, { includeArchived: true })
    await Promise.allSettled(list.map((item) => rooms.loadAgentRooms(item.id, force)))
    pageLoaded.value = true
  } catch (cause) {
    pageError.value = errorMessage(cause)
  }
}

watch(
  () => events.resyncEpoch,
  () => {
    if (!events.resyncEpoch) return
    void loadData(true)
    void loadNodes()
  },
)

/* Mobile is a route-driven page stack: the list is the root page, every room is
   its own page. There is no local selection or split-pane state. */
const isList = computed(() => props.route.name === 'leaders')
const routeLeaderId = computed(() =>
  props.route.name === 'leader' || props.route.name === 'leader-config' ? props.route.leaderId : '',
)
const leader = computed<LeaderView | undefined>(() =>
  allLeaders.value.find((item) => item.id === routeLeaderId.value),
)

onMounted(() => {
  void loadData()
  void loadNodes()
})

function selectLeader(leaderItem: Leader): void {
  props.onNavigate(routePath({ name: 'leader', leaderId: leaderItem.id, room: 'direct' }))
}
function selectCoS(): void {
  props.onNavigate(routePath({ name: 'cos' }))
}
function createCoS(): void {
  props.onNavigate('/settings/cos')
}

const {
  isConfig,
  currentRoomId,
  currentMessages,
  threadRoot,
  threadReplies,
  threadDraftKey,
  threadDraft,
  threadSummaryFor,
  startThread,
  cancelThread,
  repliesFor,
  updateThreadDraftHtml,
  updateThreadDraft,
  draft,
  updateDraft,
  updateDraftState,
  send,
  sendThread,
  retrySend,
  deleteMessage,
  decidingId,
  decisionError,
  actionError,
  confirmMeeting,
  deferMeeting,
  decideById,
  leaderSkillIds,
  skillOptions,
  composerTokenSources,
  tokenRequest,
  mention,
  loading: roomLoading,
  messagesLoading,
  initialised: roomInitialised,
  error: roomError,
  reload: reloadRoom,
  unreplied,
  retryingUnreplied,
  retryUnreplied,
  openConfig,
  backToDirect,
  hasEarlierMessages,
  loadingEarlier,
  loadEarlierMessages,
} = useLeaderRoom({
  route: () => props.route,
  leader: () => leader.value,
  navigate: (path) => props.onNavigate(path),
})

// Chat scrolling: open on the newest message, follow only from the bottom,
// hint otherwise, and pull one earlier page near the top.
const roomBodyRef = ref<HTMLElement | null>(null)
const {
  atBottom,
  hasNewMessages,
  scrollToBottom,
  onScroll,
  resetToBottom,
} = useChatScroll({
  el: roomBodyRef,
  count: () => currentMessages.value.length,
  lastId: () => currentMessages.value.at(-1)?.id,
  hasEarlier: () => hasEarlierMessages.value,
  loadingEarlier: () => loadingEarlier.value,
  loadEarlier: () => loadEarlierMessages(),
  autoScroll: () => !isConfig.value,
})

watch(currentRoomId, () => resetToBottom())

// The Leader config is a long form rendered in the same scroll container as
// the chat timeline: opening it must land on its header (取消 / 重启 / 保存),
// not on the bottom the chat scroller restores on mount.
function landConfigAtTop(): void {
  if (!isConfig.value) return
  void nextTick(() => {
    if (roomBodyRef.value) roomBodyRef.value.scrollTop = 0
  })
}
watch(isConfig, (open) => {
  if (!open) {
    resetToBottom()
    return
  }
  landConfigAtTop()
})
onMounted(landConfigAtTop)

const roomBusy = computed(() => roomLoading.value || messagesLoading.value)
/** Quote an existing reference card back into the composer. */
function quoteReference(card: ReferenceCard): void {
  composerRef.value?.insertReference?.(card)
}
// The mobile composer is fixed to the bottom edge; the timeline reserves its
// measured height (multi-line drafts, attachments, safe area) via CSS.
const composerRef = ref<InstanceType<typeof Composer> | null>(null)
const composerEl = computed(() => (composerRef.value?.$el as HTMLElement | undefined) ?? null)
const { composerHeight, insetStyle: composerInsetStyle } = useComposerInset(composerEl)
// Growing the composer (multi-line draft, attachment) must not hide the newest
// message from a reader who is already at the bottom; keep them pinned. A
// reader up in the history keeps their position.
watch(composerHeight, async () => {
  if (isConfig.value || !atBottom.value) return
  await nextTick()
  scrollToBottom()
})
const leaderPresenceValue = computed(() =>
  leaderPresence(leader.value?.status, leaderSites.value[leader.value?.id ?? '']),
)
const leaderPresenceText = computed(() => leaderPresenceLabel(leaderPresenceValue.value))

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

function onCardDecide(id: string, status: 'approved' | 'rejected'): void {
  void decideById(id, status)
}
function onCardConfirm(card: Parameters<typeof confirmMeeting>[0]): void {
  void confirmMeeting(card)
}
function onCardDefer(card: Parameters<typeof deferMeeting>[0]): void {
  void deferMeeting(card)
}
function onRetry(localId: string): void {
  void retrySend(localId)
}
function onDelete(localId: string): void {
  deleteMessage(localId)
}
function onRetryUnreplied(): void {
  void retryUnreplied()
}

function seedOfMessage(message: LeaderMessage): string {
  if (message.from === 'boss') return '你'
  if (message.from === 'cos') return 'cos'
  if (message.from === 'system') return 'system'
  if (message.authorId && message.authorId !== leader.value?.id) return message.authorId
  return leader.value?.id ?? message.name
}

function roleOfMessage(message: LeaderMessage): string {
  if (message.from === 'boss') return 'Boss'
  if (message.from === 'cos') return 'CoS'
  return ''
}

</script>

<template>
  <section class="leader-page mobile-leader-page">
    <template v-if="isList">
      <PageHeader title="Leader">
        <template #actions>
          <Button data-testid="create-leader" :on-click="() => (showCreate = true)">＋ 创建 leader</Button>
        </template>
      </PageHeader>
      <ErrorBanner
        v-if="pageError"
        :message="pageError"
        :on-retry="() => loadData(true)"
        test-id="leader-page-error"
      />
      <MobileLeaderIndex
        :leaders="leaders"
        :leader-sites="leaderSites"
        :cos="cosView"
        :cos-unread="cosUnread"
        :cos-presence="cosPresenceValue"
        :cos-latest-text="cosLatest"
        :cos-node="cosNode"
        :cos-loading="cosStore.loading && !cosStore.loaded"
        :show-archived="showArchived"
        :archived-count="archivedLeaderCount"
        :on-toggle-archived="() => (showArchived = !showArchived)"
        :on-select="selectLeader"
        :on-select-co-s="selectCoS"
        :on-create-co-s="createCoS"
      />
    </template>

    <section
      v-else-if="leader"
      class="room"
      :class="{ 'thread-open': Boolean(threadRoot) && !isConfig }"
      :style="composerInsetStyle"
    >
      <header class="room-head">
        <div class="room-head-inner">
          <div class="room-title-row">
            <div>
              <div class="room-name">{{ leader.name }}</div>
              <div class="room-meta">
                <span>{{ leader.runtime }}</span>
                <span class="room-presence" :data-presence="leaderPresenceValue">{{ leaderPresenceText }}</span>
                <span v-if="unreplied" class="room-unreplied">
                  未回复
                  <button
                    type="button"
                    class="room-retry"
                    data-testid="unreplied-retry"
                    :disabled="retryingUnreplied"
                    @click.stop="onRetryUnreplied"
                  >{{ retryingUnreplied ? '重试中…' : '重试' }}</button>
                </span>
                <span class="room-site">{{ bossSiteText }}</span>
              </div>
            </div>
          </div>
          <IconButton
            v-if="!isConfig"
            class="room-config-entry"
            label="Leader 配置"
            data-testid="leader-config-open"
            :on-click="openConfig"
          >
            <Icon name="settings" :size="15" />
          </IconButton>
        </div>
      </header>

      <div ref="roomBodyRef" class="room-body" @scroll.passive="onScroll">
        <div class="room-inner">
          <LeaderConfig v-if="isConfig" :leader-id="leader.id" :on-back="backToDirect" />

          <template v-else>
            <p v-if="decisionError" class="room-action-error" role="alert">{{ decisionError }}</p>
            <p v-if="actionError" class="room-action-error" role="alert">{{ actionError }}</p>

            <ErrorBanner
              v-if="roomError"
              :message="roomError"
              :on-retry="reloadRoom"
              test-id="leader-room-error"
            />

            <div v-if="roomBusy && !currentMessages.length" class="timeline-skeleton" aria-hidden="true">
              <div v-for="index in 3" :key="index" class="skeleton-msg">
                <span class="skeleton-avatar"></span>
                <span class="skeleton-lines">
                  <span class="skeleton-line short"></span>
                  <span class="skeleton-line"></span>
                </span>
              </div>
            </div>

            <p v-else-if="roomInitialised && !currentMessages.length && !roomError" class="room-empty-line">
              还没有消息。
            </p>

            <div v-if="hasEarlierMessages" class="load-earlier-row">
              <button
                type="button"
                class="btn btn-sm load-earlier"
                data-testid="load-earlier"
                :disabled="loadingEarlier"
                @click="loadEarlierMessages"
              >{{ loadingEarlier ? '加载中…' : '加载更早的消息' }}</button>
            </div>

            <div class="timeline">
              <template v-for="message in currentMessages" :key="message.id">
                <div
                  v-if="message.kind === 'decision'"
                  class="decision-line"
                  data-testid="decision-card"
                  :data-decision="message.decision"
                >
                  <span class="decision-label">{{ message.decision === 'approved' || message.decision === 'accepted' ? '已同意' : '已拒绝' }}</span>
                  <span v-if="message.decisionNote" class="decision-note">{{ message.decisionNote }}</span>
                </div>
                <MessageBubble
                  v-else
                  :message-id="message.id"
                  :name="message.name"
                  :seed="seedOfMessage(message)"
                  :role="roleOfMessage(message)"
                  :text="message.text"
                  :content="message.content"
                  :html="message.html"
                  :images="message.images"
                  :reference="message.reference"
                  :on-ref-quote="quoteReference"
                  :replies="repliesFor(message)"
                  :thread-enabled="true"
                  :thread-summary="threadSummaryFor(message)"
                  :leader-name="leader.name"
                  :cos-name="cosView?.name || 'CoS'"
                  :at="message.at"
                  :pending="message.pending"
                  :tone="message.from === 'boss' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
                  :on-reply="() => startThread(message)"
                  :on-open-thread="() => startThread(message)"
                  :on-mention="mention"
                >
                  <MessageCard
                    v-if="message.card"
                    :card="message.card"
                    :leaders="leaders"
                    :cos-name="cosView?.name"
                    :on-decide="onCardDecide"
                    :on-confirm-meeting="onCardConfirm"
                    :on-defer-meeting="onCardDefer"
                  >
                    <template v-if="message.card.kind === 'acceptance'" #acceptance>
                      <AcceptanceCard
                        :card="message.card"
                        :deciding="decidingId === message.id"
                        :error-text="decisionError"
                        :on-accept="() => decideById(message.id, 'approved')"
                        :on-reject="() => decideById(message.id, 'rejected')"
                      />
                    </template>
                  </MessageCard>
                </MessageBubble>
                <div v-if="message.failed" class="leader-msg-fail" role="alert">
                  <span>发送失败{{ message.errorText ? `：${message.errorText}` : '' }}</span>
                  <button
                    type="button"
                    class="leader-msg-retry"
                    data-testid="message-retry"
                    @click="onRetry(message.id)"
                  >重发</button>
                  <button
                    type="button"
                    class="leader-msg-retry"
                    data-testid="message-delete"
                    @click="onDelete(message.id)"
                  >删除</button>
                </div>
              </template>
              <WorkingIndicator v-if="currentRoomId" :room-id="currentRoomId" />
            </div>
          </template>
        </div>
        <button
          v-if="hasNewMessages"
          type="button"
          class="new-messages-pill"
          data-testid="new-messages"
          @click="scrollToBottom"
        >有新消息 ↓</button>
      </div>

      <Composer
        v-if="!isConfig"
        ref="composerRef"
        allow-images
        :model-value="draft.html"
        :initial-images="draft.images"
        :initial-reference="draft.reference"
        :draft-key="currentRoomId"
        :on-update="updateDraft"
        :on-draft-change="updateDraftState"
        :on-send="send"
        :token-sources="composerTokenSources"
        :skill-ids="leaderSkillIds"
        :skill-options="skillOptions"
        :token-request="tokenRequest || undefined"
      />

      <ThreadPanel
        v-if="threadRoot && !isConfig"
        :root="threadRoot"
        :replies="threadReplies"
        :room-id="currentRoomId"
        :draft="threadDraft"
        :draft-key="threadDraftKey"
        :on-close="cancelThread"
        :on-send="sendThread"
        :on-update-draft-html="updateThreadDraftHtml"
        :on-update-draft-state="updateThreadDraft"
        :on-retry-reply="retrySend"
        :on-delete-reply="deleteMessage"
        :token-sources="composerTokenSources"
        :skill-ids="leaderSkillIds"
        :skill-options="skillOptions"
        :token-request="tokenRequest || undefined"
      >
        <MessageCard
          v-if="threadRoot.card"
          :card="threadRoot.card"
          :leaders="leaders"
          :cos-name="cosView?.name"
          :on-decide="onCardDecide"
          :on-confirm-meeting="onCardConfirm"
          :on-defer-meeting="onCardDefer"
        >
          <template v-if="threadRoot.card.kind === 'acceptance'" #acceptance>
            <AcceptanceCard
              :card="threadRoot.card"
              :deciding="decidingId === threadRoot.id"
              :error-text="decisionError"
              :on-accept="() => threadRoot && decideById(threadRoot.id, 'approved')"
              :on-reject="() => threadRoot && decideById(threadRoot.id, 'rejected')"
            />
          </template>
        </MessageCard>
      </ThreadPanel>
    </section>

    <EmptyState v-else-if="pageLoaded" title="没有找到这个 leader">
      <Button :on-click="() => props.onNavigate(routePath({ name: 'leaders' }))">返回列表</Button>
    </EmptyState>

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
/* Invalid deep link: center the fallback in the page stack. */
.mobile-leader-page :deep(.ui-empty) {
  margin: auto;
  padding: 0 var(--space-1);
}
.room-unreplied { display: inline-flex; align-items: center; gap: var(--space-1-5); color: var(--amber); }
.room-retry {
  border: 1px solid currentColor;
  border-radius: 3px;
  background: none;
  color: inherit;
  font-size: 9px;
  line-height: 1.5;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.room-action-error { margin: 0 0 var(--space-2); font-size: 11px; color: var(--red); line-height: 1.6; }
.room-empty-line { margin: var(--space-5) 0; font-size: 11px; color: var(--muted); }
.load-earlier-row { display: flex; justify-content: center; margin: var(--space-2) 0; }
.load-earlier { color: var(--muted); }
.leader-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: calc(var(--space-1) * -1) 0 var(--space-3) 44px;
  font-size: 10.5px;
  color: var(--red);
}
.leader-msg-retry {
  border: 1px solid currentColor;
  border-radius: 4px;
  background: none;
  color: inherit;
  font-size: 10px;
  line-height: 1.5;
  padding: 0 var(--space-1-5);
  cursor: pointer;
}
.decision-line {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  margin: var(--space-1) 0 var(--space-3) var(--space-4);
  font-size: 10.5px;
  color: var(--muted);
}
.decision-label { font-family: var(--mono); font-size: 8.5px; letter-spacing: .06em; color: var(--copper); }
.decision-note { color: var(--ink-2); }
</style>
