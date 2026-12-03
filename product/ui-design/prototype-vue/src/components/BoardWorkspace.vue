<script setup lang="ts">
import { computed, toRef } from 'vue'
import { useViewport } from '../composables/useViewport'
import MeetingDesktop from './room/MeetingDesktop.vue'
import MeetingMedium from './room/MeetingMedium.vue'
import MeetingMobile from './room/MeetingMobile.vue'
import type { BoardViewKind, ComposerPayload, MeetingState } from '../types'
import type { ComposerTokenSource } from '../lib/composerTokens'
import { boardPages } from '../data'
import { boardBlockLabel } from '../lib/board'

const props = defineProps<{
  meetingState: MeetingState
  view?: BoardViewKind
}>()

const { size } = useViewport()
// Keep a live reference: switching leaders must swap the whole meeting state,
// not keep the first leader's captured object.
const state = toRef(props, 'meetingState')
const pageTokenSources = computed<ComposerTokenSource[]>(() => {
  const page = boardPages.find((item) => item.id === state.value.pageId) || boardPages[0]
  return [{
    type: 'page',
    label: '白板节点',
    items: page.blocks.map((block) => ({
      type: 'page',
      id: `${page.id}#^${block.id}`,
      label: `${page.title} · ${boardBlockLabel(block).slice(0, 26)}`,
      description: `白板#${page.id}#^${block.id}`,
    })),
  }]
})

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
    tokens: payload.tokens,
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
    :token-sources="pageTokenSources"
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
    :token-sources="pageTokenSources"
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
    :token-sources="pageTokenSources"
  />
</template>
