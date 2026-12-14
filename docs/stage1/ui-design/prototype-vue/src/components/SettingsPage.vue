<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import type { Leader, Route } from '../types'
import type { NotificationPermissionState } from '../lib/browserNotifications'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import Icon from './Icon.vue'
import ListRow from './ui/ListRow.vue'
import PageHeader from './ui/PageHeader.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'
import Tag from './ui/Tag.vue'
import { routePath } from '../router'
import SkillEditorDialog from './skills/SkillEditorDialog.vue'
import { addSkill, deleteSkill, skillRepo, skillUsageCount, updateSkill, type SkillEntry } from '../lib/skills'
import '../styles/settings.css'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  notificationPermission: NotificationPermissionState
  onRequestNotifications: () => void
  onSimulateMessage: () => void
  onNavigate: (path: string) => void
}>()

const sections = [
  { id: 'access', anchor: 'set-access', num: '01', label: '访问' },
  { id: 'runtime', anchor: 'set-runtime', num: '02', label: '运行时' },
  { id: 'agents', anchor: 'set-agents', num: '03', label: 'Agents' },
  { id: 'prompts', anchor: 'set-prompts', num: '04', label: '提示词' },
  { id: 'skills', anchor: 'set-skills', num: '05', label: 'Skills 仓库' },
  { id: 'appearance', anchor: 'set-appearance', num: '06', label: '外观' },
  { id: 'notifications', anchor: 'set-notifications', num: '07', label: '通知' },
  { id: 'prototype', anchor: 'set-proto', num: '08', label: '原型' },
  { id: 'data', anchor: 'set-data', num: '09', label: '数据' },
  { id: 'about', anchor: 'set-about', num: '10', label: '关于' },
] as const

type SectionId = (typeof sections)[number]['id']

const runtimes = [
  { name: 'DSH', note: '版本 0.2.2', label: '可用', ready: true },
  { name: 'Codex', note: '版本 0.4.1', label: '可用', ready: true },
  { name: 'Claude Code', note: '未检测到', label: '未安装', ready: false },
  { name: 'Pi', note: '版本不在支持范围', label: '版本不支持', ready: false },
]

const niuma: { name: string; runtime: string; role: string; status: Leader['status']; path: string }[] = [
  { name: '阿岚', runtime: 'DSH', role: '开发', status: 'busy', path: '~/.agent-groups/agents/l1/n1' },
  { name: '小北', runtime: 'DSH', role: 'QA', status: 'idle', path: '~/.agent-groups/agents/l1/n2' },
  { name: '木木', runtime: 'Claude Code', role: '开发', status: 'idle', path: '~/.agent-groups/agents/l3/n3' },
]

const dark = ref(document.documentElement.dataset.theme === 'dark')
const notificationLabel = computed(() => ({
  unsupported: '浏览器不支持',
  default: '未授权',
  granted: '已授权',
  denied: '已拒绝',
}[props.notificationPermission]))
const offline = ref(false)
const managed = ref(false)
const skillQuery = ref('')
const skillEditorOpen = ref(false)
const editingSkill = ref<SkillEntry | null>(null)

const filteredSkills = computed(() => {
  const q = skillQuery.value.trim().toLowerCase()
  if (!q) return skillRepo
  return skillRepo.filter((skill) =>
    `${skill.name} ${skill.description} ${skill.creator}`.toLowerCase().includes(q),
  )
})

function openSkillEditor(skill: SkillEntry | null) {
  editingSkill.value = skill
  skillEditorOpen.value = true
}

function closeSkillEditor() {
  skillEditorOpen.value = false
  editingSkill.value = null
}

function saveSkill(value: { slug: string; name: string; description: string; body: string; defaultSelected: boolean; enabled: boolean }) {
  if (editingSkill.value) updateSkill(editingSkill.value.id, value)
  else addSkill({ ...value, creator: 'boss' })
  closeSkillEditor()
}

function removeSkill(id: string) {
  deleteSkill(id)
  closeSkillEditor()
}

