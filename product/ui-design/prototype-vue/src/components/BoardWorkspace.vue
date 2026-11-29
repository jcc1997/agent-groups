<script setup lang="ts">
import { computed, ref } from 'vue'
import { boardPages, meetingMessages } from '../data'
import { useViewport } from '../composables/useViewport'
import MeetingDesktop from './room/MeetingDesktop.vue'
import MeetingMedium from './room/MeetingMedium.vue'
import MeetingMobile from './room/MeetingMobile.vue'
import type { BoardViewKind } from '../types'

const props = defineProps<{
  view?: BoardViewKind
}>()

const { size } = useViewport()
const pageId = ref('p1')
const messages = ref([...meetingMessages])
const draft = ref('')
const page = computed(() => boardPages.find((p) => p.id === pageId.value) || boardPages[0])

function onPageChange(id: string) { pageId.value = id }
function updateDraft(value: string) { draft.value = value }
function send() {
  const text = draft.value.trim()
  if (!text) return
  messages.value.push({ id: String(Date.now()), name: '你', text })
  draft.value = ''
}
</script>

<template>
  <MeetingDesktop
    v-if="size === 'large'"
    :page-id="pageId"
    :on-page-change="onPageChange"
    :messages="messages"
    :draft="draft"
    :on-update="updateDraft"
    :on-send="send"
  />
  <MeetingMedium
    v-else-if="size === 'medium'"
    :page-id="pageId"
    :on-page-change="onPageChange"
    :messages="messages"
    :draft="draft"
    :on-update="updateDraft"
    :on-send="send"
  />
  <MeetingMobile
    v-else
    :view="props.view || 'board'"
    :page-id="pageId"
    :on-page-change="onPageChange"
    :messages="messages"
    :draft="draft"
    :on-update="updateDraft"
    :on-send="send"
  />
</template>
