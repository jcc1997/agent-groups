<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { formatDateTime } from '../../lib/format'
import {
  PLAYBOOK_SECTIONS,
  parseTrackLine,
  playbookSectionSlug,
  playbookTrackHref,
  type PlaybookSectionSlug,
} from '../../lib/playbook'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import MarkdownView from '../ui/MarkdownView.vue'

/**
 * Project Playbook tab: six-section TOC (fixed order), full Markdown body
 * rendered through the shared safe renderer/MarkdownView, Track links to the
 * filtered issue list, and Boss inline editing of the whole document.
 */
const props = withDefaults(
  defineProps<{
    projectId: string
    content: string
    updatedAt?: string
    loading?: boolean
    error?: string
    /** Current URL hash without `#` (e.g. `frame`). */
    routeHash?: string
    onSave: (content: string) => Promise<string | undefined>
    onRetry?: () => void
    onNavigate: (path: string) => void
  }>(),
  {
    loading: false,
    error: '',
    routeHash: '',
  },
)

const ui = useUiStore()
const editing = ref(false)
const draft = ref(props.content)
const editBase = ref(props.content)
const saving = ref(false)
const saveError = ref('')
const activeSlug = ref<PlaybookSectionSlug | ''>('')
const missingHint = ref('')
const editorRef = ref<HTMLTextAreaElement | null>(null)
const bodyRef = ref<HTMLElement | null>(null)
let handledHashKey = ''

const dirty = computed(() => editing.value && draft.value !== editBase.value)
const { allowLeave } = useUnsavedChanges(dirty)

function scrollTop(): void {
  const main = bodyRef.value?.closest('.main') as HTMLElement | null
  if (main) main.scrollTop = 0
}

function scrollToSlug(slug: string, behavior: ScrollBehavior = 'smooth'): boolean {
  const root = bodyRef.value
  if (!root) return false
  const target = root.querySelector<HTMLElement>(`#${slug}`)
  if (!target) return false
  scrollElementIntoView(target, { behavior, block: 'start' })
  const main = root.closest('.main') as HTMLElement | null
  if (main) {
    const top = target.getBoundingClientRect().top - main.getBoundingClientRect().top + main.scrollTop - 16
    if (Number.isFinite(top)) main.scrollTop = Math.max(0, top)
  }
  return true
}

function selectSection(slug: PlaybookSectionSlug): void {
  missingHint.value = ''
  if (scrollToSlug(slug)) {
    activeSlug.value = slug
    return
  }
  activeSlug.value = ''
  scrollTop()
  missingHint.value = '这一节还没有内容，已回到 Playbook 顶部。'
}

function addTrackLinks(root: HTMLElement): void {
  const trackHeading = root.querySelector<HTMLElement>('#track')
  if (!trackHeading) return
  const trackLevel = Number(trackHeading.tagName.slice(1)) || 2
  const listItems: HTMLLIElement[] = []
  let cursor = trackHeading.nextElementSibling
  while (cursor) {
    if (/^H[1-6]$/.test(cursor.tagName)) {
      const level = Number(cursor.tagName.slice(1)) || 2
      const slug = playbookSectionSlug(cursor.textContent ?? '')
      if ((slug && slug !== 'track') || level <= trackLevel) break
    }
    cursor.querySelectorAll<HTMLLIElement>('li').forEach((item) => listItems.push(item))
    cursor = cursor.nextElementSibling
  }
  const seen = new Set<string>()
  for (const li of listItems) {
    const parsed = parseTrackLine(li.textContent ?? '')
    if (!parsed) continue
    const key = parsed.name.toLowerCase()
    if (seen.has(key)) {
      li.remove()
      continue
    }
    seen.add(key)
    const anchor = document.createElement('a')
    anchor.className = 'playbook-track-link'
    anchor.setAttribute('data-testid', 'playbook-track-link')
    anchor.dataset.trackName = parsed.name
    anchor.href = playbookTrackHref(props.projectId, parsed.name)
    anchor.title = `${parsed.name}：${parsed.responsibility}`
    anchor.textContent = `${parsed.name}：${parsed.responsibility}`
    li.textContent = ''
    li.appendChild(anchor)
  }
}

