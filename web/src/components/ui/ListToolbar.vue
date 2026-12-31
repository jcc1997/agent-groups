<script setup lang="ts">
/** Unified list section header: title + count + right-side primary action. */
const props = defineProps<{
  title: string
  count?: number
}>()
</script>

<template>
  <header class="ui-list-toolbar">
    <div class="ui-list-toolbar__copy">
      <h3 class="ui-list-toolbar__title">{{ props.title }}</h3>
      <span v-if="props.count !== undefined" class="ui-list-toolbar__count">{{ props.count }} 个</span>
    </div>
    <div class="ui-list-toolbar__actions"><slot /></div>
  </header>
</template>

<style scoped>
.ui-list-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  margin-bottom: var(--space-3);
}
.ui-list-toolbar__copy {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
}
.ui-list-toolbar__title {
  margin: 0;
  font-family: var(--serif);
  font-size: var(--font-size-2xl);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
}
.ui-list-toolbar__count {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
}
.ui-list-toolbar__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex: 0 0 auto;
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .ui-list-toolbar__count {
    font-size: 11px;
  }
}
</style>
