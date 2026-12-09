<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { getBoard, parseBoardRefs } from '../api/boards'
import { errorMessage } from '../api/client'
import type { Board, BoardBlock, BoardPage, BoardWarning } from '../api/types'
import { useProjectsStore } from '../stores/projects'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import Tabs from '../components/ui/Tabs.vue'

const route = useRoute()
const router = useRouter()
const projects = useProjectsStore()

const projectId = computed(() => String(route.params.id ?? ''))
const requirementId = computed(() => String(route.params.reqId ?? ''))

const board = ref<Board | null>(null)
const loading = ref(false)
const error = ref('')
const activePageId = ref('')

const requirement = computed(
  () => projects.requirementDetails[requirementId.value]?.requirement,
)
const project = computed(
  () => projects.details[projectId.value]?.project ?? projects.projects.find((item) => item.id === projectId.value),
)

const pages = computed<BoardPage[]>(() => board.value?.pages ?? [])
const activePage = computed<BoardPage | undefined>(
  () => pages.value.find((page) => page.pageId === activePageId.value) ?? pages.value[0],
)
const warnings = computed<BoardWarning[]>(() => board.value?.warnings ?? [])

const pageTabs = computed(() => pages.value.map((page) => ({ id: page.pageId, label: page.title })))

function blockWarnings(blockId: string): BoardWarning[] {
  return warnings.value.filter(
    (warning) => warning.kind === 'missingBlock' && (warning.blockId === blockId || warning.targetBlockId === blockId),
  )
}

function referenceExists(pageId: string, blockId: string): boolean {
  const page = pages.value.find((item) => item.pageId === pageId)
  return Boolean(page?.blocks.some((block) => block.id === blockId))
}

async function jumpToRef(pageId: string, blockId: string): Promise<void> {
  if (!referenceExists(pageId, blockId)) return
  activePageId.value = pageId
  await nextTick()
  document.getElementById(`board-block-${blockId}`)?.scrollIntoView({ behavior: 'smooth', block: 'center' })
}

function blockParts(block: BoardBlock): ReturnType<typeof parseBoardRefs> {
  return parseBoardRefs(block.text)
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    await Promise.all([projects.loadProject(projectId.value), projects.loadRequirement(requirementId.value)])
    board.value = await getBoard(requirementId.value)
    if (!activePageId.value) activePageId.value = board.value.pages[0]?.pageId ?? ''
  } catch (cause) {
    error.value = errorMessage(cause)
    board.value = null
  } finally {
    loading.value = false
  }
}

onMounted(load)

function backToProject(): void {
  void router.push({ name: 'project', params: { id: projectId.value }, query: { req: requirementId.value } })
}
</script>

