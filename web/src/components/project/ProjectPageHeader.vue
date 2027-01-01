<script setup lang="ts">
import Icon from '../ui/Icon.vue'
import StatusPill from '../ui/StatusPill.vue'

/**
 * Unified project page header (feedback 172/146/150-002).
 *
 * Every project-related page renders the same header:
 * - `/projects`: just the page title；no back control.
 * - all other project pages: large back arrow → bottom-aligned caption
 *   (where the arrow goes back to) → current page name (title) → actions
 *   (create button when the page has one, and the project settings menu).
 */
const props = defineProps<{
  title: string
  titleTestId: string
  /** Caption right of the back arrow; omitted on `/projects` (there is no back). */
  backLabel?: string
  backTestId?: string
  backTitle?: string
  onBack?: () => void
  archived?: boolean
  description?: string
}>()
</script>

<template>
  <header class="page-head project-page-head" data-testid="project-locator-head">
    <div class="project-page-head-main">
      <div v-if="props.backLabel" class="project-page-head-back">
        <!-- 186: arrow and caption are one button, so the whole block goes back. -->
        <button
          type="button"
          class="project-back-button"
          :data-testid="props.backTestId"
          :title="props.backTitle || props.backLabel"
          :aria-label="props.backTitle || props.backLabel"
          @click="props.onBack?.()"
        >
          <Icon name="arrow-left" :size="24" class="project-back-icon" />
          <span class="project-back-caption" data-testid="project-back-caption">{{ props.backLabel }}</span>
        </button>
      </div>
      <div class="project-page-head-copy">
        <div class="project-locator-row">
          <h1
            class="page-title project-page-title"
            :data-testid="props.titleTestId"
            :title="props.title"
          >{{ props.title }}</h1>
          <StatusPill
            v-if="props.archived"
            tone="archived"
            shape="badge"
            data-testid="project-archived-tag"
          >已归档</StatusPill>
        </div>
        <p
          v-if="props.description"
          class="page-sub project-desc"
          data-testid="project-description"
        >{{ props.description }}</p>
      </div>
    </div>
    <div class="project-locator-actions" data-testid="project-locator-actions">
      <slot />
    </div>
  </header>
</template>

<style scoped>
/* 208: far-right actions (settings gear) centre vertically against the whole
   header; back and title copy stay top-aligned inside the main column, whose
   fixed min-height reserves the optional description line so heights stay
   stable across routes (193). */
.project-page-head {
  align-items: center;
  gap: var(--space-4);
  margin-bottom: var(--space-5-5);
}
.project-page-head-main {
  display: flex;
  align-items: flex-start;
  gap: var(--space-4);
  min-width: 0;
  min-height: 66px;
  flex: 1 1 0;
}
.project-page-head-back {
  display: flex;
  align-items: flex-start;
  flex: 0 0 auto;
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
  width: auto;
  min-width: 44px;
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
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--space-1);
  min-width: 0;
  flex: 1 1 auto;
}
.project-locator-row {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
}
.project-page-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.project-desc {
  margin: 0;
  font-size: var(--font-size-md);
  line-height: var(--line-height-relaxed);
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.project-locator-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex: 0 0 auto;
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