function normalizeSection(section?: string): SectionId {
  const id = (section || '').replace(/^set-/, '')
  const found = sections.find((item) => item.id === id)
  return found ? found.id : 'access'
}

const activeId = ref<SectionId>(
  props.route.name === 'settings' ? normalizeSection(props.route.section) : 'access',
)

const scroller = ref<HTMLElement | null>(null)
let raf = 0
let suppressUntil = 0
let pendingScroll: { id: SectionId; from: number } | null = null

function sectionElement(id: SectionId): HTMLElement | null {
  const section = sections.find((item) => item.id === id)
  return section ? document.getElementById(section.anchor) : null
}

function statusText(status: Leader['status']): string {
  return status === 'busy' ? '忙碌' : status === 'stalled' ? '无响应' : '空闲'
}

function statusClass(status: Leader['status']): string {
  return 'status-inline' + (status === 'busy' ? ' ok' : '')
}

function readActive(): SectionId {
  if (!scroller.value) return activeId.value
  const line = scroller.value.getBoundingClientRect().top + 56
  let current: SectionId = 'access'
  for (const section of sections) {
    const el = document.getElementById(section.anchor)
    if (el && el.getBoundingClientRect().top <= line) current = section.id
  }
  const atBottom =
    scroller.value.scrollHeight > scroller.value.clientHeight + 4 &&
    scroller.value.scrollTop + scroller.value.clientHeight >= scroller.value.scrollHeight - 2
  return atBottom ? 'about' : current
}

function syncActive() {
  if (performance.now() < suppressUntil) return
  activeId.value = readActive()
}

function onScroll() {
  if (performance.now() < suppressUntil || raf) return
  raf = requestAnimationFrame(() => {
    raf = 0
    syncActive()
  })
}

function scrollToSection(id: SectionId, behavior: ScrollBehavior = 'smooth') {
  suppressUntil = performance.now() + 900
  sectionElement(id)?.scrollIntoView({ behavior, block: 'start' })
}

function selectSection(id: SectionId) {
  activeId.value = id
  const current = props.route.name === 'settings' ? props.route.section : undefined
  if (current === id) {
    scrollToSection(id)
    return
  }
  // App.vue resets .main's scroll position in a rAF after every hash change;
  // remember where we were so the watcher can restore it before scrolling.
  pendingScroll = { id, from: scroller.value ? scroller.value.scrollTop : 0 }
  props.onNavigate(routePath({ name: 'settings', section: id }))
}

function toggleDark() {
  dark.value = !dark.value
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
}

function toggleOffline() {
  offline.value = !offline.value
}

function toggleManaged() {
  managed.value = !managed.value
}

watch(
  () => (props.route.name === 'settings' ? normalizeSection(props.route.section) : null),
  (next, prev) => {
    if (!next || next === prev) return
    activeId.value = next
    const pending = pendingScroll && pendingScroll.id === next ? pendingScroll : null
    pendingScroll = null
    // Wait for App.vue's own rAF scroll reset, then undo it and scroll to the section.
    requestAnimationFrame(() => {
      if (pending && scroller.value) scroller.value.scrollTop = pending.from
      scrollToSection(next)
    })
  },
)

onMounted(() => {
  scroller.value = document.querySelector<HTMLElement>('.main')

  const initial =
    props.route.name === 'settings' && props.route.section
      ? normalizeSection(props.route.section)
      : null
  if (initial && initial !== 'access') {
    // App.vue resets .main's scroll in a rAF after the hash change; wait for
    // it before scrolling to the deep-linked section.
    nextTick(() => {
      requestAnimationFrame(() => {
        requestAnimationFrame(() => scrollToSection(initial, 'auto'))
      })
    })
    return
  }
  if (scroller.value) scroller.value.scrollTop = 0
  nextTick(syncActive)
})

useEventListener(scroller, 'scroll', onScroll, { passive: true })
useEventListener(window, 'resize', onScroll, { passive: true })

onUnmounted(() => {
  if (raf) cancelAnimationFrame(raf)
})
</script>

