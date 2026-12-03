<script setup lang="ts">
import { toRef } from 'vue'
import { useViewport } from '../composables/useViewport'
import MeetingDesktop from './room/MeetingDesktop.vue'
import MeetingMedium from './room/MeetingMedium.vue'
import MeetingMobile from './room/MeetingMobile.vue'
import type { BoardViewKind, ComposerPayload, MeetingState } from '../types'

const props = defineProps<{
  meetingState: MeetingState
  view?: BoardViewKind
}>()

const { size } = useViewport()
// Keep a live reference: switching leaders must swap the whole meeting state,
// not keep the first leader's captured object.
const state = toRef(props, 'meetingState')

function onPageChange(id: string) { state.value.pageId = id }
function updateDraft(value: string) { state.value.draft = value }
function setChatOpen(value: boolean) { state.value.chatOpen = value }
function send(payload: ComposerPayload) {
  if (!payload.text.trim() && !payload.images.length) return
  state.value.messages.push({
    id: String(Date.now()),
    name: '你',
    text: payload.text.trim(),
    html: payload.html,
    images: payload.images,
    mentions: payload.mentions,
    at: '现在',
  })
  state.value.draft = ''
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
