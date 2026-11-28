<script setup lang="ts">
import { computed } from 'vue'
import type { Project, Route } from '../types'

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
const requirement = computed(() => project.value?.requirements[0])

function taskLabel(status: string) {
  return status === 'done' ? '已完成' : status === 'in_progress' ? '进行中' : status === 'blocked' ? '阻塞' : '待开始'
}
</script>

<template>
  <section>
    <div class="page-head">
      <div>
        <h1 class="page-title">项目</h1>
        <p class="page-sub">项目、需求、任务只读；白板在需求里。</p>
      </div>
      <div class="page-actions"><button class="btn">＋ 创建项目</button></div>
    </div>

    <div class="project-page">
      <aside class="project-list">
        <button
          v-for="p in props.projects"
          :key="p.id"
          class="project-item"
          :class="{ active: p.id === projectId }"
          @click="props.onNavigate(`#/projects/${p.id}`)"
        >{{ p.name }}</button>
      </aside>

      <div v-if="project" class="project-pane">
        <template v-if="isSettings">
          <div class="detail-bar" style="margin-bottom: 16px">
            <button class="icon-btn" title="返回项目" @click="props.onNavigate(`#/projects/${project.id}`)">←</button>
            <span class="kicker">项目设置</span>
          </div>
          <h2 class="project-title">{{ project.name }}</h2>
          <p class="project-sub">设置只影响这个项目；归档后从列表隐藏。</p>
          <div class="form-grid" style="margin-top:20px">
            <label class="field"><span class="field-label">项目名</span><input class="input" :value="project.name" /></label>
            <label class="field"><span class="field-label">描述</span><input class="input" :value="project.description || ''" /></label>
          </div>
          <div class="brief-actions"><button class="btn">取消</button><button class="btn btn-solid">保存</button></div>
        </template>

        <template v-else>
          <div class="detail-bar project-back-row">
            <button class="icon-btn" title="返回项目列表" @click="props.onNavigate('#/projects')">←</button>
          </div>
          <div class="project-head">
            <div>
              <h2 class="project-title">{{ project.name }}</h2>
              <p class="project-sub">{{ project.description }}</p>
            </div>
            <button class="btn btn-sm" @click="props.onNavigate(`#/projects/${project.id}/settings`)">项目设置</button>
          </div>

          <template v-if="requirement">
            <div class="doc-section"><div class="doc-label">需求</div><div class="doc-text">{{ requirement.title }}</div></div>
            <div class="doc-section"><div class="doc-label">目标</div><div class="doc-text">{{ requirement.goal }}</div></div>
            <div class="doc-section"><div class="doc-label">验收标准</div><div class="doc-text">{{ requirement.criteria }}</div></div>
            <div class="doc-section"><div class="doc-label">硬约束</div><div class="doc-text">{{ requirement.constraints }}</div></div>
            <div class="doc-section">
              <div class="doc-label">任务（只读）</div>
              <div v-for="task in requirement.tasks" :key="task.id" class="task-row">
                <span>{{ task.title }}</span>
                <span class="task-owner">{{ task.owner }}</span>
                <span class="task-status" :class="task.status">{{ taskLabel(task.status) }}</span>
                <span class="task-time">{{ task.at }}</span>
              </div>
            </div>
          </template>
          <div v-else class="doc-section"><div class="doc-text muted">还没有需求。</div></div>
        </template>
      </div>
    </div>
  </section>
</template>
