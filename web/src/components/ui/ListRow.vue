<script setup lang="ts">
/**
 * Shared row primitive.
 * - `leader`: full-width clickable leader/agent row.
 * - `setting`: label + trailing control row (used by Settings, Leader config
 *   and dialogs). Outside a settings shell it keeps the existing `.def-row`
 *   look; under `.settings-shell` it becomes the shared settings row with a
 *   bottom hairline and trailing control alignment.
 */
const props = defineProps<{
  variant?: 'leader' | 'setting'
  active?: boolean
  ariaLabel?: string
  onClick?: (event: MouseEvent) => void
}>()

function handleClick(event: MouseEvent) {
  props.onClick?.(event)
}
</script>

<template>
  <button
    v-if="props.variant === 'leader'"
    class="leader-row ui-row ui-row--leader"
    :class="{ active: props.active }"
    :aria-label="props.ariaLabel"
    :aria-current="props.active ? 'true' : undefined"
    type="button"
    @click="handleClick"
  >
    <span class="ui-row__leading"><slot name="leading" /></span>
    <span class="leader-main ui-row__main"><slot /></span>
    <slot name="rail" />
  </button>
  <div
    v-else
    class="def-row ui-row ui-row--setting"
    :class="{ 'ui-row--active': props.active, 'ui-row--clickable': !!props.onClick }"
    @click="handleClick"
  >
    <span class="ui-row__leading"><slot name="leading" /></span>
    <div class="ui-row__main"><slot /></div>
    <span class="ui-row__trailing"><slot name="trailing" /></span>
  </div>
</template>
