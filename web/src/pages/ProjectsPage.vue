<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { projectStatusLabel } from '../lib/status'
import { useProjectsStore } from '../stores/projects'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import Tag from '../components/ui/Tag.vue'

const router = useRouter()
const store = useProjectsStore()

const projects = computed(() => store.projects)

function requirementCount(projectId: string): number | undefined {
  return store.details[projectId]?.requirements.length
}

function openProject(projectId: string): void {
  void router.push({ name: 'project', params: { id: projectId } })
}

async function load(): Promise<void> {
  await store.loadProjects()
  if (store.projects.length) await store.prefetchDetails()
}

onMounted(load)
</script>

<template>
  <section class="projects-page" data-testid="projects-page">
    <PageHeader title="项目" sub="leader 交付的需求与任务；当前版本只读。">
      <template #actions>
        <Button size="sm" :on-click="() => load()">刷新</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="store.error"
      :message="store.error"
      hint="项目接口依赖 hub 的 M4 read API；请确认 hub 已升级。"
      :on-retry="load"
    />

    <div v-if="store.loading && !projects.length" class="project-list-skeleton" aria-hidden="true">
      <div v-for="index in 3" :key="index" class="skeleton-row tall"></div>
    </div>

    <EmptyState
      v-else-if="!projects.length && !store.error"
      title="还没有项目"
      description="leader 通过 requirement_create 建好项目后，会在这里出现需求树与任务列表。"
    >
      <Button size="sm" :on-click="() => router.push({ name: 'leaders' })">回到 Leader 直聊</Button>
    </EmptyState>

    <div v-else class="project-card-list">
      <button
        v-for="project in projects"
        :key="project.id"
        type="button"
        class="project-card"
        data-testid="project-row"
        :data-project-id="project.id"
        @click="openProject(project.id)"
      >
        <span class="project-card-main">
          <span class="project-card-name">{{ project.name }}</span>
          <span class="project-card-desc">{{ project.description || '暂无描述' }}</span>
        </span>
        <span class="project-card-meta">
          <Tag :alert="project.status === 'archived'">{{ projectStatusLabel(project.status) }}</Tag>
          <span v-if="requirementCount(project.id) !== undefined" class="mono">
            {{ requirementCount(project.id) }} 个需求
          </span>
          <span v-if="project.updatedAt" class="mono project-card-time">{{ project.updatedAt }}</span>
        </span>
      </button>
    </div>
  </section>
</template>

<style scoped>
.project-list-skeleton { display: grid; gap: var(--space-2); }
.skeleton-row.tall { height: 64px; }
.project-card-list { display: grid; gap: var(--space-2); max-width: 920px; }
.project-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
  width: 100%;
  text-align: left;
  padding: var(--space-3) var(--space-3-5);
  border: 1px solid var(--hair);
  border-radius: 10px;
  background: var(--sheet);
  color: var(--ink);
}
.project-card:hover { border-color: var(--hair-strong); background: var(--sheet-2); }
.project-card-main { display: grid; gap: var(--space-0-75); min-width: 0; }
.project-card-name { font-family: var(--serif); font-size: 18px; font-weight: 500; }
.project-card-desc { font-size: 11.5px; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.project-card-meta { display: flex; align-items: center; gap: var(--space-2-5); font-size: 10px; color: var(--muted); flex: 0 0 auto; }
.project-card-time { font-size: 9px; }
</style>
