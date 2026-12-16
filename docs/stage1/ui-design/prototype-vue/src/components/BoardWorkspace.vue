<script setup lang="ts">
import { computed, toRef } from 'vue'
import { useViewport } from '../composables/useViewport'
import MeetingDesktop from './room/MeetingDesktop.vue'
import MeetingMedium from './room/MeetingMedium.vue'
import MeetingMobile from './room/MeetingMobile.vue'
import Conversation from './room/Conversation.vue'
import type { BoardViewKind, ComposerPayload, MeetingState } from '../types'
import type { ComposerTokenSource } from '../lib/composerTokens'
import { boardPages } from '../data'
import { boardBlockLabel } from '../lib/board'

const props = defineProps<{
  meetingState: MeetingState
  view?: BoardViewKind
  readonly?: boolean
  discussionOnly?: boolean
  mentionNames?: string[]
  secretaryName?: string
  skillIds?: string[]
  onAfterSend?: () => void
}>()

const { size } = useViewport()
// Keep a live reference: switching leaders must swap the whole meeting state,
// not keep the first leader's captured object.
const state = toRef(props, 'meetingState')
const pageTokenSources = computed<ComposerTokenSource[]>(() => {
  const page = boardPages.find((item) => item.id === state.value.pageId) || boardPages[0]
  const sources: ComposerTokenSource[] = [{
    type: 'page',
    label: '白板节点',
    items: page.blocks.map((block) => ({
      type: 'page',
      id: `${page.id}#^${block.id}`,
      label: `${page.title} · ${boardBlockLabel(block).slice(0, 26)}`,
      description: `白板#${page.id}#^${block.id}`,
    })),
  }]
  if (props.mentionNames?.length) {
    sources.push({
      type: 'mention',
      label: '成员',
      items: props.mentionNames.map((name) => ({
        type: 'mention',
        id: name,
        label: name,
        description: name === 'Secretary' || name === props.secretaryName ? '幕僚长' : 'Leader',
      })),
    })
  }
  return props.discussionOnly ? sources.filter((source) => source.type === 'mention') : sources
})

function onPageChange(id: string) { state.value.pageId = id }
function updateDraft(value: string) { state.value.draft = value }
function setChatOpen(value: boolean) { state.value.chatOpen = value }
function send(payload: ComposerPayload) {
  if (props.readonly) return
  if (!payload.text.trim() && !payload.images.length) return
  state.value.messages.push({
    id: String(Date.now()),
    name: '你',
    from: 'boss',
    role: 'Boss',
    text: payload.text.trim(),
    html: payload.html,
    images: payload.images,
    tokens: payload.tokens,
    at: '现在',
  })
  state.value.draft = ''
  props.onAfterSend?.()
  const mentioned = payload.tokens?.some((token) => token.type === 'mention' && token.label === 'Secretary') || payload.text.includes('Secretary')
  if (mentioned && !props.readonly) {
    window.setTimeout(() => {
      state.value.messages.push({
        id: `sec-meet-${Date.now()}`, name: props.secretaryName || 'Old Humpy', from: 'secretary', role: 'Secretary', at: '现在',
        text: '我在。你的 @ 已收到——我会把这条记入会议结论和未决项，并继续收束议程。',
      })
    }, 500)
  }
}
</script>

<template>
  <div v-if="props.discussionOnly" class="meeting-discussion-only">
    <Conversation
      :messages="state.messages"
      :draft="state.draft"
      :on-update="updateDraft"
      :on-send="send"
      :token-sources="pageTokenSources"
      :skill-ids="props.skillIds"
      :readonly="props.readonly"
    />
  </div>
  <MeetingDesktop
    v-else-if="size === 'large'"
    :page-id="state.pageId"
    :on-page-change="onPageChange"
    :messages="state.messages"
    :draft="state.draft"
    :on-update="updateDraft"
    :on-send="send"
    :token-sources="pageTokenSources"
    :skill-ids="props.skillIds"
    :readonly="props.readonly"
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
    :skill-ids="props.skillIds"
    :readonly="props.readonly"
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
    :skill-ids="props.skillIds"
    :readonly="props.readonly"
  />
</template>
