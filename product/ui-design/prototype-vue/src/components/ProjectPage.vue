<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Project, Route } from '../types'
import Icon from './Icon.vue'
import Button from './ui/Button.vue'
import Field from './ui/Field.vue'
import IconButton from './ui/IconButton.vue'
import ListRow from './ui/ListRow.vue'
import PageHeader from './ui/PageHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'

const props = defineProps<{
  route: Route
  projects: Project[]
  onNavigate: (path: string) => void
}>()

const projectId = computed(() => {
  if (props.route.name === 'project') return props.route.projectId
  if (props.route.name === 'project-settings') return props.route.projectId
  return props.projects[0]?.id || ''
})
const project = computed(() => props.projects.find((p) => p.id === projectId.value) || props.projects[0])
const isSettings = computed(() => props.route.name === 'project-settings')
const expandedId = ref(project.value?.requirements[0]?.id || '')
watch(projectId, () => {
  expandedId.value = project.value?.requirements[0]?.id || ''
})

function toggleRequirement(id: string) {
  expandedId.value = expandedId.value === id ? '' : id
}

function requirementStatusLabel(status: string) {
  return status === 'done' ? '已完成' : status === 'closed' ? '已归档' : '进行中'
}

function taskLabel(status: string) {
  return status === 'done' ? '已完成' : status === 'in_progress' ? '进行中' : status === 'blocked' ? '阻塞' : '待开始'
}
</script>

<template>
  <section>
    <PageHeader title="项目">
      <template #actions><Button>＋ 创建项目</Button></template>
    </PageHeader>

    <SplitLayout variant="directory" class="project-page">
      <template #index>
        <div class="project-list">
          <button
            v-for="p in props.projects"
            :key="p.id"
            type="button"
            class="project-item"
            :class="{ active: p.id === projectId }"
            @click="props.onNavigate(`#/projects/${p.id}`)"
          >{{ p.name }}</button>
        </div>
      </template>

      <div v-if="project" class="project-pane">
        <template v-if="isSettings">
          <div class="detail-bar project-detail-bar">
            <IconButton label="返回项目" :on-click="() => props.onNavigate(`#/projects/${project.id}`)">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="kicker">项目设置</span>
          </div>
          <h2 class="project-title">{{ project.name }}</h2>
          <p class="project-sub">设置只影响这个项目；归档后从列表隐藏。</p>
          <div class="form-grid project-form-grid">
            <Field label="项目名"><input class="input" :value="project.name" /></Field>
            <Field label="描述"><input class="input" :value="project.description || ''" /></Field>
          </div>
          <div class="brief-actions">
            <Button>取消</Button><Button variant="solid">保存</Button>
          </div>
        </template>

        <template v-else>
          <div class="project-head">
            <div>
              <h2 class="project-title">{{ project.name }}</h2>
            </div>
            <Button size="sm" :on-click="() => props.onNavigate(`#/projects/${project.id}/settings`)">
              项目设置
            </Button>
          </div>

          <div class="requirement-list">
            <article
              v-for="req in project.requirements"
              :key="req.id"
              class="requirement-item"
              :class="{ expanded: expandedId === req.id }"
            >
              <button type="button" class="requirement-summary" @click="toggleRequirement(req.id)">
                <span class="requirement-title">{{ req.title }}</span>
                <span class="requirement-meta">
                  <span class="requirement-status" :class="{ done: req.status === 'done' }">{{ requirementStatusLabel(req.status) }}</span>
                  <span class="requirement-count">{{ req.tasks.length }} 个任务</span>
                  <Icon name="chevron-right" :size="14" class="requirement-chevron" />
                </span>
              </button>
              <div v-if="expandedId === req.id" class="requirement-detail">
                <div class="doc-section"><div class="doc-label">目标</div><div class="doc-text">{{ req.goal }}</div></div>
                <div class="doc-section"><div class="doc-label">验收标准</div><div class="doc-text">{{ req.criteria }}</div></div>
                <div class="doc-section"><div class="doc-label">硬约束</div><div class="doc-text">{{ req.constraints }}</div></div>
                <div class="doc-section">
                  <div class="doc-label">任务（只读）</div>
                  <ListRow v-for="task in req.tasks" :key="task.id" variant="setting">
                    <span class="task-title">{{ task.title }}</span>
                    <template #trailing>
                      <span class="task-owner">{{ task.owner }}</span>
                      <span class="task-status" :class="task.status">{{ taskLabel(task.status) }}</span>
                      <span class="task-time">{{ task.at }}</span>
                    </template>
                  </ListRow>
                </div>
              </div>
            </article>
          </div>
          <div v-if="!project.requirements.length" class="doc-section"><div class="doc-text muted">还没有需求。</div></div>
        </template>
      </div>
    </SplitLayout>
  </section>
</template>
