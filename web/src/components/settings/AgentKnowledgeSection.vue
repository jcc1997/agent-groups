<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ApiError } from '../../api/client'
import {
  getAgentKnowledgeFile,
  getAgentKnowledgeTree,
  searchAgentKnowledge,
} from '../../api/knowledge'
import type { Agent, AgentKnowledgeHit, KnowledgeFile } from '../../api/types'
import { formatBytes } from '../../lib/status'
import { useAgentsStore } from '../../stores/agents'
import { useCoSStore } from '../../stores/cos'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import KnowledgeTree from '../project/KnowledgeTree.vue'

/**
 * Settings → Agent 私有知识 (read-only).
 *
 * Boss picks any Agent (CoS / Leader / Niuma), browses its private knowledge
 * root (`knowledge/agents/<id>/`) through the shared KnowledgeTree, reads a
 * document with MarkdownView, and searches file contents through the Hub
 * search API. Nothing here writes or deletes.
 */
interface AgentOption {
  id: string
  name: string
  role: string
  label: string
}

const agents = useAgentsStore()
const cos = useCoSStore()

const selectedAgentId = ref('')
const treeFiles = ref<KnowledgeFile[]>([])
const treeLoading = ref(false)
const treeError = ref('')
const selectedPath = ref('')
const fileContent = ref('')
const fileBytes = ref(0)
const fileLoading = ref(false)
const fileError = ref('')
const searchQuery = ref('')
const searchedQuery = ref('')
const searchHits = ref<AgentKnowledgeHit[]>([])
const searchLoading = ref(false)
const searchError = ref('')
const searchSettled = ref(false)

let treeGeneration = 0
let fileGeneration = 0
let searchGeneration = 0

function roleLabel(role: string): string {
  const value = (role ?? '').toLowerCase()
  if (value === 'cos') return 'CoS'
  if (value === 'leader') return 'Leader'
  if (value === 'niuma') return 'Niuma'
  return role || 'Agent'
}

function roleRank(role: string): number {
  const value = (role ?? '').toLowerCase()
  if (value === 'cos') return 0
  if (value === 'leader') return 1
  if (value === 'niuma') return 2
  return 3
}

function optionFor(agent: Pick<Agent, 'id' | 'name' | 'role'>): AgentOption {
  const name = (agent.name || agent.id || '').trim() || agent.id
  return { id: agent.id, name, role: agent.role, label: `${name} · ${roleLabel(agent.role)}` }
}

const agentOptions = computed<AgentOption[]>(() => {
  const list: AgentOption[] = []
  const seen = new Set<string>()
  const add = (agent: Pick<Agent, 'id' | 'name' | 'role'> | null | undefined): void => {
    if (!agent?.id || seen.has(agent.id)) return
    seen.add(agent.id)
    list.push(optionFor(agent))
  }
  const cosAgent = cos.agent
  if (cosAgent?.id) add({ id: cosAgent.id, name: cosAgent.name, role: 'cos' })
  const rest = [...agents.agents].sort((a, b) => {
    const diff = roleRank(a.role) - roleRank(b.role)
    if (diff !== 0) return diff
    return (a.name || a.id).localeCompare(b.name || b.id, 'zh-CN')
  })
  for (const agent of rest) add(agent)
  return list
})

const selectedAgent = computed(
  () => agentOptions.value.find((option) => option.id === selectedAgentId.value) ?? null,
)
const titleText = computed(() =>
  selectedAgent.value ? `${selectedAgent.value.name} · 私有知识` : '私有知识',
)

function knowledgeErrorMessage(error: unknown, kind: 'tree' | 'file' | 'search'): string {
  if (error instanceof ApiError) {
    if (error.code === 'UNAUTHORIZED' || error.code === 'TOKEN_REVOKED' || error.status === 401) {
      return '访问已失效，请使用新的访问链接。'
    }
    if (error.code === 'FORBIDDEN' || error.status === 403) {
      return '没有权限查看该 Agent 的私有知识。'
    }
    if (error.code === 'NOT_FOUND' || error.status === 404) {
      return kind === 'file' ? '文档不存在或已被删除。' : '该 Agent 不存在。'
    }
    return error.message || '请求失败，请重试。'
  }
  return error instanceof Error ? error.message : '请求失败，请重试。'
}

