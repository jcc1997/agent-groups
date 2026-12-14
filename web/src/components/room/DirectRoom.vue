<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { Agent, ChatMessage, Room } from '../../api/types'
import { agentPresence, displayStatus, isRoomClosed } from '../../lib/agent'
import { readDraft, writeDraft } from '../../lib/drafts'
import type { CardDecision } from '../../lib/cards'
import Avatar from '../ui/Avatar.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import Composer from './Composer.vue'
import MessageItem from './MessageItem.vue'
import RoomTabs from './RoomTabs.vue'

const props = defineProps<{
  agent: Agent
  room?: Room
  rooms: Room[]
  messages: ChatMessage[]
  loading: boolean
  error: string
  decisions: Map<string, CardDecision>
  onSend: (text: string) => Promise<string | null>
  onRetrySend: (localId: string) => void
  onDecide: (message: ChatMessage, decision: 'approved' | 'rejected') => void
  onRetryLoad: () => void
  onOpenRoom: (room: Room) => void
  onBack?: () => void
  onOpenConfig?: () => void
  onRetryUnreplied?: () => void
  retryingUnreplied?: boolean
}>()

const draftScope = computed(() => `agent:${props.agent.id}:direct`)
const draft = ref(readDraft(draftScope.value))
const sending = ref(false)
const sendError = ref('')
const bodyRef = ref<HTMLElement | null>(null)
const stickToBottom = ref(true)
const hasNewMessages = ref(false)

watch(draftScope, (scope) => {
  draft.value = readDraft(scope)
})
watch(draft, (value) => writeDraft(draftScope.value, value))

const closed = computed(() => Boolean(props.room) && isRoomClosed(props.room))

function selectRoom(target: Room | 'direct'): void {
  if (target === 'direct') return
  props.onOpenRoom(target)
}

const effectiveStatus = computed(() => displayStatus(props.agent))
const presence = computed(() => agentPresence(props.agent))
const unreplied = computed(() => effectiveStatus.value === 'unreplied')

function scrollToBottom(): void {
  const element = bodyRef.value
  if (!element) return
  element.scrollTop = element.scrollHeight
  stickToBottom.value = true
  hasNewMessages.value = false
}

function onScroll(): void {
  const element = bodyRef.value
  if (!element) return
  const distance = element.scrollHeight - element.scrollTop - element.clientHeight
  stickToBottom.value = distance < 80
  if (stickToBottom.value) hasNewMessages.value = false
}

watch(
  () => props.messages.length,
  async (next, previous) => {
    if (next <= previous) return
    await nextTick()
    if (stickToBottom.value) scrollToBottom()
    else hasNewMessages.value = true
  },
)

watch(
  () => props.agent.id,
  async () => {
    await nextTick()
    scrollToBottom()
  },
  { immediate: true },
)

async function send(): Promise<void> {
  const text = draft.value.trim()
  if (!text || sending.value) return
  sending.value = true
  sendError.value = ''
  const error = await props.onSend(text)
  sending.value = false
  if (error) {
    sendError.value = error
    return
  }
  draft.value = ''
  await nextTick()
  scrollToBottom()
}
</script>

<template>
  <section
    class="room"
    :class="{ 'room-closed': closed }"
    data-testid="chat-panel"
    :data-room-id="props.room?.id ?? ''"
    :data-agent-id="props.agent.id"
    :data-agent-slug="props.agent.id"
    :data-room-kind="props.room?.kind ?? ''"
    @click.stop
  >
    <header class="room-head">
      <div class="room-head-inner">
        <div class="room-title-row">
          <button
            v-if="props.onBack"
            class="icon-btn room-back"
            type="button"
            aria-label="返回 leader 列表"
            @click="props.onBack"
          >
            <Icon name="arrow-left" :size="16" />
          </button>
          <Avatar :name="agent.name" :seed="agent.id" size="md" />
          <div class="room-title-copy">
            <div class="room-name">{{ agent.name }}</div>
            <div class="room-meta">
              <span>{{ agent.runtime }}</span>
              <span class="room-presence">{{ presence }}</span>
              <button
                v-if="unreplied && props.onRetryUnreplied"
                class="room-retry"
                type="button"
                data-testid="unreplied-retry"
                :disabled="props.retryingUnreplied"
                @click.stop="props.onRetryUnreplied"
              >{{ props.retryingUnreplied ? '重试中…' : '重试' }}</button>
              <span v-if="agent.model" class="room-model">{{ agent.model }}</span>
            </div>
          </div>
          <IconButton
            v-if="props.onOpenConfig"
            label="Leader 配置 / 团队"
            data-testid="leader-config-open"
            class="room-config-entry"
            :on-click="props.onOpenConfig"
          >
            <Icon name="settings" :size="15" />
          </IconButton>
        </div>
        <div class="room-tabs-row">
          <RoomTabs :rooms="props.rooms" active-room-id="direct" :on-select="selectRoom" />
        </div>
      </div>
    </header>

    <div ref="bodyRef" class="room-body" @scroll.passive="onScroll">
      <div class="room-inner">
        <div v-if="closed" class="room-closed-note" role="status">这个房间已关闭，只能查看历史消息。</div>

        <ErrorBanner
          v-if="props.error"
          :message="props.error"
          :on-retry="props.onRetryLoad"
          class="room-error"
        />

        <div v-if="props.loading && !props.messages.length" class="timeline-skeleton" aria-hidden="true">
          <div v-for="index in 4" :key="index" class="skeleton-msg" :class="{ boss: index % 3 === 0 }">
            <span class="skeleton-avatar"></span>
            <span class="skeleton-lines">
              <span class="skeleton-line short"></span>
              <span class="skeleton-line"></span>
            </span>
          </div>
        </div>

        <div v-else-if="!props.room && !props.loading" class="room-gap">
          <EmptyState
            title="直聊房间还没有准备好"
            description="hub 暂未返回这个 leader 的直聊房间；请确认 /api/v1/agents 与 /rooms 已在 M1 提供。"
          />
          <button class="btn btn-sm" type="button" @click="props.onRetryLoad">重试加载</button>
        </div>

        <div v-else-if="!props.messages.length && !props.loading" class="room-empty">
          <EmptyState
            title="还没有对话"
            description="leader 会在直聊里汇报进展、发起审批或知会。先发一条消息，或在 setup 里创建 leader。"
          />
        </div>

        <div v-else class="timeline">
          <MessageItem
            v-for="message in props.messages"
            :key="message.id"
            :message="message"
            :agent="agent"
            :decisions="props.decisions"
            :on-decide="props.onDecide"
            :on-retry-send="props.onRetrySend"
          />
        </div>
      </div>

      <button
        v-if="hasNewMessages"
        type="button"
        class="new-messages-pill"
        @click="scrollToBottom"
      >有新消息 ↓</button>
    </div>

    <div v-if="sendError" class="composer-error" role="alert">{{ sendError }}</div>
    <Composer
      :model-value="draft"
      :disabled="closed || !props.room"
      :sending="sending"
      :on-update="(value) => (draft = value)"
      :on-send="send"
    />
  </section>
</template>
