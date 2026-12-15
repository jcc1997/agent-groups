<script setup lang="ts">
import { ref } from 'vue'
import type { ComposerPayload, Leader, Secretary, Route } from '../../types'
import { routePath } from '../../router'
import { markListFocusPending } from '../../lib/listFocusIntent'
import BossRoom from '../BossRoom.vue'
import Button from '../ui/Button.vue'
import CreateDialog from '../ui/CreateDialog.vue'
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

const showCreate = ref(false)
function focusList(event: FocusEvent) {
  if (paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function onListPointerDown() {
  if (paneMode.value === 'open') paneMode.value = 'narrow'
}
const paneMode = ref<'closed' | 'narrow' | 'open'>('open')

function clickIndex(event: MouseEvent) {
  if (paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom() {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
}

function selectLeader(leader: Leader) {
  markListFocusPending()
  props.onNavigate(routePath({ name: 'leader', leaderId: leader.id, room: 'direct' }))
}
function selectSecretary() {
  if (props.route.name === 'secretary') {
    paneMode.value = 'narrow'
    return
  }
  props.onNavigate(routePath({ name: 'secretary' }))
}
</script>

<template>
  <section class="leader-page secretary-page">
    <PageHeader title="Leader">
      <template #actions>
        <Button :on-click="() => showCreate = true">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <SplitLayout variant="leader" :state="paneMode">
      <template #index>
        <DesktopLeaderIndex
          :leaders="props.leaders"
          :leader-sites="props.leaderSites"
          :secretary="props.secretary"
          :secretary-unread="props.secretaryUnread"
          active-id="secretary"
          :on-select="selectLeader"
          :on-select-secretary="selectSecretary"
          :on-click-index="clickIndex"
          :on-focus-list="focusList"
          :on-pointer-down="onListPointerDown"
        />
      </template>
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
