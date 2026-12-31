<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  runtime: string
  model?: string
  tone?: 'default' | 'leader' | 'niuma'
}>()

const label = computed(() => props.runtime || 'runtime 未知')
</script>

<template>
  <span
    class="runtime-badge"
    :class="'runtime-badge--' + (props.tone || 'default')"
    data-testid="runtime-badge"
    :data-runtime="props.runtime"
    :title="props.model ? `${props.runtime} · ${props.model}` : props.runtime"
  >
    {{ label }}<span v-if="props.model" class="runtime-badge-model"> · {{ props.model }}</span>
  </span>
</template>

<style scoped>
.runtime-badge {
  display: inline-flex;
  align-items: center;
  gap: var(--space-0-5);
  max-width: 100%;
  font-family: var(--mono);
  font-size: var(--font-size-8-5);
  letter-spacing: .02em;
  color: var(--muted);
  border: 1px solid var(--hair);
  border-radius: var(--radius-xs);
  padding: 0 var(--space-1);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.runtime-badge--leader { color: var(--ink-2); }
.runtime-badge--niuma { background: var(--sheet-2); }
.runtime-badge-model { color: var(--muted); }

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .runtime-badge {
    font-size: 11px;
  }
}
</style>
