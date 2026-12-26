<script setup lang="ts">
/**
 * Shared form field used across dialogs, Leader config and Settings.
 *
 * Layout contract (settings spec):
 * - `stacked` (default): label above control, optional hint below.
 * - `row`: left label column (fixed 128px) + right control column; hint sits
 *   under the control. Use inside `.ui-form-rows` for card-like form rows.
 * - Labels are muted 12px; hints use the shared `.ui-hint` tone.
 */
const props = defineProps<{
  label: string
  hint?: string
  forId?: string
  layout?: 'stacked' | 'row'
}>()
</script>

<template>
  <label class="field ui-field" :class="{ 'ui-field--row': props.layout === 'row' }" :for="props.forId">
    <span class="field-label">{{ props.label }}</span>
    <span class="ui-field__control"><slot /></span>
    <span v-if="props.hint" class="ui-field__hint">{{ props.hint }}</span>
  </label>
</template>
