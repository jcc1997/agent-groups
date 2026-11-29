<script setup lang="ts">
import Icon from '../Icon.vue'

const props = defineProps<{
  modelValue: string
  onUpdate: (value: string) => void
  onSend: () => void
  placeholder?: string
  sendLabel?: string
  compact?: boolean
}>()

function handleInput(event: Event) {
  props.onUpdate((event.target as HTMLInputElement).value)
}
</script>

<template>
  <div :class="['ui-composer', props.compact ? 'discussion-composer' : 'composer']">
    <div class="composer-box">
      <input
        :value="props.modelValue"
        :placeholder="props.placeholder || '说点什么…'"
        :aria-label="props.placeholder || '消息'"
        @input="handleInput"
        @keydown.enter="props.onSend"
      />
      <button
        class="composer-send"
        type="button"
        :aria-label="props.sendLabel || '发送'"
        :disabled="!props.modelValue.trim()"
        @click="props.onSend"
      >
        <Icon name="arrow-up" :size="15" />
      </button>
    </div>
  </div>
</template>