<template>
  <section class="settings-page">
    <PageHeader title="设置" />

    <SplitLayout variant="directory">
      <template #index>
        <div class="settings-index" role="navigation" aria-label="设置分区">
          <div class="nav-label">设置</div>
          <button
            v-for="section in sections"
            :key="section.id"
            type="button"
            class="settings-link"
            :class="{ active: activeId === section.id }"
            :aria-current="activeId === section.id ? 'true' : undefined"
            @click="selectSection(section.id)"
          >
            <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
          </button>
        </div>
      </template>

      <div class="settings-content">
        <section id="set-access" class="set-section">
          <SectionHeader
            num="01"
            title="访问"
            description="刷新后旧链接立即失效；其他设备需要新链接。"
          />
          <div class="set-body">
            <div class="def-k set-token-label">访问链接</div>
            <div class="token-box"><span class="token-value">demo-token</span></div>
            <div class="token-actions">
              <Button size="sm">
                <svg class="i" viewBox="0 0 24 24" aria-hidden="true">
                  <rect x="8.5" y="8.5" width="11" height="11" rx="2" />
                  <path d="M15.5 8.5v-3a2 2 0 0 0-2-2h-8a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h3" />
                </svg>
                复制链接
              </Button>
              <Button variant="quiet" size="sm" class="btn-danger">刷新 token</Button>
            </div>
          </div>
        </section>

        <section id="set-runtime" class="set-section">
          <SectionHeader
            num="02"
            title="Agent 运行时"
            description="平台只检测安装与版本；登录与环境由你自行准备。"
          />
          <div class="set-body">
            <div class="runtime-table">
              <div v-for="runtime in runtimes" :key="runtime.name" class="rt-row">
                <div>
                  <div class="rt-name">{{ runtime.name }}</div>
                  <div class="rt-version">{{ runtime.note }}</div>
                </div>
                <span class="rt-status" :class="runtime.ready ? 'ready' : 'warn'">
                  <span class="dot"></span>{{ runtime.label }}
                </span>
                <span class="rt-action">
                  <Button variant="quiet" size="sm" :title="'重新检测 ' + runtime.name">
                    重新检测
                  </Button>
                </span>
              </div>
            </div>
          </div>
        </section>

        <section id="set-agents" class="set-section">
          <SectionHeader
            num="03"
            title="Agents"
            description="所有 leader 与 niuma 的当前状态、runtime 和数据目录。"
          />
          <div class="set-body">
            <ListRow v-for="leader in props.leaders" :key="leader.id" variant="setting">
              <div class="agent-main">
                <Avatar :name="leader.name" :seed="leader.id" />
                <div>
                  <div class="def-k">
                    {{ leader.name }}<Tag class="set-tag">leader</Tag>
                  </div>
                  <div class="def-d">
                    {{ leader.runtime }} · <span class="mono">~/.agent-groups/agents/{{ leader.id }}</span>
                  </div>
                </div>
              </div>
              <template #trailing>
                <div class="def-v">
                  <span :class="statusClass(leader.status)">{{ statusText(leader.status) }}</span>
                </div>
              </template>
            </ListRow>
            <ListRow v-for="member in niuma" :key="member.name" variant="setting">
              <div class="agent-main">
                <Avatar :name="member.name" :seed="member.name" />
                <div>
                  <div class="def-k">
                    {{ member.name }}<Tag class="set-tag">niuma · {{ member.role }}</Tag>
                  </div>
                  <div class="def-d">
                    {{ member.runtime }} · <span class="mono">{{ member.path }}</span>
                  </div>
                </div>
              </div>
              <template #trailing>
                <div class="def-v">
                  <span :class="statusClass(member.status)">{{ statusText(member.status) }}</span>
                </div>
              </template>
            </ListRow>
          </div>
        </section>

        <section id="set-prompts" class="set-section">
          <SectionHeader
            num="04"
            title="提示词"
            description="平台介绍固定；leader / niuma 通用职责全局生效。专属 prompt 在 Agent 配置中编辑。"
          />
          <div class="set-body prompt-fields">
            <div class="prompt-layer">
              <div class="prompt-layer-head"><span>平台介绍</span><Tag>产品固定</Tag></div>
              <p>Agent Groups 是自托管、单机的 AI 团队平台：boss 给目标和判断，leader 负责拆解与协调，niuma 负责执行；对外回复只走 room_say。</p>
            </div>
            <div class="field">
              <span class="field-label">leader 通用职责</span>
              <textarea class="textarea" rows="3">理解目标、拆分任务、协调团队、跟踪风险；向 boss 递结论、选择与风险；一次只提一条待办。</textarea>
            </div>
            <div class="field">
              <span class="field-label">niuma 通用职责</span>
              <textarea class="textarea" rows="3">执行 leader 分配的任务；在团队房间汇报结论和证据；不直接联系 boss；越界/危险操作先由 leader 发审批卡。</textarea>
            </div>
          </div>
        </section>

        <section id="set-skills" class="set-section">
          <SectionHeader
            num="05"
            title="Skills 仓库"
          />
          <div class="set-body">
            <div class="skill-repo-toolbar">
              <div class="skill-search">
                <Icon name="search" :size="14" />
                <input v-model="skillQuery" class="input skill-repo-search" placeholder="搜索名称 / 说明 / 创建者" />
              </div>
              <Button size="sm" :on-click="() => openSkillEditor(null)">＋ 新增 skill</Button>
            </div>
            <div class="skill-repo-list">
              <button
                v-for="skill in filteredSkills"
                :key="skill.id"
                type="button"
                class="skill-repo-row"
                @click="openSkillEditor(skill)"
              >
                <span class="skill-repo-main">
                  <span class="def-k">
                    {{ skill.name }}
                    <span class="skill-slug">{{ skill.id }}</span>
                    <Tag>{{ skill.creator }}</Tag>
                    <Tag v-if="skill.defaultSelected">默认选中</Tag>
                    <Tag v-if="!skill.enabled">已停用</Tag>
                  </span>
                  <span class="def-d">{{ skill.description }}</span>
                </span>
                <span class="skill-repo-meta">
                  {{ skill.updatedAt }} · 已选 {{ skillUsageCount(skill.id) }} 个 agent
                </span>
              </button>
              <div v-if="!filteredSkills.length" class="skill-repo-empty">没有匹配的 skill</div>
            </div>
          </div>
        </section>

        <section id="set-appearance" class="set-section">
          <SectionHeader num="06" title="外观 / 语言" description="只改展示，不改结构。" />
          <div class="set-body">
            <ListRow variant="setting">
              <div class="def-k">暗色模式</div>
              <div class="def-d">跟随此方向切换纸面与墨色。</div>
              <template #trailing>
                <div class="def-v">
                  <button
                    class="switch"
                    type="button"
                    role="switch"
                    :aria-checked="dark ? 'true' : 'false'"
                    aria-label="暗色模式"
                    @click="toggleDark"
                  ></button>
                </div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">语言</div>
              <div class="def-d">中文 / English。原型仅切换提示。</div>
              <template #trailing>
                <div class="def-v">
                  <select class="select set-select" aria-label="语言">
                    <option value="zh">中文</option>
                    <option value="en">English</option>
                  </select>
                </div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">PWA</div>
              <div class="def-d">可安装到主屏；原型不实际注册。</div>
              <template #trailing>
                <div class="def-v">
                  <span class="style-value">支持</span>
                  <Button size="sm">
                    <svg class="i" viewBox="0 0 24 24" aria-hidden="true">
                      <path d="M12 4v10M8 10l4 4 4-4M5 18.5h14" />
                    </svg>
                    安装
                  </Button>
                </div>
              </template>
            </ListRow>
          </div>
        </section>

        <section id="set-notifications" class="set-section">
          <SectionHeader num="07" title="通知" description="浏览器通知；任何房间的新消息都会提醒。" />
          <div class="set-body">
            <ListRow variant="setting">
              <div class="def-k">浏览器通知</div>
              <div class="def-d">首次需要时请求权限；拒绝后仍可在这里重新请求。</div>
              <template #trailing>
                <div class="def-v">
                  <span class="set-mono-sm">{{ notificationLabel }}</span>
                  <Button size="sm" :on-click="props.onRequestNotifications">请求权限</Button>
                </div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">模拟新消息</div>
              <div class="def-d">在会议房间收到一条消息并触发通知，用于原型验收。</div>
              <template #trailing>
                <div class="def-v"><Button size="sm" :on-click="props.onSimulateMessage">模拟</Button></div>
              </template>
            </ListRow>
          </div>
        </section>

        <section id="set-proto" class="set-section proto-section">
          <SectionHeader num="07" title="原型演示" description="用于 review 空 / 载入 / 错误状态。">
            <span class="proto-kicker">ONLY</span>
          </SectionHeader>
          <div class="set-body">
            <ListRow variant="setting">
              <div class="def-k">页面状态</div>
              <div class="def-d">只作用于 Leader 页。</div>
              <template #trailing>
                <div class="def-v">
                  <select class="select set-select set-select-wide" aria-label="页面状态">
                    <option value="normal">正常</option>
                    <option value="loading">载入中</option>
                    <option value="error">加载失败</option>
                    <option value="empty">空状态</option>
                  </select>
                </div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">连接状态</div>
              <div class="def-d">模拟离线顶部条。</div>
              <template #trailing>
                <div class="def-v">
                  <button
                    class="switch"
                    type="button"
                    role="switch"
                    :aria-checked="offline ? 'true' : 'false'"
                    aria-label="模拟离线"
                    @click="toggleOffline"
                  ></button>
                </div>
              </template>
            </ListRow>
          </div>
        </section>

        <section id="set-data" class="set-section">
          <SectionHeader
            num="08"
            title="数据"
            description="固定目录；可选开启平台托管的 git 版本管理，不上传云端。"
          />
          <div class="set-body">
            <ListRow variant="setting">
              <div class="def-k">数据目录</div>
              <div class="def-d">只读展示。</div>
              <template #trailing>
                <div class="def-v"><span class="set-mono">~/.agent-groups</span></div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">数据版本管理</div>
              <div class="def-d">平台可代你用 git 记录数据目录；关闭也能正常使用。</div>
              <template #trailing>
                <div class="def-v">
                  <span class="set-mono-sm">{{ managed ? '已启用' : '未启用' }}</span>
                  <Button size="sm" :on-click="toggleManaged">{{ managed ? '关闭' : '启用' }}</Button>
                </div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">演示数据</div>
              <div class="def-d">重置原型待办 / 会议 / 验收状态。</div>
              <template #trailing>
                <div class="def-v"><Button size="sm">重置</Button></div>
              </template>
            </ListRow>
          </div>
        </section>

        <section id="set-about" class="set-section">
          <SectionHeader num="10" title="关于" description="MIT · 开源自托管 · 单二进制" />
          <div class="set-body">
            <ListRow variant="setting">
              <div class="def-k">Agent Groups</div>
              <div class="def-d">产品原型 · 纯前端 mock。</div>
              <template #trailing>
                <div class="def-v"><span class="set-mono-sm">v3.0 原型</span></div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">版本</div>
              <div class="def-d">当前 v1.5 · 1.0 前不承诺升级。</div>
              <template #trailing>
                <div class="def-v"><Button size="sm">检查更新</Button></div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">开源</div>
              <div class="def-d">MIT · 仓库与 issue 链接。</div>
              <template #trailing>
                <div class="def-v"><Button size="sm">查看仓库</Button></div>
              </template>
            </ListRow>
            <ListRow variant="setting">
              <div class="def-k">首次引导</div>
              <div class="def-d">重新走一遍品牌 + 教育 + 初始化。</div>
              <template #trailing>
                <div class="def-v"><Button size="sm">重新查看引导</Button></div>
              </template>
            </ListRow>
          </div>
        </section>
      </div>
    </SplitLayout>

    <SkillEditorDialog
      v-if="skillEditorOpen"
      :skill="editingSkill"
      :on-close="closeSkillEditor"
      :on-save="saveSkill"
      :on-delete="removeSkill"
    />
  </section>
</template>
