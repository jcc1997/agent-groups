<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ComposerPayload, Message, Secretary } from '../types'
import Avatar from './ui/Avatar.vue'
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
const statusLabel = computed(() => (props.secretary.status === 'busy' ? '工作中' : props.secretary.status === 'sleeping' ? '已停止' : '随行'))

function updateDraft(value: string) {
  draft.value = value
}
function send(payload: ComposerPayload) {
  if (!payload.text.trim() && !payload.images.length) return
  props.onSend(payload)
  draft.value = ''
}
</script>

<template>
  <section class="boss-room" aria-label="Boss room：和 Secretary 的对话">
    <header class="boss-room-head">
      <div class="boss-room-title">
        <span class="boss-room-avatar">
          <Avatar :name="props.secretary.name" seed="secretary" size="md" />
          <span v-if="props.secretary.status !== 'sleeping' && props.secretary.status !== 'stalled'" class="boss-room-online" aria-hidden="true"></span>
        </span>
        <div>
          <div class="boss-room-name-row">
            <h2>{{ props.secretary.name }}</h2>
            <Tag>Secretary</Tag>
            <Tag>{{ statusLabel }}</Tag>
          </div>
        </div>
      </div>
      <div class="boss-room-site mono">
        <Icon name="site" :size="12" />
        <span>{{ props.siteText || 'site: boss room' }}</span>
      </div>
    </header>

    <div class="boss-room-body">
      <div class="boss-room-inner">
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
        <Composer
          v-if="!stopped"
          placeholder="对 Secretary 说点什么…"
          :model-value="draft"
          :on-update="updateDraft"
          :on-send="send"
        />
        <div v-else class="boss-room-stopped" role="status">
          秘书已停止。去 <a href="#/settings/secretary">设置 → Secretary</a> 启动后再发消息。
        </div>
      </div>
    </div>
  </section>
</template>
