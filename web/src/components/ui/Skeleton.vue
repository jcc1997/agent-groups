<script setup lang="ts">
import { computed } from 'vue'

export type SkeletonVariant = 'text' | 'row' | 'chat' | 'card'

/**
 * Shared loading skeleton used on first load (never over existing content).
 * Pure static blocks using existing tokens so light/dark and height stay stable.
 */
const props = withDefaults(
  defineProps<{
    variant?: SkeletonVariant
    /** Number of text lines for `text`. */
    lines?: number
    /** Number of items for `row`, `chat` and `card`. */
    count?: number
    /** Shorten the last text line. */
    short?: boolean
    testId?: string
  }>(),
  {
    variant: 'text',
    lines: 1,
    count: 1,
    short: false,
  },
)

const itemCount = computed(() => {
  const value = props.variant === 'text' ? props.lines : props.count
  return Math.max(1, Math.floor(value) || 1)
})
</script>

<template>
  <div
    class="ui-skeleton"
    :class="[`ui-skeleton--${props.variant}`, { 'is-short': props.short }]"
    :data-variant="props.variant"
    :data-testid="props.testId || 'skeleton'"
    aria-hidden="true"
  >
    <template v-if="props.variant === 'text'">
      <span
        v-for="index in itemCount"
        :key="index"
        class="ui-skeleton__line"
        :class="{ 'is-short': props.short && index === itemCount }"
      ></span>
    </template>
    <template v-else-if="props.variant === 'row'">
      <div v-for="index in itemCount" :key="index" class="ui-skeleton__row">
        <span class="ui-skeleton__dot"></span>
        <span class="ui-skeleton__copy">
          <span class="ui-skeleton__line"></span>
          <span class="ui-skeleton__line is-short"></span>
        </span>
      </div>
    </template>
    <template v-else-if="props.variant === 'chat'">
      <div v-for="index in itemCount" :key="index" class="ui-skeleton__chat">
        <span class="ui-skeleton__dot"></span>
        <span class="ui-skeleton__bubble">
          <span class="ui-skeleton__line is-short"></span>
          <span class="ui-skeleton__line"></span>
        </span>
      </div>
    </template>
    <template v-else>
      <div v-for="index in itemCount" :key="index" class="ui-skeleton__card">
        <span class="ui-skeleton__line is-short"></span>
        <span class="ui-skeleton__line"></span>
        <span class="ui-skeleton__line"></span>
      </div>
    </template>
  </div>
</template>

<style scoped>
.ui-skeleton {
  display: grid;
  gap: var(--space-2);
  width: 100%;
  min-width: 0;
}
.ui-skeleton__line {
  display: block;
  width: 100%;
  height: 11px;
  border: 1px solid var(--hair);
  border-radius: var(--radius-4);
  background: var(--sheet-2);
  box-sizing: border-box;
}
.ui-skeleton__line.is-short {
  width: 58%;
}
.ui-skeleton--text.is-short .ui-skeleton__line:last-child {
  width: 58%;
}
.ui-skeleton__row,
.ui-skeleton__chat {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  min-height: 44px;
  box-sizing: border-box;
}
.ui-skeleton__chat {
  min-height: 52px;
}
.ui-skeleton__dot {
  flex: 0 0 auto;
  width: 28px;
  height: 28px;
  border: 1px solid var(--hair);
  border-radius: var(--radius-circle);
  background: var(--sheet-2);
}
.ui-skeleton__chat .ui-skeleton__dot {
  width: 32px;
  height: 32px;
}
.ui-skeleton__copy,
.ui-skeleton__bubble {
  flex: 1;
  display: grid;
  gap: var(--space-1-5);
  min-width: 0;
}
.ui-skeleton__bubble {
  padding: var(--space-2) var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}
.ui-skeleton__card {
  display: grid;
  gap: var(--space-1-5);
  min-height: 92px;
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-sizing: border-box;
}
</style>
