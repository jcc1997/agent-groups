<script setup lang="ts">
/**
 * One status / badge chip for both lists (and the project header): replaces
 * the per-page archived tags + the duplicate issue-status-pill definitions.
 *
 * tone drives colour; shape drives geometry (pill = round status, badge =
 * compact archived/pending tag).
 */
const props = withDefaults(
  defineProps<{
    tone?: 'draft' | 'active' | 'done' | 'bad' | 'archived' | 'pending' | 'neutral'
    shape?: 'pill' | 'badge'
  }>(),
  { tone: 'neutral', shape: 'pill' },
)
</script>

<template>
  <span
    class="ui-status-pill"
    :class="[`ui-status-pill--${props.tone}`, `ui-status-pill--${props.shape}`]"
  ><slot /></span>
</template>

<style scoped>
.ui-status-pill {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--hair);
  font-family: var(--list-pill-font);
  line-height: var(--line-height-base);
  color: var(--muted);
  white-space: nowrap;
}
.ui-status-pill--pill {
  padding: var(--list-pill-py) var(--list-pill-px);
  border-radius: var(--list-pill-radius);
  font-size: var(--list-pill-size);
}
.ui-status-pill--badge {
  padding: var(--list-pill-py) var(--list-badge-px);
  border-radius: var(--list-badge-radius);
  font-size: var(--list-badge-size);
}
.ui-status-pill--neutral { color: var(--muted); }
.ui-status-pill--draft { color: var(--muted); background: var(--sheet-2); }
.ui-status-pill--active {
  color: var(--amber);
  border-color: color-mix(in srgb, var(--amber) 35%, var(--hair));
}
.ui-status-pill--done {
  color: var(--green);
  border-color: color-mix(in srgb, var(--green) 35%, var(--hair));
}
.ui-status-pill--bad {
  color: var(--red);
  border-color: color-mix(in srgb, var(--red) 35%, var(--hair));
}
.ui-status-pill--pending {
  color: var(--copper);
  border-color: color-mix(in srgb, var(--copper) 45%, var(--hair));
  background: color-mix(in srgb, var(--copper) 10%, transparent);
  font-size: var(--list-pill-size);
}
.ui-status-pill--archived {
  color: var(--muted);
  border-color: var(--hair-strong);
}
</style>