<template>
  <section
    class="board-page"
    data-testid="board-page"
    :data-board-id="requirementId"
    :data-project-id="projectId"
    :data-read-only="board?.readOnly ? 'true' : 'false'"
  >
    <PageHeader
      :title="requirement?.title || '需求白板'"
      :sub="board?.readOnly ? '决议白板 · 只读（编辑由 leader/niuma 完成）' : '决议白板'"
    >
      <template #actions>
        <Button size="sm" :on-click="backToProject">返回需求</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="error"
      :message="error"
      hint="请确认 GET /api/v1/boards/{requirementId} 可用。"
      :on-retry="load"
    />

    <div v-if="loading && !board" class="board-skeleton" aria-hidden="true">
      <div class="skeleton-line short"></div>
      <div class="skeleton-row"></div>
      <div class="skeleton-row"></div>
    </div>

    <EmptyState
      v-else-if="board && !pages.length"
      title="白板还没有内容"
      description="leader 用 page_create / block_insert 写入范围、方案、风险、待讨论后，这里会按页渲染。"
    >
      <Button size="sm" :on-click="backToProject">返回需求</Button>
    </EmptyState>

    <template v-else-if="board">
      <div class="board-page-strip">
        <Tabs :items="pageTabs" :model-value="activePage?.pageId || ''" :on-select="(id) => (activePageId = id)" />
        <span v-if="project" class="board-source mono">{{ project.name }}</span>
      </div>

      <div v-if="activePage" class="board-page-content">
        <div class="board-page-head">
          <div>
            <div class="kicker">白板页</div>
            <h2 class="board-page-title">{{ activePage.title }}</h2>
          </div>
          <div class="board-page-meta mono">
            <span>{{ activePage.blocks.length }} 块</span>
            <span v-if="activePage.updatedAt">{{ activePage.updatedAt }}</span>
            <span v-if="activePage.path" class="muted">{{ activePage.path }}</span>
          </div>
        </div>

        <div class="board-blocks">
          <article
            v-for="(block, index) in activePage.blocks"
            :id="`board-block-${block.id}`"
            :key="block.id"
            class="board-block-card"
            data-testid="board-block"
            :data-block-id="block.id"
            :data-block-index="index"
          >
            <div class="board-block-index mono">{{ String(index + 1).padStart(2, '0') }}</div>
            <div class="board-block-body">
              <p class="board-block-text">
                <template v-for="(part, partIndex) in blockParts(block)" :key="partIndex">
                  <button
                    v-if="'ref' in part"
                    type="button"
                    class="board-ref"
                    :class="{ missing: !referenceExists(part.ref.pageId, part.ref.blockId) }"
                    :title="referenceExists(part.ref.pageId, part.ref.blockId) ? '跳到引用块' : '引用目标不存在'"
                    @click="jumpToRef(part.ref.pageId, part.ref.blockId)"
                  >{{ part.ref.pageId }}#{{ part.ref.blockId }}</button>
                  <span v-else>{{ part.text }}</span>
                </template>
              </p>
              <div v-if="blockWarnings(block.id).length" class="board-block-warnings">
                <span v-for="warning in blockWarnings(block.id)" :key="warning.message || warning.blockId">
                  {{ warning.message || '引用的块不存在' }}
                </span>
              </div>
            </div>
          </article>
        </div>

        <div v-if="warnings.length" class="board-warnings" data-testid="board-warnings">
          <div class="board-warnings-title">跨页引用提示</div>
          <div v-for="(warning, index) in warnings" :key="index" class="board-warning">
            {{ warning.message || `${warning.kind}${warning.pageId ? ` · ${warning.pageId}` : ''}${warning.blockId ? `#${warning.blockId}` : ''}` }}
          </div>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped>
.board-skeleton { display: grid; gap: var(--space-2); }
.board-page-strip { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-4); border-bottom: 1px solid var(--hair); margin-bottom: var(--space-4); }
.board-source { font-size: 9px; color: var(--muted); }
.board-page-content { max-width: var(--board-measure, 760px); }
.board-page-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); margin-bottom: var(--space-3); }
.board-page-title { font-family: var(--serif); font-size: 30px; font-weight: 500; line-height: 1.15; margin-top: var(--space-1); }
.board-page-meta { display: flex; flex-direction: column; align-items: flex-end; gap: 2px; font-size: 9px; color: var(--muted); }
.board-blocks { display: grid; gap: var(--space-2); }
.board-block-card { display: grid; grid-template-columns: 36px minmax(0, 1fr); gap: var(--space-2); padding: var(--space-2-5) var(--space-3); border: 1px solid var(--hair); border-radius: 8px; background: var(--sheet); }
.board-block-index { font-size: 9px; color: var(--copper); padding-top: 2px; }
.board-block-text { font-size: 13px; line-height: 1.75; white-space: pre-wrap; overflow-wrap: anywhere; }
.board-ref { border: 0; padding: 0 2px; background: var(--copper-soft); color: var(--copper); font-family: var(--mono); font-size: 11px; border-radius: 3px; }
.board-ref.missing { background: var(--red-soft); color: var(--red); text-decoration: line-through; }
.board-block-warnings { margin-top: var(--space-1); font-size: 10.5px; color: var(--amber); line-height: 1.5; }
.board-warnings { margin-top: var(--space-4); padding: var(--space-2-5) var(--space-3); border: 1px solid var(--amber); border-radius: 8px; background: var(--sheet-2); }
.board-warnings-title { font-family: var(--mono); font-size: 9px; color: var(--amber); letter-spacing: .06em; margin-bottom: var(--space-1); }
.board-warning { font-size: 11px; line-height: 1.6; color: var(--ink-2); }
</style>
