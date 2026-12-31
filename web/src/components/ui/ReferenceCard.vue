<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { errorMessage } from '../../api/client'
import { getIssue } from '../../api/projects'
import { resolveChatImageSrc, type ChatImage } from '../../lib/chatImages'
import {
  boardReferenceTarget,
  fileReferenceUrl,
  knowledgeReferencePath,
  referenceIcon,
  referenceSummary,
  referenceTitle,
  referenceTypeLabel,
  type ReferenceCard,
} from '../../lib/referenceCards'
import { useProjectsStore } from '../../stores/projects'
import { useUiStore } from '../../stores/ui'
import Icon from './Icon.vue'
import MessageImages from './MessageImages.vue'

/**
 * One quoted-reference card from `message.data.ref` (board / knowledge / file).
 *
 * The card only holds the target identity. Opening it reuses the target's
 * existing permission-checked surface: the issue whiteboard page, the
 * project knowledge reader, or the authenticated image download.
 */
const props = defineProps<{
  reference: ReferenceCard
  /** Optional "quote again" action (composer insertion); omitted in read-only streams. */
  onQuote?: (card: ReferenceCard) => void
}>()

const router = useRouter()
const projects = useProjectsStore()
const ui = useUiStore()

const title = computed(() => referenceTitle(props.reference))
const summary = computed(() => referenceSummary(props.reference))
const typeLabel = computed(() => referenceTypeLabel(props.reference))
const icon = computed(() => referenceIcon(props.reference))
const fileImages = computed<ChatImage[]>(() =>
  props.reference.kind === 'file'
    ? [{ id: props.reference.id, url: fileReferenceUrl(props.reference) }]
    : [],
)

/** Project id of an issue from already loaded details (no extra request). */
function knownProjectOf(issueId: string): string | undefined {
  for (const detail of Object.values(projects.details)) {
    if (detail.issues.some((item) => item.id === issueId)) return detail.project.id
  }
  return projects.issueDetails[issueId]?.issue.projectId || undefined
}

async function openFile(id: string): Promise<void> {
  // An <a href> cannot attach the bearer token, so resolve the bytes first.
  // Open the tab synchronously (user gesture) and point it at the object URL.
  const popup = typeof window !== 'undefined' ? window.open('', '_blank') : null
  try {
    const src = await resolveChatImageSrc({ id, url: `/api/v1/images/${encodeURIComponent(id)}` })
    if (popup) {
      popup.opener = null
      popup.location.href = src
    } else {
      window.location.assign(src)
    }
  } catch (cause) {
    popup?.close()
    ui.toast(`文件打开失败：${errorMessage(cause)}`, 'error')
  }
}

async function open(): Promise<void> {
  const reference = props.reference
  if (reference.kind === 'file') {
    await openFile(reference.id)
    return
  }
  if (reference.kind === 'knowledge') {
    const path = knowledgeReferencePath(reference)
    if (!path) {
      ui.toast('该知识库目录暂不支持在网页打开', 'info')
      return
    }
    void router?.push(path)
    return
  }
  let projectId = knownProjectOf(reference.issueId)
  if (!projectId) {
    try {
      projectId = (await getIssue(reference.issueId)).issue.projectId
    } catch (cause) {
      ui.toast(`打开白板失败：${errorMessage(cause)}`, 'error')
      return
    }
  }
  if (!projectId) {
    ui.toast('没有找到这个 issue 所属的项目', 'error')
    return
  }
  const target = boardReferenceTarget(reference, projectId)
  void router?.push({ path: target.path, query: target.query })
}
</script>

<template>
  <article
    class="reference-card"
    :class="`reference-card--${props.reference.kind}`"
    data-testid="reference-card"
    :data-reference-type="props.reference.kind"
  >
    <button
      type="button"
      class="reference-card-main"
      data-testid="reference-card-open"
      :aria-label="`打开${typeLabel}：${title}`"
      @click.stop="open"
    >
      <span class="reference-card-icon"><Icon :name="icon" :size="15" /></span>
      <span class="reference-card-copy">
        <span class="reference-card-title" data-testid="reference-card-title">{{ title }}</span>
        <span class="reference-card-meta" data-testid="reference-card-summary">{{ typeLabel }} · {{ summary }}</span>
      </span>
      <Icon name="chevron-right" :size="13" class="reference-card-chevron" />
    </button>
    <MessageImages v-if="props.reference.kind === 'file'" :images="fileImages" />
    <div v-if="props.onQuote" class="reference-card-actions">
      <button
        type="button"
        class="reference-card-quote"
        data-testid="reference-quote"
        @click.stop="props.onQuote?.(props.reference)"
      >引用</button>
    </div>
  </article>
</template>

<style scoped>
.reference-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  margin-top: var(--space-2);
  max-width: 440px;
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  overflow: hidden;
}
.reference-card-main {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-2) var(--space-2-5);
  border: 0;
  background: none;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.reference-card-main:hover { background: var(--state-hover-bg); }
.reference-card-main:focus-visible { outline: var(--focus-outline); outline-offset: -2px; }
.reference-card-icon {
  flex: 0 0 auto;
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: var(--radius-7);
  background: var(--copper-soft);
  color: var(--copper-ink);
}
.reference-card-copy { display: grid; gap: var(--space-0-25); min-width: 0; flex: 1 1 auto; }
.reference-card-title {
  font-family: var(--serif);
  font-size: var(--font-size-13-5);
  line-height: var(--line-height-1-35);
  overflow-wrap: anywhere;
}
.reference-card-meta {
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  line-height: var(--line-height-1-45);
  color: var(--muted);
  overflow-wrap: anywhere;
}
.reference-card-chevron { flex: 0 0 auto; color: var(--muted); }
.reference-card-actions {
  display: flex;
  justify-content: flex-end;
  padding: 0 var(--space-2) var(--space-1-5);
}
.reference-card-quote {
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-pill);
  background: none;
  color: var(--muted);
  font-size: var(--font-size-xs);
  line-height: var(--line-height-relaxed);
  padding: 0 var(--space-2);
  cursor: pointer;
}
.reference-card-quote:hover { border-color: var(--ink-2); color: var(--ink); }
</style>
