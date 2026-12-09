<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import Icon from '../ui/Icon.vue'

const props = defineProps<{
  modelValue: string
  disabled?: boolean
  sending?: boolean
  placeholder?: string
  onUpdate: (value: string) => void
  onSend: () => void
}>()

const editor = ref<HTMLTextAreaElement | null>(null)
const canSend = computed(() => props.modelValue.trim().length > 0 && !props.disabled && !props.sending)

function autoGrow(): void {
  const element = editor.value
  if (!element) return
  element.style.height = 'auto'
  element.style.height = `${Math.min(element.scrollHeight, 160)}px`
}

function onInput(event: Event): void {
  props.onUpdate((event.target as HTMLTextAreaElement).value)
  void nextTick(autoGrow)
}

function send(): void {
  if (!canSend.value) return
  props.onSend()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.isComposing) return
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    send()
  }
}

watch(
  () => props.modelValue,
  (value) => {
    if (!value) void nextTick(() => { if (editor.value) editor.value.style.height = 'auto' })
  },
)
</script>

<template>
  <div class="composer ui-composer">
    <div class="composer-box">
      <div class="composer-input-row">
        <textarea
          ref="editor"
          class="composer-textarea"
          data-testid="chat-composer"
          rows="1"
          :value="props.modelValue"
          :placeholder="props.placeholder || '给 leader 发消息；Enter 发送，Shift+Enter 换行'"
          :disabled="props.disabled"
          @input="onInput"
          @keydown="onKeydown"
        ></textarea>
        <button
          class="composer-send"
          type="button"
          data-testid="chat-send"
          aria-label="发送"
          :disabled="!canSend"
          @click="send"
        >
          <Icon name="arrow-up" :size="15" />
        </button>
      </div>
    </div>
  </div>
</template>