async function loadTree(): Promise<void> {
  const agentId = selectedAgentId.value
  if (!agentId) {
    treeFiles.value = []
    treeError.value = ''
    return
  }
  const generation = ++treeGeneration
  treeLoading.value = true
  treeError.value = ''
  try {
    const tree = await getAgentKnowledgeTree(agentId)
    if (generation !== treeGeneration) return
    treeFiles.value = tree.files
  } catch (cause) {
    if (generation !== treeGeneration) return
    treeFiles.value = []
    treeError.value = knowledgeErrorMessage(cause, 'tree')
  } finally {
    if (generation === treeGeneration) treeLoading.value = false
  }
}

async function openFile(path: string): Promise<void> {
  const agentId = selectedAgentId.value
  if (!agentId || !path) return
  selectedPath.value = path
  const generation = ++fileGeneration
  fileLoading.value = true
  fileError.value = ''
  try {
    const doc = await getAgentKnowledgeFile(agentId, path)
    if (generation !== fileGeneration) return
    fileContent.value = doc.content
    fileBytes.value = doc.bytes
  } catch (cause) {
    if (generation !== fileGeneration) return
    fileContent.value = ''
    fileBytes.value = 0
    fileError.value = knowledgeErrorMessage(cause, 'file')
  } finally {
    if (generation === fileGeneration) fileLoading.value = false
  }
}

function resetSearchState(): void {
  searchGeneration += 1
  searchQuery.value = ''
  searchedQuery.value = ''
  searchHits.value = []
  searchLoading.value = false
  searchError.value = ''
  searchSettled.value = false
}

async function runSearch(): Promise<void> {
  const agentId = selectedAgentId.value
  const query = searchQuery.value.trim()
  if (!agentId) return
  if (!query) {
    resetSearchState()
    return
  }
  const generation = ++searchGeneration
  searchLoading.value = true
  searchError.value = ''
  try {
    const result = await searchAgentKnowledge(agentId, query, 20)
    if (generation !== searchGeneration) return
    searchHits.value = result.hits
    searchedQuery.value = result.query || query
    searchSettled.value = true
  } catch (cause) {
    if (generation !== searchGeneration) return
    searchHits.value = []
    searchedQuery.value = query
    searchSettled.value = false
    searchError.value = knowledgeErrorMessage(cause, 'search')
  } finally {
    if (generation === searchGeneration) searchLoading.value = false
  }
}

watch(selectedAgentId, (agentId) => {
  selectedPath.value = ''
  fileContent.value = ''
  fileBytes.value = 0
  fileError.value = ''
  fileGeneration += 1
  resetSearchState()
  if (!agentId) {
    treeFiles.value = []
    treeError.value = ''
    return
  }
  void loadTree()
})

watch(
  agentOptions,
  (options) => {
    if (!options.length) return
    if (selectedAgentId.value && options.some((option) => option.id === selectedAgentId.value)) return
    const cosOption = options.find((option) => option.role.toLowerCase() === 'cos')
    selectedAgentId.value = (cosOption ?? options[0])!.id
  },
  { immediate: true },
)

onMounted(() => {
  if (!agents.loaded && !agents.loading) void agents.load()
})
</script>