function applyAnchors(): void {
  const root = bodyRef.value
  if (!root) return
  const headings = root.querySelectorAll<HTMLElement>('h1, h2, h3, h4, h5, h6')
  const seen = new Set<string>()
  for (const heading of headings) {
    const slug = playbookSectionSlug(heading.textContent ?? '')
    if (!slug) continue
    if (seen.has(slug)) {
      heading.removeAttribute('id')
      continue
    }
    seen.add(slug)
    heading.id = slug
    heading.dataset.playbookSection = slug
    heading.classList.add('playbook-heading')
  }
  addTrackLinks(root)
}

async function syncAnchorsAndHash(): Promise<void> {
  if (editing.value) return
  await nextTick()
  if (editing.value || !bodyRef.value) return
  applyAnchors()
  await nextTick()
  if (props.loading) return
  const rawHash = (props.routeHash ?? '').replace(/^#/, '').trim()
  const hashKey = `${props.projectId}|${rawHash}`
  if (handledHashKey === hashKey) return
  if (!rawHash) {
    handledHashKey = hashKey
    activeSlug.value = ''
    return
  }
  const known = PLAYBOOK_SECTIONS.some((section) => section.slug === rawHash)
  if (!known) {
    // Unknown hashes fall back to the top of the Playbook.
    handledHashKey = hashKey
    activeSlug.value = ''
    scrollTop()
    return
  }
  const exists = Boolean(bodyRef.value?.querySelector(`#${rawHash}`))
  if (!exists) {
    handledHashKey = hashKey
    activeSlug.value = ''
    scrollTop()
    return
  }
  handledHashKey = hashKey
  activeSlug.value = rawHash as PlaybookSectionSlug
  scrollToSlug(rawHash, 'auto')
}

function exitEdit(nextContent = props.content): void {
  editing.value = false
  saveError.value = ''
  draft.value = nextContent
  editBase.value = nextContent
}

function startEdit(): void {
  if (props.loading || props.error) return
  allowLeave.value = false
  draft.value = props.content
  editBase.value = props.content
  saveError.value = ''
  missingHint.value = ''
  editing.value = true
  void nextTick(() => editorRef.value?.focus())
}

async function cancelEdit(): Promise<void> {
  if (saving.value) return
  if (dirty.value) {
    // Reuse the unsaved-changes confirmation copy, but do not consume the
    // route-leave allowance: cancelling stays on the page, so a later dirty
    // navigation must still ask.
    const result = await ui.confirm({
      title: '有未保存的修改，离开将丢失。',
      confirmLabel: '离开',
      cancelLabel: '留下',
      danger: true,
    })
    if (!result.ok) return
  }
  exitEdit(props.content)
  await syncAnchorsAndHash()
}

async function save(): Promise<void> {
  if (saving.value) return
  if (!draft.value.trim()) {
    saveError.value = 'Playbook 内容不能为空。'
    return
  }
  saving.value = true
  saveError.value = ''
  try {
    const failure = await props.onSave(draft.value)
    if (failure) {
      saveError.value = failure
      return
    }
    const saved = draft.value
    editBase.value = saved
    editing.value = false
    ui.toast('Playbook 已保存')
    await syncAnchorsAndHash()
  } catch (cause) {
    saveError.value = cause instanceof Error ? cause.message : '保存 Playbook 失败，请重试。'
  } finally {
    saving.value = false
  }
}

function onBodyClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  const anchor = target?.closest?.('a.playbook-track-link') as HTMLAnchorElement | null
  if (!anchor || !bodyRef.value?.contains(anchor)) return
  const href = anchor.getAttribute('href') ?? ''
  if (!href) return
  event.preventDefault()
  event.stopPropagation()
  props.onNavigate(href)
}

function onWindowKeydown(event: KeyboardEvent): void {
  if (!editing.value || ui.isConfirmOpen) return
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void save()
    return
  }
  if (event.key === 'Escape') {
    event.preventDefault()
    void cancelEdit()
  }
}

watch(
  () => props.content,
  (next) => {
    if (!editing.value) {
      draft.value = next
      editBase.value = next
      return
    }
    // SSE while editing: never overwrite the user's unsaved text. Cancel
    // drops back to the latest server content once confirmed.
    if (!dirty.value) {
      draft.value = next
      editBase.value = next
    }
  },
)

watch(
  () => [props.content, props.routeHash, props.loading, props.error, editing.value, props.projectId] as const,
  () => {
    void syncAnchorsAndHash()
  },
  { immediate: true, flush: 'post' },
)

onMounted(() => {
  window.addEventListener('keydown', onWindowKeydown)
  void syncAnchorsAndHash()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown)
})
</script>

