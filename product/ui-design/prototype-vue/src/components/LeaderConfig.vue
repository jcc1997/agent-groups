<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import Button from './ui/Button.vue'
import Field from './ui/Field.vue'
import ListRow from './ui/ListRow.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'

const props = defineProps<{
  leaderName: string
  onBack: () => void
}>()

const sections = [
  { id: 'basic', anchor: 'cfg-basic', num: '01', label: '基础', title: '基础', desc: '身份、runtime、模型与工作语言。' },
  { id: 'prompt', anchor: 'cfg-prompt', num: '02', label: '提示词', title: '提示词', desc: '平台底稿与角色职责只读；个人说明可编辑。' },
  { id: 'skills', anchor: 'cfg-skills', num: '03', label: 'Skills', title: 'Skills', desc: '建议性 skill，不是硬规则。' },
  { id: 'tools', anchor: 'cfg-tools', num: '04', label: '工具与权限', title: '工具与权限', desc: '危险操作默认需要 boss 审批。' },
  { id: 'team', anchor: 'cfg-team', num: '05', label: '团队', title: '团队', desc: 'niuma 继承 leader 默认设置，可单独覆盖。' },
] as const

const skills = ['平台模型', 'boss 对齐', '团队交付', '任务执行', 'Git 工作流', '需求设计', '团队角色', '评审实践']
const tools = ['允许创建 niuma', '工作区操作', '容器操作', '网络访问', '危险操作需审批']
const team = [
  { name: '阿岚', meta: 'DSH · 开发 · 运行中' },
  { name: '小北', meta: 'DSH · QA · 空闲' },
]

const active = ref<string>('basic')
const root = ref<HTMLElement | null>(null)
let scroller: HTMLElement | null = null

function scrollTo(id: string, anchor: string) {
  active.value = id
  document.getElementById(anchor)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

function onScroll() {
  if (!scroller) return
  const top = scroller.getBoundingClientRect().top + 88
  let current: string = sections[0].id
  for (const section of sections) {
    const el = document.getElementById(section.anchor)
    if (el && el.getBoundingClientRect().top <= top) current = section.id
  }
  active.value = current
}

onMounted(() => {
  scroller = root.value?.closest<HTMLElement>('.room-body') ?? null
  scroller?.addEventListener('scroll', onScroll, { passive: true })
  onScroll()
})
onUnmounted(() => scroller?.removeEventListener('scroll', onScroll))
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
            <Field label="角色模板">
              <select class="select"><option>通用管理者</option><option>技术型 leader</option></select>
            </Field>
            <Field label="工作语言">
              <select class="select"><option>中文</option><option>English</option></select>
            </Field>
          </div>
        </section>

        <section id="cfg-prompt" class="set-section">
          <SectionHeader num="02" title="提示词" description="平台底稿 / 角色职责只读；项目、需求说明动态注入。" />
          <Field class="config-field" label="个人说明">
            <textarea class="textarea" placeholder="例如：汇报优先给结论和风险，不要贴实现细节。"></textarea>
          </Field>
        </section>

        <section id="cfg-skills" class="set-section">
          <SectionHeader num="03" title="Skills" description="建议性 skill，不是硬规则。" />
          <ListRow v-for="name in skills" :key="name" variant="setting">
            <div class="switch-copy"><b>{{ name }}</b><span>建议性 skill，不是硬规则</span></div>
            <template #trailing><button class="switch on" type="button"></button></template>
          </ListRow>
        </section>

        <section id="cfg-tools" class="set-section">
          <SectionHeader num="04" title="工具与权限" description="危险操作默认需要 boss 审批。" />
          <ListRow v-for="name in tools" :key="name" variant="setting">
            <div class="switch-copy"><b>{{ name }}</b></div>
            <template #trailing><button class="switch on" type="button"></button></template>
          </ListRow>
        </section>

        <section id="cfg-team" class="set-section">
          <SectionHeader num="05" title="团队" description="niuma 继承 leader 默认设置，可单独覆盖。" />
          <ListRow v-for="member in team" :key="member.name" variant="setting">
            <div class="switch-copy"><b>{{ member.name }}</b><span>{{ member.meta }}</span></div>
            <template #trailing><Button size="sm">配置</Button></template>
          </ListRow>
        </section>
      </div>
    </SplitLayout>
  </div>
</template>
