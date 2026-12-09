<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { getKnowledgeFile, getKnowledgeTree } from '../api/knowledge'
import { errorMessage } from '../api/client'
import type { KnowledgeFile } from '../api/types'
import { formatBytes } from '../lib/status'
import { useProjectsStore } from '../stores/projects'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import Icon from '../components/ui/Icon.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SplitLayout from '../components/ui/SplitLayout.vue'

const route = useRoute()
const router = useRouter()
const projects = useProjectsStore()

const projectId = computed(() => String(route.params.id ?? ''))
const project = computed(
  () => projects.details[projectId.value]?.project ?? projects.projects.find((item) => item.id === projectId.value),
)

const files = ref<KnowledgeFile[]>([])
const loading = ref(false)
const error = ref('')
const filter = ref('')
const content = ref('')
const contentLoading = ref(false)
const contentError = ref('')
const contentBytes = ref(0)

interface TreeGroup {
  dir: string
  files: KnowledgeFile[]
}

const filteredFiles = computed(() => {
  const query = filter.value.trim().toLowerCase()
  if (!query) return files.value
  return files.value.filter((file) => file.path.toLowerCase().includes(query))
})

const groups = computed<TreeGroup[]>(() => {
  const map = new Map<string, KnowledgeFile[]>()
  for (const file of filteredFiles.value) {
    const segments = file.path.split('/')
    const dir = segments.length > 1 ? segments.slice(0, -1).join('/') : '（根目录）'
    const list = map.get(dir) ?? []
    list.push(file)
    map.set(dir, list)
  }
  return [...map.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([dir, list]) => ({ dir, files: list.sort((a, b) => a.path.localeCompare(b.path)) }))
})

function fileBaseName(path: string): string {
  const segments = path.split('/')
  return segments[segments.length - 1] ?? path
}

const queryPath = computed(() => {
  const value = route.query.path
  return typeof value === 'string' ? value : ''
})
const selectedPath = computed(() => queryPath.value)

function selectFile(path: string): void {
  void router.replace({ query: { ...route.query, path } })
}

async function loadTree(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    const tree = await getKnowledgeTree(projectId.value)
    files.value = tree.files
  } catch (cause) {
    error.value = errorMessage(cause)
    files.value = []
  } finally {
    loading.value = false
  }
}

async function loadFile(path: string): Promise<void> {
  if (!path) {
    content.value = ''
    return
  }
  contentLoading.value = true
  contentError.value = ''
  try {
    const file = await getKnowledgeFile(projectId.value, path)
    content.value = file.content
    contentBytes.value = file.bytes
  } catch (cause) {
    contentError.value = errorMessage(cause)
    content.value = ''
  } finally {
    contentLoading.value = false
  }
}

onMounted(async () => {
  await Promise.all([projects.loadProject(projectId.value), loadTree()])
  if (selectedPath.value) await loadFile(selectedPath.value)
})

watch(selectedPath, async (path, previous) => {
  if (path === previous) return
  await loadFile(path)
})

watch(projectId, async () => {
  await loadTree()
  if (selectedPath.value) await loadFile(selectedPath.value)
})
</script>

<template>
  <section class="knowledge-page" data-testid="knowledge-page" :data-project-id="projectId">
    <PageHeader
      :title="`${project?.name || '项目'} · 知识库`"
      sub="项目文档与决策记录；只读渲染（M4）。"
    >
      <template #actions>
        <Button size="sm" :on-click="() => router.push({ name: 'project', params: { id: projectId } })">
          返回项目
        </Button>
      </template>
    </PageHeader>

    <ErrorBanner v-if="error" :message="error" hint="请确认 GET /projects/{id}/knowledge/tree 可用。" :on-retry="loadTree" />

    <SplitLayout variant="directory">
      <template #index>
        <div class="knowledge-index">
          <div class="index-head"><span>文件</span><span>{{ String(filteredFiles.length).padStart(2, '0') }}</span></div>
          <input
            v-model="filter"
            class="input knowledge-search"
            type="search"
            data-testid="knowledge-search"
            placeholder="按路径过滤，例如 auth"
            aria-label="过滤知识库文件"
          />
          <div v-if="loading && !files.length" class="setup-skeleton" aria-hidden="true">
            <div class="skeleton-line"></div>
            <div class="skeleton-line short"></div>
            <div class="skeleton-line"></div>
          </div>
          <EmptyState
            v-else-if="!filteredFiles.length"
            title="还没有知识文件"
            description="leader 用 kb_write 写下的决策记录会出现在这里。"
          />
          <div v-for="group in groups" :key="group.dir" class="knowledge-group">
            <div class="knowledge-group-dir mono">{{ group.dir }}</div>
            <button
              v-for="file in group.files"
              :key="file.path"
              type="button"
              class="knowledge-file-link"
              :class="{ active: file.path === selectedPath }"
              data-testid="knowledge-file-link"
              :data-file-path="file.path"
              @click="selectFile(file.path)"
            >
              <Icon name="file" :size="13" />
              <span class="knowledge-file-name">{{ fileBaseName(file.path) }}</span>
              <span class="knowledge-file-size mono">{{ formatBytes(file.bytes) }}</span>
            </button>
          </div>
        </div>
      </template>

      <div class="knowledge-pane">
        <ErrorBanner v-if="contentError" :message="contentError" :on-retry="() => loadFile(selectedPath)" />

        <div v-if="contentLoading" class="setup-skeleton" aria-hidden="true">
          <div class="skeleton-line"></div>
          <div class="skeleton-line"></div>
          <div class="skeleton-line short"></div>
        </div>

        <div v-else-if="selectedPath" class="knowledge-file-view" data-testid="knowledge-file-view">
          <div class="knowledge-file-head">
            <span class="mono">{{ selectedPath }}</span>
            <span class="mono muted">{{ formatBytes(contentBytes) }}</span>
          </div>
          <pre class="knowledge-content">{{ content || '（空文件）' }}</pre>
        </div>

        <EmptyState
          v-else
          title="选择一个知识文件"
          description="左侧按目录列出项目知识库文件；点击后在这里阅读。"
        />
      </div>
    </SplitLayout>
  </section>
</template>

<style scoped>
.knowledge-index { display: grid; gap: var(--space-2); align-content: start; }
.knowledge-search { font-size: 11.5px; }
.knowledge-group { display: grid; gap: var(--space-0-5); }
.knowledge-group-dir { font-size: 8.5px; letter-spacing: .06em; color: var(--muted); padding: var(--space-1-5) 0 var(--space-1); border-bottom: 1px solid var(--hair); }
.knowledge-file-link {
  display: flex;
  align-items: center;
  gap: var(--space-1-75);
  width: 100%;
  border: 0;
  background: none;
  color: var(--ink-2);
  padding: var(--space-1-5) var(--space-2);
  border-radius: 5px;
  text-align: left;
  font-size: 12px;
}
.knowledge-file-link:hover { background: var(--sheet-2); color: var(--ink); }
.knowledge-file-link.active { background: var(--sheet-2); color: var(--ink); font-weight: 500; }
.knowledge-file-name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.knowledge-file-size { margin-left: auto; font-size: 8.5px; color: var(--muted); }
.knowledge-pane { min-width: 0; }
.knowledge-file-head { display: flex; justify-content: space-between; gap: var(--space-3); padding-bottom: var(--space-2); border-bottom: 1px solid var(--hair); font-size: 10px; }
.knowledge-content {
  margin: var(--space-3) 0 0;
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
