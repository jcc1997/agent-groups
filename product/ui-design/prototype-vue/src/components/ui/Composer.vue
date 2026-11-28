<script setup lang="ts">
import Button from './Button.vue'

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
    <div class="composer-inner">
    <input
      :value="props.modelValue"
      :placeholder="props.placeholder || '说点什么…'"
      :aria-label="props.placeholder || '消息'"
      @input="handleInput"
      @keydown.enter="props.onSend"
    />
    <Button variant="solid" :size="props.compact ? 'sm' : 'md'" :on-click="props.onSend">
      {{ props.sendLabel || '发送' }}
    </Button>
    </div>
  </div>
</template>
