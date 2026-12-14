<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import Button from './ui/Button.vue'
import Field from './ui/Field.vue'
import ListRow from './ui/ListRow.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'
import Tag from './ui/Tag.vue'
import NiumaDialog from './skills/NiumaDialog.vue'
import { navigate } from '../router'
import { agentSkills, niumaMembers, skillName, skillRepo, type NiumaMember } from '../lib/skills'

const props = defineProps<{
  leaderId: string
  leaderName: string
  onBack: () => void
}>()

const sections = [
  { id: 'basic', anchor: 'cfg-basic', num: '01', label: '基础', title: '基础', desc: '身份、runtime、模型与工作语言。' },
  { id: 'prompt', anchor: 'cfg-prompt', num: '02', label: '提示词', title: '提示词', desc: '平台介绍与 leader 通用职责只读；专属 prompt 可编辑。' },
  { id: 'skills', anchor: 'cfg-skills', num: '03', label: 'Skills', title: 'Skills', desc: 'leader 的 skills 由人从通用仓库选择。' },
  { id: 'tools', anchor: 'cfg-tools', num: '04', label: '工具与权限', title: '工具与权限', desc: '危险操作默认需要 boss 审批。' },
  { id: 'team', anchor: 'cfg-team', num: '05', label: '团队', title: '团队', desc: 'niuma 的 skills 由 leader 决定，可随时热更。' },
] as const

const tools = ['允许创建 niuma', '工作区操作', '容器操作', '网络访问', '危险操作需审批']

const active = ref<string>('basic')
const root = ref<HTMLElement | null>(null)
const scroller = ref<HTMLElement | null>(null)
const toast = ref('')
const niumaDialogOpen = ref(false)
const niumaDialogMode = ref<'create' | 'edit'>('create')
const editingNiuma = ref<NiumaMember | null>(null)

const leaderSkills = computed(() => agentSkills[props.leaderId] ?? [])

function toggleLeaderSkill(id: string) {
  const current = agentSkills[props.leaderId] ?? (agentSkills[props.leaderId] = [])
  const index = current.indexOf(id)
  if (index >= 0) current.splice(index, 1)
  else current.push(id)
}

function openCreateNiuma() {
  niumaDialogMode.value = 'create'
  editingNiuma.value = null
  niumaDialogOpen.value = true
}

function openEditNiuma(member: NiumaMember) {
  niumaDialogMode.value = 'edit'
  editingNiuma.value = member
  niumaDialogOpen.value = true
}

function closeNiumaDialog() {
  niumaDialogOpen.value = false
  editingNiuma.value = null
}

function showToast(text: string) {
  toast.value = text
  window.setTimeout(() => { toast.value = '' }, 4200)
}

function saveNiuma(value: { name: string; prompt: string; skills: string[] }) {
  if (niumaDialogMode.value === 'edit' && editingNiuma.value) {
    editingNiuma.value.name = value.name
    editingNiuma.value.prompt = value.prompt
    editingNiuma.value.skills = [...value.skills]
    showToast(`已热更「${value.name}」：专属 prompt / skills 下一次对话生效，不重启该 niuma。`)
  } else {
    niumaMembers.push({
      id: `n${Date.now()}`,
      name: value.name,
      runtime: 'DSH',
      role: '通用',
      status: 'idle',
      prompt: value.prompt,
      skills: [...value.skills],
    })
    showToast(`已创建「${value.name}」：专属 prompt 与 skills 只属于该 niuma。`)
  }
  closeNiumaDialog()
}

function niumaStatusLabel(status: NiumaMember['status']): string {
  return status === 'busy' ? '运行中' : status === 'stalled' ? '无响应' : '空闲'
}

