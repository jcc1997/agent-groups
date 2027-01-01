<script setup lang="ts">
import Icon from '../ui/Icon.vue'
import StatusPill from '../ui/StatusPill.vue'
import type { ProjectHeaderModel } from '../../lib/projectHeader'

/**
 * The one page header of the project area (docs/ui/page-header.md).
 *
 * Presentational only: it renders a `ProjectHeaderModel` (see
 * `lib/projectHeader.ts`) and never reads routes or stores. The shell keeps
 * this element mounted across project routes, and its geometry is fixed:
 * - height: `--project-header-h` (72px desktop / 60px ≤720),
 * - back column: `--project-header-back-w` wide on every project page, so the
 *   title starts at the same x on `/projects` and inside a project,
 * - subtitle slot: `--project-header-sub-h` tall even when empty,
 * - actions stay right-aligned on a fixed rail.
 */
const props = defineProps<{
  model: ProjectHeaderModel
  onBack?: (to: string) => void
}>()
</script>

<template>
  <header class="page-head project-page-head" data-testid="project-locator-head">
    <div class="project-page-head-main">
      <!-- The column is always rendered (empty on /projects) so the title
           never shifts when a back control appears. -->
      <div class="project-page-head-back" :class="{ 'is-empty': !props.model.back }">
        <!-- 186: arrow and caption are one button, so the whole block goes back. -->
        <button
          v-if="props.model.back"
          type="button"
          class="project-back-button"
          :data-testid="props.model.back.testId"
          :title="props.model.back.ariaLabel"
          :aria-label="props.model.back.ariaLabel"
          @click="props.onBack?.(props.model.back.to)"
        >
          <Icon name="arrow-left" :size="24" class="project-back-icon" />
          <span class="project-back-caption" data-testid="project-back-caption">{{ props.model.back.label }}</span>
        </button>
      </div>
      <div class="project-page-head-copy">
        <div class="project-locator-row">
          <h1
            class="page-title project-page-title"
            :data-testid="props.model.title.testId"
            :title="props.model.title.text"
          ><template v-if="props.model.title.prefix">{{ props.model.title.prefix }}</template><span v-if="props.model.title.leaf" :data-testid="props.model.title.leafTestId">{{ props.model.title.leaf }}</span><template v-else>{{ props.model.title.text }}</template></h1>
          <StatusPill
            v-if="props.model.archived"
            tone="archived"
            shape="badge"
            data-testid="project-archived-tag"
          >已归档</StatusPill>
        </div>
        <p
          class="page-sub project-desc"
          :data-testid="props.model.subtitle ? 'project-description' : undefined"
          :title="props.model.subtitleTitle"
        >{{ props.model.subtitle }}</p>
      </div>
    </div>
    <div class="project-locator-actions" data-testid="project-locator-actions">
      <slot />
    </div>
  </header>
</template>

<style scoped>
/* 208/138: fixed-height header. All inner rails are constant:
   - height: --project-header-h (72 / 60 ≤720)
   - back column: --project-header-back-w (46px) always present
   - subtitle slot: --project-header-sub-h (20px) always present
   so switching routes (or going overview ↔ detail) never moves the title or
   the content below by a pixel. */
.project-page-head {
  display: flex;
  align-items: center;
  gap: var(--space-4);
  height: var(--project-header-h);
  margin-bottom: var(--space-5-5);
  box-sizing: border-box;
}
.project-page-head-main {
  display: flex;
  align-items: center;
  gap: var(--space-4);
  min-width: 0;
  height: 100%;
  flex: 1 1 0;
}
.project-page-head-back {
  display: flex;
  align-items: flex-start;
  justify-content: center;
  flex: 0 0 auto;
  align-self: stretch;
  width: var(--project-header-back-w);
  /* 221: pull the whole back column left (not just the arrow) so the enlarged
     arrow stays left while the caption remains centred under it (186/208). */
  margin-left: calc(var(--space-3) * -1);
}
/* 208: vertical ghost back column — large arrow on top, destination caption
   centred below it; one button wraps both so the whole block goes back (186). */
.project-back-button {
  display: inline-flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-0-25);
  width: var(--project-header-back-w);
  height: 48px;
  min-height: 48px;
  padding: var(--space-0-5) var(--space-0-5) var(--space-1);
  border: 1px solid transparent;
  border-radius: var(--radius-xl);
  background: transparent;
  color: var(--ink-2);
  font: inherit;
  line-height: var(--line-height-1);
  cursor: pointer;
  transition:
    background 0.15s var(--ease),
    color 0.15s var(--ease);
}
.project-back-button:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.project-back-button:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.project-back-icon {
  flex: 0 0 auto;
  width: 24px;
  height: 24px;
  margin: 0;
  color: var(--copper-ink);
}
.project-back-caption {
  font-size: var(--font-size-xs);
  line-height: var(--line-height-1-3);
  text-align: center;
  color: var(--muted);
  white-space: nowrap;
}
.project-page-head-copy {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: var(--space-1);
  min-width: 0;
  flex: 1 1 auto;
  height: 100%;
}
.project-locator-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}
.project-page-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
/* The subtitle is a slot: fixed height + single-line ellipsis, empty or not. */
.project-desc {
  margin: 0;
  height: var(--project-header-sub-h);
  line-height: var(--project-header-sub-h);
  font-size: var(--font-size-md);
  color: var(--ink-2);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.project-locator-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2);
  flex: 0 0 auto;
  /* Fixed rail: an empty slot (/projects) is 40px, the same as the gear. */
  min-width: 40px;
  min-height: 40px;
  margin-left: auto;
}
@media (max-width: 720px) {
  .project-page-head {
    gap: var(--space-2);
  }
  .project-page-head-main {
    gap: var(--space-2-5);
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .project-back-caption {
    font-size: 11px;
  }
}
</style>
