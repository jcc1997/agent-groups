<script setup lang="ts">
import SelectInput from './SelectInput.vue'

export interface ListFilterOption {
  value: string
  label: string
}

export interface ListFilterItem {
  key: string
  label: string
  value: string
  options: readonly ListFilterOption[]
  testId?: string
  ariaLabel?: string
  minWidth?: string
  maxWidth?: string
}

/**
 * Unified filter bar: one label + Select spec (same as the former
 * IssueFilterBar) plus an optional clear button. Project list passes 1 item,
 * issue list passes 4 + clear.
 */
const props = withDefaults(
  defineProps<{
    items: readonly ListFilterItem[]
    clearable?: boolean
    hasActive?: boolean
    clearLabel?: string
    clearTestId?: string
    testId?: string
    ariaLabel?: string
  }>(),
  { clearable: false, hasActive: false, clearLabel: '清除筛选' },
)

const emit = defineEmits<{
  (event: 'change', key: string, value: string): void
  (event: 'clear'): void
}>()
</script>

<template>
  <div
    class="ui-list-filter"
    role="group"
    :aria-label="props.ariaLabel"
    :data-testid="props.testId"
  >
    <label v-for="item in props.items" :key="item.key" class="ui-list-filter__field">
      <span class="ui-list-filter__label">{{ item.label }}</span>
      <SelectInput
        :model-value="item.value"
        class="ui-list-filter__select"
        :style="{ minWidth: item.minWidth, maxWidth: item.maxWidth }"
        :data-testid="item.testId"
        :aria-label="item.ariaLabel || item.label"
        @update:model-value="(value) => emit('change', item.key, String(value ?? ''))"
      >
        <option v-for="option in item.options" :key="option.value" :value="option.value">
          {{ option.label }}
        </option>
      </SelectInput>
    </label>

    <button
      v-if="props.clearable"
      type="button"
      class="ui-list-filter__clear"
      :class="{ active: props.hasActive }"
      :data-testid="props.clearTestId"
      @click="emit('clear')"
    >{{ props.clearLabel }}</button>
  </div>
</template>

<style scoped>
.ui-list-filter {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-2) var(--space-3);
  min-width: 0;
}
.ui-list-filter__field {
  display: grid;
  gap: var(--space-0-75);
  min-width: 0;
}
.ui-list-filter__label {
  font-family: var(--mono);
  font-size: var(--font-size-8-5);
  letter-spacing: .05em;
  color: var(--muted);
  white-space: nowrap;
}
.ui-list-filter__select {
  width: auto;
  min-width: 112px;
  max-width: 200px;
  height: 28px;
  padding-top: 0;
  padding-bottom: 0;
  font-size: var(--font-size-sm);
}
.ui-list-filter__select:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
.ui-list-filter__clear {
  height: 28px;
  border: 1px solid var(--hair);
  border-radius: var(--radius-sm);
  background: none;
  padding: 0 var(--space-2-5);
  font-family: var(--sans);
  font-size: var(--font-size-10-5);
  color: var(--muted);
  white-space: nowrap;
  cursor: pointer;
}
.ui-list-filter__clear:hover,
.ui-list-filter__clear.active {
  border-color: var(--hair-strong);
  color: var(--ink);
  background: var(--sheet-2);
}
.ui-list-filter__clear:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
/* Phones (<=720): one horizontally scrollable filter rail (~48px tall) instead
   of a 2x2 grid + clear button that ate ~180px and pushed the list down. */
@media (max-width: 720px) {
  .ui-list-filter {
    flex-wrap: nowrap;
    align-items: flex-end;
    gap: var(--space-2);
    overflow-x: auto;
    padding-bottom: var(--space-1);
    scrollbar-width: thin;
  }
  .ui-list-filter__field { flex: 0 0 auto; }
  .ui-list-filter__select {
    width: auto;
    min-width: 0;
    max-width: 152px;
    height: var(--control-height);
    padding-top: 0;
    padding-bottom: 0;
  }
  .ui-list-filter__clear {
    flex: 0 0 auto;
    height: var(--control-height);
  }
  /* issue #139 (<=720): the filter select uses the 16px phone floor. */
  .ui-list-filter__select { font-size: var(--control-font-size); }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .ui-list-filter__label,
  .ui-list-filter__clear {
    font-size: 11px;
  }
}
</style>
