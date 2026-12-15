<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { ComposerPayload, Leader, Secretary, Route } from '../../types'
import { routePath } from '../../router'
import { consumeListFocusPending, markListFocusPending } from '../../lib/listFocusIntent'
import { useViewport } from '../../composables/useViewport'
import BossRoom from '../BossRoom.vue'
import Button from '../ui/Button.vue'
import CreateDialog from '../ui/CreateDialog.vue'
import Icon from '../Icon.vue'
import PageHeader from '../ui/PageHeader.vue'
import SplitLayout from '../ui/SplitLayout.vue'
import DesktopLeaderIndex from './DesktopLeaderIndex.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  secretary: Secretary
  secretaryUnread: boolean
  secretaryThinking: boolean
  leaderSites: Record<string, string>
  bossSiteText: string
  onNavigate: (path: string) => void
  onCreateLeader: (value: { name: string; runtime: string; model?: string; nodeId?: string }) => void
  onBossRoomSend: (payload: ComposerPayload) => void
}>()

const { width } = useViewport()
/** 721–900 is a compact page stack: the boss room page with a back link only. */
const isCompact = computed(() => width.value > 720 && width.value <= 900)
const paneMode = ref<'closed' | 'narrow' | 'open'>('open')
const viewState = computed<'closed' | 'narrow' | 'open'>(() => (isCompact.value ? 'open' : paneMode.value))
const rail = computed(() => !isCompact.value && viewState.value === 'open')

onMounted(() => {
  // Arriving from a leader-list row keeps the list focused (narrow).
  // A deep link to #/secretary has no intent and opens the boss room.
  if (consumeListFocusPending()) paneMode.value = 'narrow'
})

const showCreate = ref(false)
function focusList(event: FocusEvent) {
  if (isCompact.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function onListPointerDown() {
  if (isCompact.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}

function clickIndex(event: MouseEvent) {
  if (isCompact.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom() {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
}

function selectLeader(leader: Leader) {
  if (!isCompact.value) markListFocusPending()
  props.onNavigate(routePath({ name: 'leader', leaderId: leader.id, room: 'direct' }))
}
function selectSecretary() {
  if (isCompact.value) return
  if (props.route.name === 'secretary') {
    paneMode.value = 'narrow'
    return
  }
  props.onNavigate(routePath({ name: 'secretary' }))
}
function backToList() {
  props.onNavigate(routePath({ name: 'leaders' }))
}
</script>

<template>
  <section class="leader-page secretary-page">
    <PageHeader v-if="!isCompact" title="Leader">
      <template #actions>
        <Button :on-click="() => showCreate = true">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <SplitLayout variant="leader" :state="viewState" :class="{ 'is-compact': isCompact }">
      <template #index>
        <DesktopLeaderIndex
          :leaders="props.leaders"
          :leader-sites="props.leaderSites"
          :secretary="props.secretary"
          :secretary-unread="props.secretaryUnread"
          active-id="secretary"
          :rail="rail"
          :on-select="selectLeader"
          :on-select-secretary="selectSecretary"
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
        <BossRoom
          :secretary="props.secretary"
          :messages="props.secretary.messages"
          :thinking="props.secretaryThinking"
          :site-text="props.bossSiteText"
          :on-send="props.onBossRoomSend"
        />
      </section>
    </SplitLayout>

    <CreateDialog
      v-if="showCreate"
      kind="leader"
      :on-close="() => showCreate = false"
      :on-submit="(value) => { props.onCreateLeader(value); showCreate = false }"
    />
  </section>
</template>
