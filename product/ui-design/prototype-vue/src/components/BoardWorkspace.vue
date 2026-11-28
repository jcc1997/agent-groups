<script setup lang="ts">
import { computed, ref } from 'vue'
import Tabs from './ui/Tabs.vue'
import Composer from './ui/Composer.vue'
import MessageBubble from './ui/MessageBubble.vue'
import PageHeader from './ui/PageHeader.vue'
import { boardPages, meetingMessages } from '../data'

const pageId = ref('p1')
const mobileTab = ref<'board' | 'chat'>('board')
const messages = ref([...meetingMessages])
const draft = ref('')

const page = computed(() => boardPages.find((p) => p.id === pageId.value) || boardPages[0])
const pageTabs = computed(() => boardPages.map((p) => ({ id: p.id, label: p.title })))
const mobileTabs = [
  { id: 'board', label: '白板' },
  { id: 'chat', label: '讨论' },
]

function tableRows(text: string): string[][] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => l.replace(/^\||\|$/g, '').split('|').map((c) => c.trim()))
    .filter((cells, i) => i === 0 || !cells.every((c) => /^-{2,}$/.test(c)))
}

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
  <div class="board-workspace" :class="{ 'mobile-chat': mobileTab === 'chat' }">
    <Tabs
      class="board-view-switch"
      :items="mobileTabs"
      :model-value="mobileTab"
      variant="segmented"
      :on-select="(id) => mobileTab = id as 'board' | 'chat'"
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

        <div class="board-main">
          <div class="board-blocks">
            <template v-for="block in page.blocks" :key="block.id">
              <div class="board-block">
                <h2 v-if="block.type === 'heading'" class="board-h2">{{ block.text }}</h2>
                <p v-else-if="block.type === 'paragraph'" class="board-p">{{ block.text }}</p>
                <ul v-else-if="block.type === 'list'" class="board-ul">
                  <li v-for="line in block.text.split('\n')" :key="line" class="board-li">{{ line.replace(/^\s*[-*]\s*/, '') }}</li>
                </ul>
                <table v-else-if="block.type === 'table'" class="board-table">
                  <thead>
                    <tr><th v-for="cell in tableRows(block.text)[0]" :key="cell">{{ cell }}</th></tr>
                  </thead>
                  <tbody>
                    <tr v-for="(row, i) in tableRows(block.text).slice(1)" :key="i">
                      <td v-for="(cell, j) in row" :key="j">{{ cell }}</td>
                    </tr>
                  </tbody>
                </table>
                <div v-else-if="block.type === 'diagram'" class="board-diagram">
                  <template v-for="(node, i) in block.text.split('→')" :key="i">
                    <span v-if="i" class="board-arrow">→</span>
                    <span class="board-node">{{ node.trim() }}</span>
                  </template>
                </div>
              </div>
            </template>
          </div>
        </div>
      </div>

      <aside class="discussion desktop-discussion">
        <div class="discussion-head">
          <b>讨论</b><span class="small muted">3 人</span>
        </div>
        <div class="discussion-body">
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
          :model-value="draft"
          :on-update="updateDraft"
          :on-send="send"
        />
      </aside>
    </div>
  </div>
</template>
