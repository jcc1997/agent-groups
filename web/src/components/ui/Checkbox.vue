<script setup lang="ts">
import { computed, useId } from 'vue'
import Icon from './Icon.vue'

/**
 * Shared checkbox control. Keeps a real native `<input type="checkbox">` for
 * focus / keyboard (Space) / label semantics and paints it with the design
 * tokens; `modelValue` is the single source of truth (controlled).
 */
defineOptions({ inheritAttrs: false })

const props = defineProps<{
  modelValue: boolean
  disabled?: boolean
  /** Optional visible label rendered next to the box (leave empty inside an
   * existing row label so labels never nest). */
  label?: string
}>()
const emit = defineEmits<{ (event: 'update:modelValue', value: boolean): void }>()

const generatedId = useId()
const inputId = computed(() => (props.label ? `ui-checkbox-${generatedId}` : undefined))

function onChange(event: Event): void {
  if (props.disabled) return
  emit('update:modelValue', (event.target as HTMLInputElement).checked)
}
</script>

<template>
  <component
    :is="props.label ? 'label' : 'span'"
    class="ui-checkbox"
    :class="{ 'ui-checkbox--disabled': props.disabled }"
  >
    <input
      :id="inputId"
      v-bind="$attrs"
      class="ui-checkbox__input"
      type="checkbox"
      :checked="props.modelValue"
      :disabled="props.disabled"
      @change="onChange"
    />
    <Icon v-if="props.modelValue" class="ui-checkbox__check" name="check" :size="11" />
    <span v-if="props.label" class="ui-checkbox__label">{{ props.label }}</span>
  </component>
</template>

<style scoped>
.ui-checkbox {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  vertical-align: middle;
  line-height: var(--line-height-1);
  cursor: pointer;
}
.ui-checkbox--disabled {
  cursor: not-allowed;
  opacity: .55;
}
.ui-checkbox__input {
  appearance: none;
  -webkit-appearance: none;
  width: 16px;
  height: 16px;
  margin: 0;
  flex: 0 0 auto;
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-4);
  background: var(--sheet);
  cursor: inherit;
  transition: background-color .15s var(--ease), border-color .15s var(--ease), box-shadow .15s var(--ease);
}
.ui-checkbox__input:hover:not(:disabled) {
  border-color: var(--copper);
}
.ui-checkbox__input:checked {
  background: var(--copper);
  border-color: var(--copper);
}
.ui-checkbox__input:focus-visible {
  outline: none;
  border-color: var(--copper);
  box-shadow: var(--focus-ring);
}
.ui-checkbox__check {
  position: absolute;
  left: 2.5px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--sheet);
  pointer-events: none;
}
.ui-checkbox__label {
  font-size: var(--font-size-md);
  color: var(--ink);
}
</style>
