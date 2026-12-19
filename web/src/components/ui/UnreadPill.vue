<script setup lang="ts">
import { computed } from 'vue'

/**
 * Unread indicator for room / navigation entries: a red dot by default, or a
 * capped count pill. The accessible name is part of the entry label, so screen
 * readers hear "有未读消息" rather than a bare number.
 */
const props = defineProps<{
  count?: number
  label?: string
  testId?: string
}>()

const hasCount = computed(() => typeof props.count === 'number' && props.count > 0)
const text = computed(() => (hasCount.value ? (props.count! > 99 ? '99+' : String(props.count)) : ''))
const ariaLabel = computed(() => props.label || (hasCount.value ? `${text.value} 条未读消息` : '有未读消息'))
</script>

<template>
  <span
    class="unread-pill"
    :class="{ 'is-count': hasCount }"
    :data-testid="props.testId"
    role="img"
    :aria-label="ariaLabel"
  >{{ text }}</span>
</template>

<style scoped>
.unread-pill {
  display: inline-block;
  flex: 0 0 auto;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--red);
  /* Paper ring keeps the dot legible on avatars and tinted rows (both themes). */
  box-shadow: 0 0 0 1px var(--paper);
}
.unread-pill.is-count {
  display: inline-grid;
  place-items: center;
  width: auto;
  min-width: 15px;
  height: 15px;
  padding: 0 4px;
  border-radius: 8px;
  box-shadow: none;
  color: var(--paper);
  font-family: var(--mono);
  font-size: 8.5px;
  line-height: 1;
}
</style>
