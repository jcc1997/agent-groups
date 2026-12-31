<script setup lang="ts">
/**
 * Unified list container: the single surface (border / radius / background)
 * and scroll model shared by the project list and the issue list.
 *
 * Default scroll model = bounded inner scroll with a sticky column head
 * (previously only the issue list had it). Horizontal scroll appears when a
 * row's content needs a min-width wider than the surface; otherwise the rows
 * stay fluid inside the same container.
 */
const props = withDefaults(
  defineProps<{
    scroll?: boolean
    tag?: 'div' | 'nav'
    testId?: string
    ariaLabel?: string
  }>(),
  { scroll: true, tag: 'div' },
)
</script>

<template>
  <component
    :is="props.tag"
    class="ui-list-surface list-surface"
    :class="{ 'ui-list-surface--scroll': props.scroll }"
    :data-testid="props.testId"
    :aria-label="props.ariaLabel"
  >
    <slot />
  </component>
</template>

<style scoped>
.ui-list-surface {
  min-width: 0;
  max-width: 100%;
  border: 1px solid var(--hair);
  border-radius: var(--list-radius);
  background: var(--list-surface-bg);
  overflow: hidden;
}
.ui-list-surface--scroll {
  max-height: min(46vh, 460px);
  overflow: auto;
}
/* Phones (<=720): the issue list becomes a free-flowing page list instead of a
   capped inner scroller — avoids page scroll + inner scroll stacking. */
@media (max-width: 720px) {
  .ui-list-surface--scroll {
    max-height: none;
    overflow: hidden;
  }
}
</style>
