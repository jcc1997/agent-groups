<script setup lang="ts">
import { useViewport } from '../composables/useViewport'
import type { MeetingState } from '../composables/useMeetingStore'
import MeetingDesktop from './room/MeetingDesktop.vue'
import MeetingMedium from './room/MeetingMedium.vue'
import MeetingMobile from './room/MeetingMobile.vue'
import type { BoardViewKind } from '../types'

const props = defineProps<{
  meetingState: MeetingState
  view?: BoardViewKind
}>()

const { size } = useViewport()
const state = props.meetingState

function onPageChange(id: string) { state.pageId = id }
function updateDraft(value: string) { state.draft = value }
function setChatOpen(value: boolean) { state.chatOpen = value }
function send() {
  const text = state.draft.trim()
  if (!text) return
  state.messages.push({ id: String(Date.now()), name: '你', text })
  state.draft = ''
}
</script>

<template>
  <MeetingDesktop
    v-if="size === 'large'"
    :page-id="state.pageId"
    :on-page-change="onPageChange"
    :messages="state.messages"
    :draft="state.draft"
    :on-update="updateDraft"
    :on-send="send"
  />
  <MeetingMedium
    v-else-if="size === 'medium'"
    :page-id="state.pageId"
    :on-page-change="onPageChange"
    :messages="state.messages"
    :draft="state.draft"
    :on-update="updateDraft"
    :on-send="send"
    :chat-open="state.chatOpen"
    :on-chat-open-change="setChatOpen"
  />
  <MeetingMobile
    v-else
    :view="props.view || 'board'"
    :page-id="state.pageId"
    :on-page-change="onPageChange"
    :messages="state.messages"
    :draft="state.draft"
    :on-update="updateDraft"
    :on-send="send"
  />
</template>
