<script setup lang="ts">
import { computed } from 'vue'
import { renderMarkdown } from '../../lib/markdown'
import { knowledgeFileDir, knowledgeFileName } from '../../lib/projectView'
import { formatBytes } from '../../lib/status'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'

/**
 * Real knowledge file reader (F slice).
 *
 * Markdown files (the only kind the knowledge tree lists) render through the
 * shared safe markdown renderer; anything else read through the API (e.g. a
 * csv/txt path in a deep link) stays verbatim in a scrollable pre block.
 */
const props = withDefaults(
  defineProps<{
    path: string
    content?: string
    bytes?: number
    loading?: boolean
    error?: string
    onRetry?: () => void
  }>(),
  {
    content: '',
    bytes: 0,
    loading: false,
    error: '',
  },
)

const baseName = computed(() => knowledgeFileName(props.path) || '知识文件')
const dir = computed(() => knowledgeFileDir(props.path))
const isMarkdown = computed(() => /\.(md|markdown)$/i.test(props.path))
const isEmpty = computed(() => !props.loading && !props.error && !props.content.trim())
const html = computed(() => (isMarkdown.value ? renderMarkdown(props.content) : ''))
const state = computed(() => (props.loading ? 'loading' : props.error ? 'error' : 'ready'))
</script>

<template>
  <article
    class="knowledge-file"
    data-testid="knowledge-file-view"
    :data-file-path="props.path"
    :data-state="state"
    :aria-busy="props.loading ? 'true' : undefined"
  >
    <header class="knowledge-file-head">
      <div class="kicker knowledge-file-kicker">
        <span>{{ dir || '根目录' }}</span>
        <span v-if="!props.loading && !props.error" class="knowledge-file-size">· {{ formatBytes(props.bytes) }}</span>
      </div>
      <h2 :title="props.path">{{ baseName }}</h2>
    </header>

    <div v-if="props.loading" class="knowledge-file-skeleton" aria-hidden="true" data-testid="knowledge-file-loading">
      <div class="knowledge-file-skeleton-line short"></div>
      <div class="knowledge-file-skeleton-line"></div>
      <div class="knowledge-file-skeleton-line"></div>
      <div class="knowledge-file-skeleton-line medium"></div>
    </div>

    <ErrorBanner
      v-else-if="props.error"
      message="文件加载失败，请重试。"
      :hint="props.error"
      :on-retry="props.onRetry"
      test-id="knowledge-file-error"
    />

    <EmptyState
      v-else-if="isEmpty"
      title="空文件"
      description="这个文件暂时没有内容；保存内容后这里会显示 Markdown。"
      data-testid="knowledge-file-empty"
    />

    <div v-else-if="isMarkdown" class="knowledge-file-body" data-testid="knowledge-file-body" v-html="html"></div>

    <pre v-else class="knowledge-file-raw" data-testid="knowledge-file-body">{{ props.content }}</pre>
  </article>
</template>

<style scoped>
.knowledge-file-kicker {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  overflow-wrap: anywhere;
}
.knowledge-file-size {
  flex: 0 0 auto;
  color: var(--muted);
}
.knowledge-file-head h2 {
  overflow-wrap: anywhere;
}
.knowledge-file-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.knowledge-file-skeleton-line {
  height: 13px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: knowledge-file-pulse 1.3s ease-in-out infinite;
}
.knowledge-file-skeleton-line.short {
  width: 36%;
  height: 20px;
}
.knowledge-file-skeleton-line.medium {
  width: 64%;
}
@keyframes knowledge-file-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .knowledge-file-skeleton-line {
    animation: none;
  }
}
.knowledge-file-body :deep(h3) {
  font-family: var(--serif);
  font-size: 16px;
  font-weight: 500;
  color: var(--ink);
  margin: var(--space-4) 0 var(--space-1-5);
}
.knowledge-file-body :deep(h4),
.knowledge-file-body :deep(h5),
.knowledge-file-body :deep(h6) {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  margin: var(--space-3) 0 var(--space-1-5);
}
.knowledge-file-body :deep(strong) {
  color: var(--ink);
  font-weight: 600;
}
.knowledge-file-body :deep(a) {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.knowledge-file-body :deep(blockquote) {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: 6px;
  background: var(--sheet-2);
  color: var(--muted);
}
.knowledge-file-body :deep(hr) {
  border: 0;
  border-top: 1px solid var(--hair);
  margin: var(--space-4) 0;
}
.knowledge-file-raw {
  margin: 0;
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
  font-family: var(--mono);
  font-size: 11.5px;
  line-height: 1.7;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