function scrollTo(id: string, anchor: string) {
  active.value = id
  document.getElementById(anchor)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

function onScroll() {
  if (!scroller.value) return
  const top = scroller.value.getBoundingClientRect().top + 88
  let current: string = sections[0].id
  for (const section of sections) {
    const el = document.getElementById(section.anchor)
    if (el && el.getBoundingClientRect().top <= top) current = section.id
  }
  active.value = current
}

onMounted(() => {
  scroller.value = root.value?.closest<HTMLElement>('.room-body') ?? null
  onScroll()
})

useEventListener(scroller, 'scroll', onScroll, { passive: true })
</script>

<template>
  <div ref="root" class="leader-config">
    <div class="config-head">
      <div>
        <div class="config-title">Leader 配置</div>
        <div class="config-sub">{{ props.leaderName }} · 下一次对话生效</div>
      </div>
      <div class="config-actions">
        <Button :on-click="props.onBack">取消</Button>
        <Button variant="solid" :on-click="props.onBack">保存</Button>
      </div>
    </div>

    <div v-if="toast" class="config-toast">{{ toast }}</div>

    <SplitLayout variant="directory">
      <template #index>
        <div class="settings-index">
          <div class="nav-label">配置</div>
          <button
            v-for="section in sections"
            :key="section.id"
            type="button"
            class="split-link"
            :class="{ active: active === section.id }"
            @click="scrollTo(section.id, section.anchor)"
          >
            <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
          </button>
        </div>
      </template>

      <div class="settings-content">
        <section id="cfg-basic" class="set-section">
          <SectionHeader num="01" title="基础" description="身份、runtime、模型与工作语言。" />
          <div class="form-grid">
            <Field label="名字"><input class="input" :value="props.leaderName" /></Field>
            <Field label="runtime">
              <select class="select">
                <option>DSH</option><option>Codex</option><option>Claude Code</option><option>Pi</option>
              </select>
            </Field>
            <Field label="模型">
              <select class="select"><option>runtime 默认</option><option>deepseek-v4.1-flash</option></select>
            </Field>
            <Field label="思考深度">
              <select class="select"><option>中</option><option>低</option><option>高</option></select>
            </Field>
            <Field label="工作语言">
              <select class="select"><option>中文</option><option>English</option></select>
            </Field>
          </div>
        </section>

        <section id="cfg-prompt" class="set-section">
          <SectionHeader num="02" title="提示词" description="平台介绍与 leader 通用职责只读；专属 prompt 可编辑。" />
          <div class="prompt-fields">
            <div class="prompt-layer">
              <div class="prompt-layer-head"><span>平台介绍</span><Tag>产品固定</Tag></div>
              <p>Agent Groups 是自托管、单机的 AI 团队平台：boss 给目标和判断，leader 负责拆解与协调，niuma 负责执行；对外回复只走 room_say。</p>
            </div>
            <div class="prompt-layer">
              <div class="prompt-layer-head"><span>leader 通用职责</span><Tag>全局配置</Tag></div>
              <p>理解目标、拆分任务、协调团队、跟踪风险；向 boss 递结论、选择与风险；一次只提一条待办。</p>
            </div>
            <Field class="config-field" label="专属 prompt">
              <textarea class="textarea" placeholder="例如：汇报优先给结论和风险，不要贴实现细节。"></textarea>
            </Field>
          </div>
        </section>

        <section id="cfg-skills" class="set-section">
          <SectionHeader num="03" title="Skills" />
          <div class="skill-cfg-list">
            <label v-for="skill in skillRepo" :key="skill.id" class="skill-cfg-row" :class="{ disabled: !skill.enabled }">
              <input
                type="checkbox"
                :checked="leaderSkills.includes(skill.id)"
                :disabled="!skill.enabled"
                @change="toggleLeaderSkill(skill.id)"
              />
              <span class="skill-picker-copy">
                <span class="skill-picker-name">
                  {{ skill.name }}<span class="skill-picker-tag">{{ skill.creator }}</span>
                </span>
                <span class="skill-picker-desc">{{ skill.description }}</span>
              </span>
            </label>
          </div>
          <div class="skill-cfg-actions">
            <Button size="sm" variant="quiet" :on-click="() => navigate('#/settings/skills')">管理 skill 仓库</Button>
          </div>
        </section>

        <section id="cfg-tools" class="set-section">
          <SectionHeader num="04" title="工具与权限" description="危险操作默认需要 boss 审批。" />
          <ListRow v-for="name in tools" :key="name" variant="setting">
            <div class="switch-copy"><b>{{ name }}</b></div>
            <template #trailing><button class="switch on" type="button"></button></template>
          </ListRow>
        </section>

        <section id="cfg-team" class="set-section">
          <SectionHeader num="05" title="团队" />
          <ListRow v-for="member in niumaMembers" :key="member.id" variant="setting">
            <div class="switch-copy">
              <b>{{ member.name }}<span class="niuma-meta">{{ member.runtime }} · {{ niumaStatusLabel(member.status) }}</span></b>
              <span class="niuma-skill-chips">
                <Tag v-for="id in member.skills" :key="id">{{ skillName(id) }}</Tag>
                <span v-if="!member.skills.length" class="config-note">未选择 skill</span>
              </span>
            </div>
            <template #trailing><Button size="sm" :on-click="() => openEditNiuma(member)">配置</Button></template>
          </ListRow>
          <div class="config-actions-row">
            <Button size="sm" :on-click="openCreateNiuma">＋ 创建 niuma</Button>
          </div>
        </section>
      </div>
    </SplitLayout>

    <NiumaDialog
      v-if="niumaDialogOpen"
      :mode="niumaDialogMode"
      :member="editingNiuma"
      :on-close="closeNiumaDialog"
      :on-submit="saveNiuma"
    />
  </div>
</template>
