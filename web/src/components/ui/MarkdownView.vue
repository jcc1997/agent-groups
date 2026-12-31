<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { resolvePoolImageSrc } from '../../lib/chatImages'
import { enhanceMarkdown } from '../../lib/enhanceMarkdown'
import type { IssueRefTarget } from '../../lib/issueRefs'
import { renderMarkdown } from '../../lib/markdown'
import { buildMentionTargets } from '../../lib/mentionChips'
import router, { routePath } from '../../router'
import { useAgentsStore } from '../../stores/agents'
import { useCoSStore } from '../../stores/cos'
import { useIssueRefsStore } from '../../stores/issueRefs'
import { useProjectsStore } from '../../stores/projects'

/**
 * Shared Markdown surface (issue 3). Renders `source` through the safe
 * markdown-it renderer and enhances the mounted DOM (copy buttons and
 * mermaid diagrams). Attributes such as `class` and `data-testid` fall through
 * to the root element, so existing layout selectors keep working.
 *
 * When `issueProjectId` is supplied, `#<number>` references with a known
 * project issue render as links with a hover title/status tooltip.
 */
const props = defineProps<{
  source: string
  mentions?: readonly string[] | null
  /** Explicit project context for `#11` issue references; omitted = plain text. */
  issueProjectId?: string
  /**
   * Explicit issue refs chosen from `#` search (message `data.issueRefs`).
   * They win over the project-context map so cross-project `#123` links resolve.
   */
  issueRefs?: readonly IssueRefTarget[]
  /**
   * Document mode: render Hub image-pool references through an authenticated
   * fetch (blob URL), reject local filesystem paths, and click-to-zoom images.
   */
  documentImages?: boolean
}>()
defineOptions({ inheritAttrs: true })

const agents = useAgentsStore()
const cosStore = useCoSStore()
const issueRefsStore = useIssueRefsStore()
const projectsStore = useProjectsStore()
const root = ref<HTMLElement | null>(null)
const mentionTargets = computed(() =>
  buildMentionTargets({
    mentions: props.mentions,
    agents: agents.agents,
    cos: cosStore.agent,
  }),
)
const issueRefs = computed(() => {
  const merged = new Map(issueRefsStore.targetsFor(props.issueProjectId))
  for (const ref of props.issueRefs ?? []) merged.set(ref.number, ref)
  return merged
})
const html = computed(() =>
  renderMarkdown(props.source ?? '', {
    mentions: mentionTargets.value,
    issueRefs: issueRefs.value,
    poolImages: props.documentImages === true,
  }),
)

watch(
  () => props.issueProjectId,
  (projectId) => {
    if (projectId) issueRefsStore.ensure(projectId)
  },
  { immediate: true },
)

watch(
  () => (props.issueRefs ?? []).map((ref) => ref.projectId).join(','),
  () => {
    for (const ref of props.issueRefs ?? []) {
      if (ref.projectId) issueRefsStore.ensure(ref.projectId)
    }
  },
  { immediate: true },
)

// Keep issue titles/statuses fresh when the project's issues change via SSE.
watch(
  () => projectsStore.issueActivity,
  (activity) => {
    if (activity && props.issueProjectId && activity.projectId === props.issueProjectId) {
      issueRefsStore.refresh(activity.projectId)
    }
  },
)

/** Only agents with a real page are routable from a mention chip. */
function mentionPath(agentId: string): string | null {
  const agent = agents.agents.find((item) => item.id === agentId)
  if (agent?.role === 'leader') {
    return routePath({ name: 'leader-config', leaderId: agentId })
  }
  if (agent?.role === 'cos' || (cosStore.agent?.id && cosStore.agent.id === agentId)) {
    return routePath({ name: 'leaders' })
  }
  return null
}

function onMarkdownClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  if (props.documentImages) {
    const image = target?.closest?.<HTMLImageElement>('img.md-image')
    if (image && root.value?.contains(image)) {
      const src = image.currentSrc || image.src
      if (src) {
        event.preventDefault()
        event.stopPropagation()
        openLightbox(src, image.alt || '')
        return
      }
    }
  }
  const issueLink = target?.closest?.<HTMLElement>('[data-testid="issue-ref"]')
  if (issueLink && root.value?.contains(issueLink)) {
    // Modified/middle clicks keep native anchor behaviour (open in new tab).
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return
    event.preventDefault()
    event.stopPropagation()
    const href = issueLink.getAttribute('href') ?? ''
    if (href) void router.push(href)
    return
  }
  const chip = target?.closest?.<HTMLElement>('[data-testid="mention-chip"]')
  if (!chip || !root.value?.contains(chip)) return
  // A mention chip opens the agent page only; never open a thread or trigger
  // message/room click handlers from the surrounding bubble.
  event.preventDefault()
  event.stopPropagation()
  const agentId = chip.dataset.agentId ?? ''
  if (!agentId || chip.dataset.navigable === 'false') return
  const path = mentionPath(agentId)
  if (!path) return
  void router.push(path)
}

function closeLightbox(): void {
  if (lightboxEl) {
    lightboxEl.remove()
    lightboxEl = null
  }
  if (typeof document !== 'undefined') document.removeEventListener('keydown', onLightboxKeydown)
}

function onLightboxKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    closeLightbox()
  }
}

let lightboxEl: HTMLDivElement | null = null

function openLightbox(src: string, alt: string): void {
  if (typeof document === 'undefined') return
  closeLightbox()
  const overlay = document.createElement('div')
  overlay.className = 'md-image-lightbox'
  overlay.dataset.testid = 'md-image-lightbox'
  overlay.setAttribute('role', 'dialog')
  overlay.setAttribute('aria-modal', 'true')
  overlay.setAttribute('aria-label', alt || '图片预览')
  const image = document.createElement('img')
  image.src = src
  image.alt = alt
  image.dataset.testid = 'md-image-lightbox-img'
  const close = document.createElement('button')
  close.type = 'button'
  close.className = 'md-image-lightbox-close'
  close.setAttribute('aria-label', '关闭预览')
  close.textContent = '×'
  close.addEventListener('click', (event) => {
    event.stopPropagation()
    closeLightbox()
  })
  overlay.append(image, close)
  overlay.addEventListener('click', closeLightbox)
  document.body.appendChild(overlay)
  document.addEventListener('keydown', onLightboxKeydown)
  lightboxEl = overlay
}

onBeforeUnmount(closeLightbox)

/** Replace a failed image with its alt text so the layout stays readable. */
function showImageFallback(image: HTMLImageElement): void {
  if (!image.isConnected || image.dataset.mdImageFallback === 'true') return
  image.dataset.mdImageFallback = 'true'
  const fallback = document.createElement('span')
  fallback.className = 'md-image-error'
  fallback.dataset.testid = 'md-image-error'
  fallback.textContent = image.alt || '图片加载失败'
  image.replaceWith(fallback)
}

/** Resolve deferred Hub images (authenticated fetch) and wire load failures. */
function enhanceDocumentImages(container: HTMLElement): void {
  if (!props.documentImages) return
  for (const image of Array.from(container.querySelectorAll<HTMLImageElement>('img.md-image'))) {
    if (image.dataset.mdImageBound === 'true') continue
    image.dataset.mdImageBound = 'true'
    image.addEventListener('load', () => {
      image.dataset.mdImageState = 'loaded'
    })
    image.addEventListener('error', () => showImageFallback(image))
    const poolSrc = image.dataset.mdPoolSrc ?? ''
    if (!poolSrc) continue
    void resolvePoolImageSrc(poolSrc)
      .then((src) => {
        if (!image.isConnected) return
        image.src = src
      })
      .catch(() => showImageFallback(image))
  }
}

function enhance(): void {
  if (!root.value) return
  void enhanceMarkdown(root.value)
  enhanceDocumentImages(root.value)
}

onMounted(() => {
  void nextTick(enhance)
})

watch(html, () => {
  void nextTick(enhance)
})
</script>

<template>
  <div ref="root" @click="onMarkdownClick" v-html="html"></div>
</template>
