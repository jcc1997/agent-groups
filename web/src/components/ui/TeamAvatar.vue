<script setup lang="ts">
import { computed } from 'vue'
import Avatar from './Avatar.vue'

/**
 * Team avatar: a fixed 2×2 grid of member avatars (Slack / Feishu style).
 * Rooms with fewer than four members leave the remaining cells empty, so the
 * room keeps a stable, recognizable shape everywhere it appears.
 */
const props = defineProps<{
  /** Team members in display order; only the first four are drawn. */
  members: readonly { id: string; name: string }[]
  /** Fallback display name when a room has no named members yet. */
  name?: string
  seed?: string | number
  /** Accessible/tooltip label; usually the room name ("小周 的 Office"). */
  title?: string
  /** sm = 24, md = 28, lg = 32 (matches Avatar). */
  size?: 'sm' | 'md' | 'lg'
}>()

interface AvatarCell {
  id: string
  name: string
  seed: string
}

const shown = computed<AvatarCell[]>(() =>
  (props.members ?? [])
    .filter((member) => member.id || member.name)
    .slice(0, 4)
    .map((member) => ({ id: member.id, name: member.name, seed: member.id || member.name })),
)

/** Always four slots: members first, then a single-name fallback, then blanks. */
const cells = computed<(AvatarCell | null)[]>(() => {
  const list: AvatarCell[] = shown.value.map((member) => ({ ...member }))
  if (!list.length && props.name) {
    list.push({ id: '', name: props.name, seed: String(props.seed ?? props.name) })
  }
  const out: (AvatarCell | null)[] = []
  for (let index = 0; index < 4; index += 1) out.push(list[index] ?? null)
  return out
})
const placeholder = computed(() => shown.value.length === 0 && !props.name)
const classes = computed(() => [
  'team-avatar',
  'ui-team-avatar',
  props.size === 'sm' ? 'ui-team-avatar--sm' : props.size === 'lg' ? 'ui-team-avatar--lg' : 'ui-team-avatar--md',
])
const label = computed(() => props.title || props.name || '团队')

function cellKey(cell: AvatarCell | null, index: number): string {
  return cell ? cell.id || cell.name || String(index) : `empty-${index}`
}
</script>

<template>
  <span
    :class="classes"
    data-testid="team-avatar"
    role="img"
    :title="label"
    :aria-label="label"
  >
    <span class="team-avatar-grid" aria-hidden="true">
      <span
        v-for="(cell, index) in cells"
        :key="cellKey(cell, index)"
        class="team-avatar-cell"
        :class="{ 'is-empty': !cell }"
      >
        <Avatar
          v-if="cell"
          :name="cell.name"
          :seed="cell.seed"
          size="sm"
        />
        <span v-else-if="index === 0 && placeholder" class="team-avatar-empty">团</span>
      </span>
    </span>
  </span>
</template>

<style scoped>
.team-avatar {
  display: inline-grid;
  /* Pin the root's single track: an auto row would grow to the grid's
     content height (the inherited line box) and overflow the fixed box. */
  grid-template-columns: minmax(0, 1fr);
  grid-template-rows: minmax(0, 1fr);
  place-items: stretch;
  flex: 0 0 auto;
  overflow: hidden;
  border: 1px solid var(--hair-strong);
  border-radius: 22%;
  background: var(--paper);
  box-sizing: border-box;
}
.ui-team-avatar--sm { width: 24px; height: 24px; }
.ui-team-avatar--md { width: 28px; height: 28px; }
.ui-team-avatar--lg { width: 32px; height: 32px; }

.team-avatar-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  grid-template-rows: repeat(2, minmax(0, 1fr));
  width: 100%;
  height: 100%;
  gap: var(--space-0-25);
  background: var(--hair);
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.team-avatar-cell {
  min-width: 0;
  min-height: 0;
  width: 100%;
  height: 100%;
  display: block;
  overflow: hidden;
  background: var(--paper);
  /* No inherited line-box strut: cells stay exactly one track tall. */
  line-height: 0;
}
.team-avatar-cell.is-empty { background: var(--paper); }
.team-avatar-cell :deep(.avatar) {
  display: block;
  width: 100%;
  height: 100%;
  border: 0;
  border-radius: 0;
  font-size: 0;
}
.team-avatar-cell :deep(.avatar-img) {
  width: 100%;
  height: 100%;
  border-radius: 0;
  image-rendering: pixelated;
}
.team-avatar-empty {
  display: grid;
  place-items: center;
  width: 100%;
  height: 100%;
  background: var(--sheet-2);
  color: var(--muted);
  font-family: var(--serif);
  font-size: var(--font-size-lg);
  line-height: var(--line-height-1);
}
.ui-team-avatar--sm .team-avatar-empty { font-size: var(--font-size-xs); }
</style>
