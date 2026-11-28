<script setup lang="ts">
import { computed, ref } from 'vue'
import Tabs from './ui/Tabs.vue'
import Composer from './ui/Composer.vue'
import MessageBubble from './ui/MessageBubble.vue'
import PageHeader from './ui/PageHeader.vue'
import BoardBlock from './domain/BoardBlock.vue'
import { boardPages, meetingMessages } from '../data'
import type { BoardViewKind } from '../types'

const props = defineProps<{
  view?: BoardViewKind
  onViewChange: (view: BoardViewKind) => void
}>()

const pageId = ref('p1')
const view = computed(() => props.view || 'board')
const messages = ref([...meetingMessages])
const draft = ref('')

const page = computed(() => boardPages.find((p) => p.id === pageId.value) || boardPages[0])
const pageTabs = computed(() => boardPages.map((p) => ({ id: p.id, label: p.title })))
const mobileTabs = [
  { id: 'board', label: '白板' },
  { id: 'chat', label: '讨论' },
]
const participants = computed(() => {
  return new Set([...messages.value.map((message) => message.name), '你']).size
})

function updateDraft(value: string) {
  draft.value = value
}
function send() {
  const text = draft.value.trim()
  if (!text) return
  messages.value.push({ id: String(Date.now()), name: '你', text })
  draft.value = ''
}
</script>

<template>
  <div class="board-workspace" :class="{ 'mobile-chat': view === 'chat' }">
    <Tabs
      class="board-view-switch"
      :items="mobileTabs"
      :model-value="view"
      :on-select="(id) => props.onViewChange(id as BoardViewKind)"
    />

    <div class="board-layout">
      <div class="board-board-area">
        <PageHeader variant="board" kicker="需求决议白板" title="支付对账" sub="所有会议共用 · 当前最新结论" />

        <Tabs
          class="ui-page-tabs"
          :items="pageTabs"
          :model-value="pageId"
          :on-select="(id) => pageId = id"
        />

        <div class="board-blocks" role="document" aria-label="白板正文">
          <BoardBlock v-for="block in page.blocks" :key="block.id" :block="block" />
        </div>
      </div>

      <aside class="discussion desktop-discussion" aria-label="讨论">
        <div class="discussion-head">
          <b>讨论</b><span class="small muted">{{ participants }} 人</span>
        </div>
        <div class="discussion-body" role="log" aria-live="polite">
          <MessageBubble
            v-for="m in messages"
            :key="m.id"
            variant="compact"
            :name="m.name"
            :text="m.text"
          />
        </div>
        <Composer
          compact
          placeholder="说点什么…"
          :model-value="draft"
          :on-update="updateDraft"
          :on-send="send"
        />
      </aside>
    </div>

    <div class="mobile-board-composer">
      <Composer
        compact
        placeholder="说点什么…"
        :model-value="draft"
        :on-update="updateDraft"
        :on-send="send"
      />
    </div>
  </div>
</template>
