<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ComposerPayload, Message, Secretary } from '../types'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import Composer from './ui/Composer.vue'
import Icon from './Icon.vue'
import MessageBubble from './ui/MessageBubble.vue'
import Tag from './ui/Tag.vue'

const props = defineProps<{
  secretary: Secretary
  messages: Message[]
  thinking: boolean
  siteText?: string
  onSend: (payload: ComposerPayload) => void
}>()

const draft = ref('')
const stopped = computed(() => props.secretary.status === 'sleeping')
const suggestions = [
  '有哪些 leader 是 idle 的？',
  '总结一下当前每个 leader 的进度',
  '帮我把周 leader 的审批结论整理出来',
]

function updateDraft(value: string) {
  draft.value = value
}
function send(payload: ComposerPayload) {
  if (!payload.text.trim() && !payload.images.length) return
  props.onSend(payload)
  draft.value = ''
}
function quickAsk(text: string) {
  props.onSend({ html: text, text, images: [] })
}
</script>

<template>
  <section class="boss-room" aria-label="Boss room：和 Secretary 的对话">
    <header class="boss-room-head">
      <div class="boss-room-title">
        <span class="boss-room-avatar">
          <Avatar :name="props.secretary.name" seed="secretary" size="md" />
          <span class="boss-room-online" aria-hidden="true"></span>
        </span>
        <div>
          <div class="boss-room-name-row">
            <h2>{{ props.secretary.name }}</h2>
            <Tag>Secretary</Tag>
            <Tag>全局唯一</Tag>
            <Tag>{{ props.secretary.status === 'busy' ? '工作中' : '随行' }}</Tag>
          </div>
          <p class="boss-room-sub">你的幕僚长 · 替你对接所有 leader · 始终与 boss 同一 site</p>
        </div>
      </div>
      <div class="boss-room-site mono">
        <Icon name="site" :size="12" />
        <span>{{ props.siteText || 'site: boss room' }}</span>
      </div>
    </header>

    <div class="boss-room-body">
      <div class="boss-room-inner">
        <div class="boss-room-intro">
          <span class="kicker">BOSS ROOM</span>
          <p>在这里直接给 Secretary 下指令：派它去找 leader、汇总进度、拉会、起草 prompt。打开这个房间不会改变 site；发消息才会切到 boss room。</p>
        </div>
        <div class="timeline boss-timeline">
          <MessageBubble
            v-for="message in props.messages"
            :key="message.id"
            :name="message.name"
            :seed="message.from === 'boss' ? '你' : 'secretary'"
            :role="message.from === 'boss' ? 'Boss' : '幕僚长'"
            :text="message.text"
            :html="message.html"
            :images="message.images"
            :tone="message.from"
            :at="message.at"
          />
          <div v-if="props.thinking" class="secretary-typing" role="status" aria-live="polite">
            <Avatar :name="props.secretary.name" seed="secretary" size="sm" />
            <span><b>{{ props.secretary.name }}</b> 正在整理…</span>
          </div>
        </div>
      </div>
    </div>

    <div class="boss-room-composer">
      <div class="boss-room-inner">
        <div v-if="!stopped && props.messages.length <= 4" class="boss-quick-row" aria-label="快捷指令">
          <span class="boss-quick-kicker">试试</span>
          <Button v-for="text in suggestions" :key="text" size="sm" :on-click="() => quickAsk(text)">{{ text }}</Button>
        </div>
        <Composer
          v-if="!stopped"
          placeholder="对 Secretary 说点什么…（⌘K 仍是搜索）"
          :model-value="draft"
          :on-update="updateDraft"
          :on-send="send"
        />
        <div v-else class="boss-room-stopped" role="status">
          秘书已停止。去 <a href="#/settings/secretary">设置 → Secretary</a> 启动后再发消息；历史仍可查看。
        </div>
      </div>
    </div>
  </section>
</template>