<template>
  <section class="playbook-panel" data-testid="playbook-page" :data-project-id="props.projectId">
    <div class="playbook-toolbar">
      <div class="playbook-title-wrap">
        <h2 class="playbook-title">Playbook</h2>
        <span v-if="props.updatedAt" class="playbook-updated" data-testid="playbook-updated-at">
          更新于 {{ formatDateTime(props.updatedAt) }}
        </span>
      </div>
      <div class="playbook-actions">
        <Button
          v-if="!editing"
          size="sm"
          variant="outline"
          data-testid="playbook-edit"
          :disabled="props.loading || Boolean(props.error)"
          :on-click="startEdit"
        >编辑</Button>
        <template v-else>
          <Button
            size="sm"
            variant="quiet"
            data-testid="playbook-cancel"
            :disabled="saving"
            :on-click="() => void cancelEdit()"
          >取消</Button>
          <Button
            size="sm"
            variant="solid"
            data-testid="playbook-save"
            :loading="saving"
            :disabled="saving"
            :on-click="() => void save()"
          >{{ saving ? '保存中…' : '保存' }}</Button>
        </template>
      </div>
    </div>

    <p v-if="saveError" class="playbook-save-error" role="alert" data-testid="playbook-save-error">{{ saveError }}</p>

    <div class="playbook-layout">
      <nav class="playbook-toc" aria-label="Playbook 目录" data-testid="playbook-toc">
        <button
          v-for="section in PLAYBOOK_SECTIONS"
          :key="section.slug"
          type="button"
          class="playbook-toc-item"
          :class="{ active: activeSlug === section.slug }"
          :aria-current="activeSlug === section.slug ? 'location' : undefined"
          :data-testid="`playbook-toc-${section.slug}`"
          @click="selectSection(section.slug)"
        >{{ section.label }}</button>
        <p v-if="missingHint" class="playbook-missing-hint" data-testid="playbook-missing-hint">{{ missingHint }}</p>
      </nav>

      <div class="playbook-main">
        <ErrorBanner
          v-if="props.error"
          message="Playbook 加载失败，请重试。"
          :hint="props.error"
          :retrying="props.loading"
          :on-retry="props.onRetry"
          test-id="playbook-load-error"
        />
        <div
          v-else-if="props.loading && !props.content"
          class="playbook-skeleton"
          aria-hidden="true"
          data-testid="playbook-loading"
        >
          <div class="playbook-skeleton-line short"></div>
          <div class="playbook-skeleton-line"></div>
          <div class="playbook-skeleton-line"></div>
          <div class="playbook-skeleton-line medium"></div>
        </div>
        <template v-else-if="editing">
          <textarea
            ref="editorRef"
            v-model="draft"
            class="textarea ui-control playbook-editor"
            data-testid="playbook-editor"
            aria-label="Playbook Markdown"
            spellcheck="false"
            :disabled="saving"
          ></textarea>
          <p class="playbook-edit-hint">整篇 Markdown 覆盖保存；⌘/Ctrl+Enter 保存，Esc 取消。</p>
        </template>
        <div
          v-else
          ref="bodyRef"
          class="playbook-body"
          data-testid="playbook-body"
          @click="onBodyClick"
        >
          <MarkdownView :source="props.content" />
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.playbook-panel {
  display: grid;
  gap: var(--space-4);
  min-width: 0;
}
.playbook-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding-bottom: var(--space-2-5);
  border-bottom: 1px solid var(--hair);
}
.playbook-title-wrap {
  display: flex;
  align-items: baseline;
  gap: var(--space-2-5);
  min-width: 0;
  flex-wrap: wrap;
}
.playbook-title {
  font-family: var(--serif);
  font-size: 22px;
  font-weight: 500;
  line-height: 1.2;
}
.playbook-updated {
  font-family: var(--mono);
  font-size: 9px;
  color: var(--muted);
}
.playbook-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  flex: 0 0 auto;
}
.playbook-save-error {
  margin: 0;
  padding: var(--space-1-5) var(--space-2-5);
  border: 1px solid var(--red);
  border-radius: 6px;
  background: var(--red-soft);
  color: var(--red);
  font-size: 11.5px;
  line-height: 1.55;
}
.playbook-layout {
  display: grid;
  grid-template-columns: 148px minmax(0, 1fr);
  gap: var(--space-6);
  align-items: start;
  min-width: 0;
}
.playbook-toc {
  position: sticky;
  top: var(--space-2);
  display: grid;
  gap: 2px;
  align-content: start;
  min-width: 0;
}
.playbook-toc-item {
  width: 100%;
  border: 0;
  border-left: 2px solid transparent;
  border-radius: 0 5px 5px 0;
  background: none;
  padding: var(--space-1-5) var(--space-2);
  text-align: left;
  font-family: var(--mono);
  font-size: 11px;
  color: var(--muted);
  cursor: pointer;
}
.playbook-toc-item:hover {
  color: var(--ink);
  background: var(--sheet-2);
}
.playbook-toc-item.active {
  color: var(--ink);
  border-left-color: var(--copper);
  background: var(--sheet-2);
  font-weight: 600;
}
.playbook-missing-hint {
  margin: var(--space-2) 0 0;
  padding: 0 var(--space-2);
  font-size: 10px;
  line-height: 1.5;
  color: var(--muted);
}
.playbook-main {
  min-width: 0;
}
.playbook-body {
  min-width: 0;
  font-size: 13px;
  line-height: 1.75;
  color: var(--ink-2);
}
.playbook-body :deep(h1) {
  font-family: var(--serif);
  font-size: 25px;
  font-weight: 500;
  line-height: 1.25;
  color: var(--ink);
  margin: 0 0 var(--space-4);
}
.playbook-body :deep(h2) {
  font-family: var(--serif);
  font-size: 19px;
  font-weight: 500;
  line-height: 1.3;
  color: var(--ink);
  margin: var(--space-6) 0 var(--space-2);
  padding-top: var(--space-1);
  scroll-margin-top: var(--space-3);
}
.playbook-body :deep(h3),
.playbook-body :deep(h4),
.playbook-body :deep(h5),
.playbook-body :deep(h6) {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink);
  margin: var(--space-4) 0 var(--space-1-5);
}
.playbook-body :deep(p) {
  margin: 0 0 var(--space-2-5);
}
.playbook-body :deep(ul),
.playbook-body :deep(ol) {
  margin: 0 0 var(--space-3);
  padding-left: var(--space-5-5);
}
.playbook-body :deep(li) {
  margin: var(--space-0-75) 0;
}
.playbook-body :deep(a) {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.playbook-body :deep(code) {
  font-family: var(--mono);
  font-size: 11.5px;
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--sheet-2);
}
.playbook-body :deep(pre) {
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
  overflow: auto;
}
.playbook-body :deep(blockquote) {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: 6px;
  background: var(--sheet-2);
  color: var(--muted);
}
.playbook-body :deep(table) {
  width: 100%;
  border-collapse: collapse;
  font-size: 12px;
  margin: 0 0 var(--space-3);
}
.playbook-body :deep(th),
.playbook-body :deep(td) {
  border-bottom: 1px solid var(--hair);
  padding: var(--space-1-5) var(--space-2);
  text-align: left;
}
.playbook-body :deep(.playbook-track-link) {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 1px var(--space-1-5);
  margin: 0 calc(var(--space-1-5) * -1);
  border-radius: 4px;
  background: var(--copper-soft);
  color: var(--copper-ink);
  text-decoration: none;
  font-weight: 500;
}
.playbook-body :deep(.playbook-track-link:hover) {
  text-decoration: underline;
}
.playbook-editor {
  width: 100%;
  min-height: 460px;
  font-family: var(--mono);
  font-size: 12px;
  line-height: 1.7;
  resize: vertical;
  tab-size: 2;
}
.playbook-edit-hint {
  margin: var(--space-2) 0 0;
  font-size: 10.5px;
  color: var(--muted);
}
.playbook-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.playbook-skeleton-line {
  height: 13px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: playbook-pulse 1.3s ease-in-out infinite;
}
.playbook-skeleton-line.short {
  width: 32%;
  height: 20px;
}
.playbook-skeleton-line.medium {
  width: 68%;
}
@keyframes playbook-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .playbook-skeleton-line {
    animation: none;
  }
}
@media (max-width: 900px) {
  .playbook-layout {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-3);
  }
  .playbook-toc {
    position: static;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .playbook-toc-item {
    width: auto;
    border-left: 0;
    border-bottom: 2px solid transparent;
    border-radius: 4px;
  }
  .playbook-toc-item.active {
    border-left-color: transparent;
    border-bottom-color: var(--copper);
  }
  .playbook-missing-hint {
    width: 100%;
    padding: 0;
  }
}
</style>