<template>
  <div class="ui-card ui-card-padded agent-knowledge" data-testid="agent-knowledge-section">
    <div class="agent-knowledge-head">
      <div class="agent-knowledge-heading">
        <div class="agent-knowledge-kicker">Agent 私有知识 · 只读</div>
        <h3 class="agent-knowledge-title" data-testid="agent-knowledge-title">{{ titleText }}</h3>
      </div>
      <label class="agent-knowledge-picker">
        <span class="agent-knowledge-picker-label">Agent</span>
        <SelectInput
          :model-value="selectedAgentId"
          class="agent-knowledge-select"
          data-testid="agent-knowledge-agent-select"
          aria-label="选择 Agent"
          :disabled="!agentOptions.length"
          @update:model-value="(value) => (selectedAgentId = String(value))"
        >
          <option v-if="!agentOptions.length" value="">暂无 Agent</option>
          <option v-for="option in agentOptions" :key="option.id" :value="option.id">
            {{ option.label }}
          </option>
        </SelectInput>
      </label>
    </div>

    <div class="agent-knowledge-search-row">
      <div class="agent-knowledge-search-box">
        <Icon name="search" :size="13" class="agent-knowledge-search-icon" />
        <TextInput
          v-model="searchQuery"
          size="sm"
          type="search"
          class="agent-knowledge-search-input"
          data-testid="agent-knowledge-search"
          placeholder="搜索该 Agent 的私有知识"
          aria-label="搜索私有知识"
          autocomplete="off"
          @keydown.enter.prevent="runSearch"
        />
      </div>
      <Button
        size="sm"
        data-testid="agent-knowledge-search-submit"
        :loading="searchLoading"
        :disabled="!selectedAgentId || !searchQuery.trim()"
        :on-click="runSearch"
      >搜索</Button>
    </div>

    <ErrorBanner
      v-if="searchError"
      message="私有知识搜索失败。"
      :hint="searchError"
      test-id="agent-knowledge-search-error"
    />

    <div
      v-if="searchSettled && !searchError"
      class="agent-knowledge-hits"
      data-testid="agent-knowledge-search-results"
    >
      <div class="agent-knowledge-hits-head">
        <span class="agent-knowledge-hits-title">「{{ searchedQuery }}」的搜索结果</span>
        <span class="agent-knowledge-hits-count" data-testid="agent-knowledge-search-count">{{ searchHits.length }} 篇</span>
      </div>
      <EmptyState
        v-if="!searchHits.length"
        title="没有匹配的文档"
        description="换个关键词再试一次。"
        data-testid="agent-knowledge-search-empty"
      />
      <ul v-else class="agent-knowledge-hit-list">
        <li v-for="hit in searchHits" :key="`${hit.path}:${hit.line ?? ''}`">
          <button
            type="button"
            class="agent-knowledge-hit"
            data-testid="agent-knowledge-search-hit"
            @click="openFile(hit.path)"
          >
            <span class="agent-knowledge-hit-path">
              {{ hit.path }}<template v-if="hit.line"> · 第 {{ hit.line }} 行</template>
            </span>
            <span v-if="hit.snippet" class="agent-knowledge-hit-snippet">{{ hit.snippet }}</span>
          </button>
        </li>
      </ul>
    </div>

    <div class="agent-knowledge-body" data-testid="agent-knowledge-body">
      <aside class="agent-knowledge-tree" aria-label="私有知识文件">
        <KnowledgeTree
          :files="treeFiles"
          :selected-path="selectedPath"
          :loading="treeLoading"
          :error="treeError"
          :on-select="openFile"
          :on-retry="loadTree"
          empty-title="该 Agent 还没有私有知识"
          empty-description="Agent 写入自己的知识空间后，文档会出现在这里。"
        />
      </aside>
      <section class="agent-knowledge-reader" aria-label="私有知识文档">
        <EmptyState
          v-if="!selectedPath"
          title="选择一篇私有知识文档"
          description="展开左侧文件树，或用上方搜索找到文档。"
          data-testid="agent-knowledge-reader-empty"
        />
        <div v-else-if="fileLoading" class="agent-knowledge-file-loading" data-testid="agent-knowledge-file-loading">
          加载中…
        </div>
        <ErrorBanner
          v-else-if="fileError"
          message="文档读取失败。"
          :hint="fileError"
          :on-retry="() => openFile(selectedPath)"
          test-id="agent-knowledge-file-error"
        />
        <template v-else>
          <div class="agent-knowledge-file-head">
            <span class="agent-knowledge-file-path" data-testid="agent-knowledge-file-path">{{ selectedPath }}</span>
            <span class="agent-knowledge-file-meta" data-testid="agent-knowledge-file-meta">
              {{ formatBytes(fileBytes) }} · 只读
            </span>
          </div>
          <EmptyState
            v-if="!fileContent.trim()"
            title="空文档"
            description="这篇私有知识文档暂时没有内容。"
            data-testid="agent-knowledge-file-empty"
          />
          <MarkdownView
            v-else
            class="agent-knowledge-markdown"
            data-testid="agent-knowledge-file-content"
            :source="fileContent"
          />
        </template>
      </section>
    </div>
  </div>
