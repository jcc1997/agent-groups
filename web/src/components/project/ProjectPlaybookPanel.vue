<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { formatDateTime } from '../../lib/format'
import {
  PLAYBOOK_SECTIONS,
  emptyPlaybookSections,
  parsePlaybookSections,
  parseTrackLine,
  playbookTrackHref,
  serializePlaybookSections,
  splitPlaybookPreamble,
  type PlaybookSectionMap,
  type PlaybookSectionSlug,
} from '../../lib/playbook'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import MarkdownView from '../ui/MarkdownView.vue'

/**
 * Project Playbook tab: the six Playbook terms (Track / Frame / Brief /
 * Handback / Rollup / Proposal) shown and edited as separate Markdown blocks,
 * merged back into canonical `## Track` ... Markdown on save. Track links open
 * the issue list filtered by that Track.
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
const draft = ref<PlaybookSectionMap>(emptyPlaybookSections())
const draftPreamble = ref('')
const editBase = ref('')
const saving = ref(false)
const saveError = ref('')
const activeSlug = ref<PlaybookSectionSlug | ''>('')
const viewRef = ref<HTMLElement | null>(null)
const bodyRef = ref<HTMLElement | null>(null)
let handledHashKey = ''

const parsed = computed(() => parsePlaybookSections(props.content))
const sections = computed(() => parsed.value.sections)
const preambleExtra = computed(() => splitPlaybookPreamble(parsed.value.preamble).extra)

const dirty = computed(
  () => editing.value && serializePlaybookSections(draft.value, draftPreamble.value) !== editBase.value,
)
const { allowLeave } = useUnsavedChanges(dirty)

function scrollTop(): void {
  const main = viewRef.value?.closest('.main') as HTMLElement | null
  if (main) main.scrollTop = 0
}

function scrollToSlug(slug: string, behavior: ScrollBehavior = 'smooth'): boolean {
  const root = viewRef.value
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
  activeSlug.value = slug
  scrollToSlug(slug)
}

function enhanceTrackLinks(): void {
  const trackSection = bodyRef.value?.querySelector<HTMLElement>('[data-testid="playbook-section-track"]')
  if (!trackSection) return
  const seen = new Set<string>()
  const items = Array.from(trackSection.querySelectorAll<HTMLLIElement>('li'))
  for (const item of items) {
    const parsedItem = parseTrackLine(item.textContent ?? '')
    if (!parsedItem) continue
    const key = parsedItem.name.toLowerCase()
    if (seen.has(key)) {
      item.remove()
      continue
    }
    seen.add(key)
    if (item.querySelector('a.playbook-track-link')) continue
    item.textContent = ''
    const text = document.createElement('span')
    text.className = 'playbook-track-text'
    text.textContent = `${parsedItem.name}：${parsedItem.responsibility}`
    item.appendChild(text)
    // The description stays plain text; a separate trailing link says where it
    // goes (feedback 090): 看该 Track 的 issue → /projects/:id/issues?track=...
    const anchor = document.createElement('a')
    anchor.className = 'playbook-track-link'
    anchor.setAttribute('data-testid', 'playbook-track-link')
    anchor.dataset.trackName = parsedItem.name
    anchor.href = playbookTrackHref(props.projectId, parsedItem.name)
    const hint = `查看该 Track 的 issue：${parsedItem.name}`
    anchor.title = hint
    anchor.setAttribute('aria-label', hint)
    anchor.textContent = '看该 Track 的 issue'
    item.appendChild(anchor)
  }
}

async function syncViewAndHash(): Promise<void> {
  if (editing.value) return
  await nextTick()
  if (editing.value || !bodyRef.value) return
  enhanceTrackLinks()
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
  if (!known || !viewRef.value?.querySelector(`#${rawHash}`)) {
    handledHashKey = hashKey
    activeSlug.value = ''
    scrollTop()
    return
  }
  handledHashKey = hashKey
  activeSlug.value = rawHash as PlaybookSectionSlug
  scrollToSlug(rawHash, 'auto')
}

function resetDraft(content: string): void {
  const base = parsePlaybookSections(content)
  draft.value = { ...base.sections }
  draftPreamble.value = base.preamble
  editBase.value = serializePlaybookSections(base.sections, base.preamble)
}

function exitEdit(nextContent = props.content): void {
  editing.value = false
  saveError.value = ''
  resetDraft(nextContent)
}

function startEdit(): void {
  if (props.loading || props.error) return
  allowLeave.value = false
  saveError.value = ''
  resetDraft(props.content)
  editing.value = true
  void nextTick(() => viewRef.value?.querySelector<HTMLTextAreaElement>('textarea')?.focus())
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
  await syncViewAndHash()
}

async function save(): Promise<void> {
  if (saving.value) return
  const nextContent = serializePlaybookSections(draft.value, draftPreamble.value)
  if (!nextContent.trim()) {
    saveError.value = 'Playbook 内容不能为空。'
    return
  }
  saving.value = true
  saveError.value = ''
  try {
    const failure = await props.onSave(nextContent)
    if (failure) {
      saveError.value = failure
      return
    }
    editBase.value = nextContent
    editing.value = false
    ui.toast('Playbook 已保存')
    await syncViewAndHash()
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
    if (!editing.value) return
    // SSE while editing: never overwrite the user's unsaved text. Cancel
    // drops back to the latest server content once confirmed.
    if (!dirty.value) resetDraft(next)
  },
)

watch(
  () => [props.content, props.routeHash, props.loading, props.error, editing.value, props.projectId] as const,
  () => {
    void syncViewAndHash()
  },
  { immediate: true, flush: 'post' },
)

onMounted(() => {
  window.addEventListener('keydown', onWindowKeydown)
  void syncViewAndHash()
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
      </nav>

      <div ref="viewRef" class="playbook-main">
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
          <div class="playbook-editors" data-testid="playbook-editors">
            <div v-for="section in PLAYBOOK_SECTIONS" :key="section.slug" class="playbook-edit-field">
              <label
                :id="section.slug"
                :for="`playbook-editor-${section.slug}`"
                class="playbook-edit-label"
                :data-playbook-section="section.slug"
              >{{ section.label }}</label>
              <textarea
                :id="`playbook-editor-${section.slug}`"
                v-model="draft[section.slug]"
                class="textarea ui-control playbook-editor"
                :data-testid="`playbook-editor-${section.slug}`"
                :aria-label="`${section.label} Markdown`"
                spellcheck="false"
                :disabled="saving"
              ></textarea>
            </div>
          </div>
          <p class="playbook-edit-hint">六个区块分别按 Markdown 编辑，保存时按 Track / Frame / Brief / Handback / Rollup / Proposal 顺序合并；⌘/Ctrl+Enter 保存，Esc 取消。</p>
        </template>
        <div
          v-else
          ref="bodyRef"
          class="playbook-body"
          data-testid="playbook-body"
          @click="onBodyClick"
        >
          <div v-if="preambleExtra" class="playbook-preamble playbook-md" data-testid="playbook-preamble">
            <MarkdownView :source="preambleExtra" />
          </div>
          <section
            v-for="section in PLAYBOOK_SECTIONS"
            :key="section.slug"
            class="playbook-section"
            :data-testid="`playbook-section-${section.slug}`"
          >
            <h2
              :id="section.slug"
              class="playbook-section-title"
              :data-playbook-section="section.slug"
            >{{ section.label }}</h2>
            <p
              v-if="!sections[section.slug]"
              class="playbook-section-empty"
              data-testid="playbook-section-empty"
            >这一节还没有内容。</p>
            <div v-else class="playbook-section-body playbook-md">
              <MarkdownView :source="sections[section.slug]" />
            </div>
          </section>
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
  font-size: var(--font-size-22);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-2);
}
.playbook-updated {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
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
  border-radius: var(--radius-md);
  background: var(--red-soft);
  color: var(--red);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-1-55);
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
  gap: var(--space-0-5);
  align-content: start;
  min-width: 0;
}
.playbook-toc-item {
  width: 100%;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  padding: var(--space-1-5) var(--space-2);
  text-align: left;
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--muted);
  cursor: pointer;
}
.playbook-toc-item:hover {
  color: var(--ink);
  background: var(--sheet-2);
}
/* 184: active TOC item uses a tinted fill, no left border bar. */
.playbook-toc-item.active {
  color: var(--ink);
  background: color-mix(in srgb, var(--copper) 12%, var(--sheet));
  font-weight: var(--font-weight-semibold);
}
.playbook-main {
  min-width: 0;
}
.playbook-body {
  min-width: 0;
  font-size: var(--font-size-lg);
  line-height: var(--line-height-1-75);
  color: var(--ink-2);
}
.playbook-section {
  min-width: 0;
}
.playbook-section + .playbook-section {
  margin-top: var(--space-5);
}
.playbook-preamble {
  margin: 0 0 var(--space-4);
}
.playbook-section-title {
  font-family: var(--serif);
  font-size: 19px;
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-3);
  color: var(--ink);
  margin: 0 0 var(--space-2);
  padding-top: var(--space-1);
  scroll-margin-top: var(--space-3);
}
.playbook-section-empty {
  margin: 0;
  font-size: var(--font-size-md);
  color: var(--muted);
}
.playbook-md {
  min-width: 0;
}
.playbook-md :deep(h1) {
  font-family: var(--serif);
  font-size: var(--font-size-22);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-25);
  color: var(--ink);
  margin: 0 0 var(--space-3);
}
.playbook-md :deep(h2) {
  font-family: var(--serif);
  font-size: var(--font-size-17);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-3);
  color: var(--ink);
  margin: var(--space-4) 0 var(--space-2);
}
.playbook-md :deep(h3),
.playbook-md :deep(h4),
.playbook-md :deep(h5),
.playbook-md :deep(h6) {
  font-size: var(--font-size-13-5);
  font-weight: var(--font-weight-semibold);
  color: var(--ink);
  margin: var(--space-4) 0 var(--space-1-5);
}
.playbook-md :deep(p) {
  margin: 0 0 var(--space-2-5);
}
.playbook-md :deep(ul),
.playbook-md :deep(ol) {
  margin: 0 0 var(--space-3);
  padding-left: var(--space-5-5);
}
.playbook-md :deep(li) {
  margin: var(--space-0-75) 0;
}
.playbook-md :deep(a) {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.playbook-md :deep(code) {
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  padding: var(--space-0-25) var(--space-1);
  border-radius: var(--radius-4);
  background: var(--sheet-2);
}
.playbook-md :deep(pre) {
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  overflow: auto;
}
.playbook-md :deep(blockquote) {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  color: var(--muted);
}
.playbook-md :deep(table) {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--font-size-md);
  margin: 0 0 var(--space-3);
}
.playbook-md :deep(th),
.playbook-md :deep(td) {
  border-bottom: 1px solid var(--hair);
  padding: var(--space-1-5) var(--space-2);
  text-align: left;
}
.playbook-md :deep([data-testid='playbook-section-track'] li) {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2) var(--space-3);
  flex-wrap: wrap;
}
.playbook-md :deep(.playbook-track-text) {
  flex: 1 1 auto;
  min-width: 0;
}
.playbook-md :deep(.playbook-track-link) {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  padding: var(--space-0-25) var(--space-2);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-pill);
  background: var(--sheet);
  color: var(--copper-ink);
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  line-height: var(--line-height-relaxed);
  text-decoration: none;
  white-space: nowrap;
}
.playbook-md :deep(.playbook-track-link:hover),
.playbook-md :deep(.playbook-track-link:focus-visible) {
  border-color: var(--copper);
  background: var(--sheet-2);
  color: var(--ink);
}
.playbook-editors {
  display: grid;
  gap: var(--space-4);
  min-width: 0;
}
.playbook-edit-field {
  display: grid;
  gap: var(--space-1-5);
  min-width: 0;
}
.playbook-edit-label {
  font-family: var(--serif);
  font-size: var(--font-size-17);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-3);
  color: var(--ink);
  scroll-margin-top: var(--space-3);
}
.playbook-editor {
  width: 100%;
  min-height: 120px;
  font-family: var(--mono);
  font-size: var(--font-size-md);
  line-height: var(--line-height-loose);
  resize: vertical;
  tab-size: 2;
}
.playbook-edit-hint {
  margin: var(--space-2) 0 0;
  font-size: var(--font-size-10-5);
  color: var(--muted);
}
.playbook-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.playbook-skeleton-line {
  height: 13px;
  border-radius: var(--radius-sm);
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
    border-radius: var(--radius-4);
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .playbook-edit-hint {
    font-size: 11px;
  }
}
</style>
