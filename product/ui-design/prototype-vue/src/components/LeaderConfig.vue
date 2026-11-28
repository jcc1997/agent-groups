<script setup lang="ts">
import { ref } from 'vue'
import Icon from './Icon.vue'
import Button from './ui/Button.vue'
import Field from './ui/Field.vue'
import IconButton from './ui/IconButton.vue'
import ListRow from './ui/ListRow.vue'
import SplitLayout from './ui/SplitLayout.vue'

const props = defineProps<{
  leaderName: string
  onBack: () => void
}>()

const tab = ref('basic')
const sections = [
  ['basic', '基础'],
  ['prompt', '提示词'],
  ['skills', 'Skills'],
  ['tools', '工具与权限'],
  ['team', '团队'],
] as const
const skills = ['平台模型', 'boss 对齐', '团队交付', '任务执行', 'Git 工作流', '需求设计', '团队角色', '评审实践']
const tools = ['允许创建 niuma', '工作区操作', '容器操作', '网络访问', '危险操作需审批']
const team = [
  { name: '阿岚', meta: 'DSH · 开发 · 运行中' },
  { name: '小北', meta: 'DSH · QA · 空闲' },
]
</script>

<template>
  <div class="leader-config">
    <div class="config-head">
      <IconButton label="返回聊天" :on-click="props.onBack">
        <Icon name="arrow-left" :size="15" />
      </IconButton>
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
        <button
          v-for="([id, label], i) in sections"
          :key="id"
          type="button"
          class="split-link"
          :class="{ active: tab === id }"
          @click="tab = id"
        >
          <span class="n">0{{ i + 1 }}</span><span>{{ label }}</span>
        </button>
      </template>

      <div>
        <div v-if="tab === 'basic'" class="form-grid">
          <Field label="名字"><input class="input" :value="props.leaderName" /></Field>
          <Field label="runtime">
            <select class="select">
              <option>DSH</option><option>Codex</option><option>Claude Code</option><option>Pi</option>
            </select>
          </Field>
          <Field label="模型">
            <select class="select">
              <option>runtime 默认</option><option>deepseek-v4.1-flash</option>
            </select>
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

        <div v-else-if="tab === 'prompt'">
          <p class="def-d">平台底稿 / 角色职责只读；个人说明可编辑；项目/需求说明动态注入。</p>
          <Field class="config-field" label="个人说明">
            <textarea
              class="textarea"
              placeholder="例如：汇报优先给结论和风险，不要贴实现细节。"
            ></textarea>
          </Field>
        </div>

        <div v-else-if="tab === 'skills'">
          <ListRow v-for="name in skills" :key="name" variant="setting">
            <div class="switch-copy">
              <b>{{ name }}</b><span>建议性 skill，不是硬规则</span>
            </div>
            <template #trailing>
              <button class="switch on" type="button"></button>
            </template>
          </ListRow>
        </div>

        <div v-else-if="tab === 'tools'">
          <ListRow v-for="name in tools" :key="name" variant="setting">
            <div class="switch-copy"><b>{{ name }}</b></div>
            <template #trailing>
              <button class="switch on" type="button"></button>
            </template>
          </ListRow>
        </div>

        <div v-else>
          <p class="def-d">niuma 继承 leader 的默认 runtime / skills / 权限，可单独覆盖。</p>
          <ListRow v-for="member in team" :key="member.name" variant="setting">
            <div class="switch-copy"><b>{{ member.name }}</b><span>{{ member.meta }}</span></div>
            <template #trailing>
              <Button size="sm">配置</Button>
            </template>
          </ListRow>
        </div>
      </div>
    </SplitLayout>
  </div>
</template>
