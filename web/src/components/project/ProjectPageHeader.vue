<script setup lang="ts">
import Icon from '../ui/Icon.vue'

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
        <button
          type="button"
          class="project-back-button"
          :data-testid="props.backTestId"
          :title="props.backTitle || props.backLabel"
          :aria-label="props.backTitle || props.backLabel"
          @click="props.onBack?.()"
        >
          <Icon name="arrow-left" :size="20" class="project-back-icon" />
        </button>
        <span class="project-back-caption" data-testid="project-back-caption">{{ props.backLabel }}</span>
      </div>
      <div class="project-page-head-copy">
        <div class="project-locator-row">
          <h1
            class="page-title project-page-title"
            :data-testid="props.titleTestId"
            :title="props.title"
          >{{ props.title }}</h1>
          <span
            v-if="props.archived"
            class="project-archived-tag"
            data-testid="project-archived-tag"
          >已归档</span>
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
.project-page-head {
  align-items: flex-end;
  gap: var(--space-4);
  margin-bottom: var(--space-5-5);
}
.project-page-head-main {
  display: flex;
  align-items: flex-end;
  gap: var(--space-2);
  min-width: 0;
  flex: 1 1 auto;
}
.project-page-head-back {
  display: flex;
  align-items: flex-end;
  gap: var(--space-2);
  flex: 0 0 auto;
}
/* Large back arrow with the small bottom-aligned destination caption. */
.project-back-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  min-height: 40px;
  padding: 0;
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
  color: var(--ink-2);
  font: inherit;
  line-height: 1;
  cursor: pointer;
  transition:
    border-color 0.15s var(--ease),
    background 0.15s var(--ease),
    color 0.15s var(--ease);
}
.project-back-button:hover {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
  color: var(--ink);
}
.project-back-button:focus-visible {
  outline: none;
  border-color: var(--copper);
  box-shadow: 0 0 0 3px rgba(160, 78, 44, 0.16);
}
.project-back-icon {
  flex: 0 0 auto;
  width: 20px;
  height: 20px;
  color: var(--copper-ink);
}
.project-back-caption {
  padding-bottom: 4px;
  font-size: 11px;
  line-height: 1.4;
  color: var(--muted);
  white-space: nowrap;
}
.project-page-head-copy {
  display: grid;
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
  margin: var(--space-1) 0 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.project-locator-actions {
  display: flex;
  align-items: flex-end;
  gap: var(--space-2);
  flex: 0 0 auto;
  margin-left: auto;
}
.project-archived-tag {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  padding: 0 4px;
  border: 1px solid var(--hair-strong);
  border-radius: 3px;
  font-family: var(--mono);
  font-size: 8px;
  line-height: 1.5;
  color: var(--muted);
  white-space: nowrap;
}
@media (max-width: 720px) {
  .project-page-head {
    flex-wrap: wrap;
  }
  .project-locator-actions {
    margin-left: 0;
  }
}
</style>