</template>

<style scoped>
.agent-knowledge {
  display: grid;
  gap: var(--space-3);
}
.agent-knowledge-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
}
.agent-knowledge-kicker {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
  letter-spacing: 0;
}
.agent-knowledge-title {
  margin: var(--space-1) 0 0;
  font-family: var(--serif);
  font-size: var(--font-size-18);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  line-height: var(--line-height-1-3);
  overflow-wrap: anywhere;
}
.agent-knowledge-picker {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}
.agent-knowledge-picker-label {
  font-size: var(--font-size-sm);
  color: var(--muted);
}
.agent-knowledge-select {
  min-width: 200px;
  max-width: 100%;
}
.agent-knowledge-search-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}
.agent-knowledge-search-box {
  position: relative;
  flex: 1 1 auto;
  min-width: 0;
}
.agent-knowledge-search-icon {
  position: absolute;
  top: 50%;
  left: var(--space-2);
  transform: translateY(-50%);
  color: var(--muted);
  pointer-events: none;
}
.agent-knowledge-search-input {
  width: 100%;
  padding-left: var(--space-7);
}
.agent-knowledge-hits {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2);
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
}
.agent-knowledge-hits-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
}
.agent-knowledge-hits-title {
  font-size: var(--font-size-sm);
  color: var(--muted);
  overflow-wrap: anywhere;
}
.agent-knowledge-hits-count {
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  color: var(--muted);
  white-space: nowrap;
}
.agent-knowledge-hit-list {
  display: grid;
  gap: var(--space-1);
  margin: 0;
  padding: 0;
  list-style: none;
}
.agent-knowledge-hit {
  display: grid;
  gap: var(--space-0-5);
  width: 100%;
  padding: var(--space-1-5) var(--space-2);
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: var(--sheet);
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.agent-knowledge-hit:hover,
.agent-knowledge-hit:focus-visible {
  border-color: var(--hair-strong);
  outline: none;
}
.agent-knowledge-hit-path {
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--ink);
  overflow-wrap: anywhere;
}
.agent-knowledge-hit-snippet {
  font-size: var(--font-size-sm);
  color: var(--muted);
  line-height: var(--line-height-base);
  overflow-wrap: anywhere;
}
.agent-knowledge-body {
  display: grid;
  grid-template-columns: minmax(180px, 240px) minmax(0, 1fr);
  gap: var(--space-3);
  align-items: start;
  min-height: 220px;
}
.agent-knowledge-tree {
  min-width: 0;
}
.agent-knowledge-reader {
  min-width: 0;
  padding-left: var(--space-3);
  border-left: 1px solid var(--hair);
}
.agent-knowledge-file-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-2);
}
.agent-knowledge-file-path {
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--ink);
  overflow-wrap: anywhere;
}
.agent-knowledge-file-meta {
  font-size: var(--font-size-xs);
  color: var(--muted);
  white-space: nowrap;
}
.agent-knowledge-file-loading {
  padding: var(--space-3) 0;
  color: var(--muted);
  font-size: var(--font-size-md);
}
.agent-knowledge-markdown {
  font-size: var(--font-size-lg);
  line-height: var(--line-height-1-8);
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
@media (max-width: 720px) {
  .agent-knowledge-body {
    grid-template-columns: minmax(0, 1fr);
  }
  .agent-knowledge-reader {
    padding-left: 0;
    padding-top: var(--space-3);
    border-left: 0;
    border-top: 1px solid var(--hair);
  }
}
</style>
