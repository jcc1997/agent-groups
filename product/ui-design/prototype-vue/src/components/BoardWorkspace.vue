<script setup lang="ts">
import { computed, ref } from 'vue'
import { boardPages, meetingMessages } from '../data'

const pageId = ref('p1')
const mobileTab = ref<'board' | 'chat'>('board')
const messages = ref([...meetingMessages])
const draft = ref('')

const page = computed(() => boardPages.find((p) => p.id === pageId.value) || boardPages[0])

function tableRows(text: string): string[][] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => l.replace(/^\||\|$/g, '').split('|').map((c) => c.trim()))
    .filter((cells, i) => i === 0 || !cells.every((c) => /^-{2,}$/.test(c)))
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
    <div class="board-view-switch">
      <button :class="{ active: mobileTab === 'board' }" @click="mobileTab = 'board'">白板</button>
      <button :class="{ active: mobileTab === 'chat' }" @click="mobileTab = 'chat'">讨论</button>
    </div>
    <div class="board-layout">
    <div class="board-board-area">
      <div class="board-toolbar">
        <div>
          <div class="kicker">需求决议白板</div>
          <div class="board-title">支付对账</div>
          <div class="board-sub">所有会议共用 · 当前最新结论</div>
        </div>
      </div>

      <div class="page-tabs">
        <button
          v-for="p in boardPages"
          :key="p.id"
          class="page-tab"
          :class="{ active: p.id === pageId }"
          @click="pageId = p.id"
        >
          {{ p.title }}
        </button>
      </div>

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
        <div v-for="m in messages" :key="m.id" class="discussion-msg">
          <div class="discussion-who">{{ m.name }}</div>
          <div>{{ m.text }}</div>
        </div>
      </div>
      <div class="discussion-composer">
        <input v-model="draft" placeholder="说点什么…" @keydown.enter="send" />
        <button class="btn btn-solid btn-sm" @click="send">发送</button>
      </div>
    </aside>
    </div>

  </div>
</template>
