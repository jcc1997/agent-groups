<script setup lang="ts">
import { ref } from 'vue'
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
</script>

<template>
  <div>
    <div class="config-head">
      <button class="icon-btn" title="返回聊天" @click="props.onBack">←</button>
      <div>
        <div class="config-title">Leader 配置</div>
        <div class="config-sub">{{ props.leaderName }} · 下一次对话生效</div>
      </div>
      <div class="config-actions">
        <button class="btn" @click="props.onBack">取消</button>
        <button class="btn btn-solid" @click="props.onBack">保存</button>
      </div>
    </div>

    <div class="split-page">
      <aside class="split-index">
        <button
          v-for="([id, label], i) in sections"
          :key="id"
          class="split-link"
          :class="{ active: tab === id }"
          @click="tab = id"
        >
          <span class="n">0{{ i + 1 }}</span><span>{{ label }}</span>
        </button>
      </aside>

      <div>
        <div v-if="tab === 'basic'" class="form-grid">
          <label class="field"><span class="field-label">名字</span><input class="input" :value="props.leaderName" /></label>
          <label class="field"><span class="field-label">runtime</span><select class="select"><option>DSH</option><option>Codex</option><option>Claude Code</option><option>Pi</option></select></label>
          <label class="field"><span class="field-label">模型</span><select class="select"><option>runtime 默认</option><option>deepseek-v4.1-flash</option></select></label>
          <label class="field"><span class="field-label">思考深度</span><select class="select"><option>中</option><option>低</option><option>高</option></select></label>
          <label class="field"><span class="field-label">角色模板</span><select class="select"><option>通用管理者</option><option>技术型 leader</option></select></label>
          <label class="field"><span class="field-label">工作语言</span><select class="select"><option>中文</option><option>English</option></select></label>
        </div>
        <div v-else-if="tab === 'prompt'">
          <p class="def-d">平台底稿 / 角色职责只读；个人说明可编辑；项目/需求说明动态注入。</p>
          <label class="field" style="margin-top:14px"><span class="field-label">个人说明</span><textarea class="textarea" placeholder="例如：汇报优先给结论和风险，不要贴实现细节。"></textarea></label>
        </div>
        <div v-else-if="tab === 'skills'">
          <div v-for="name in ['平台模型', 'boss 对齐', '团队交付', '任务执行', 'Git 工作流', '需求设计', '团队角色', '评审实践']" :key="name" class="switch-row">
            <div><b>{{ name }}</b><span>建议性 skill，不是硬规则</span></div><button class="switch on"></button>
          </div>
        </div>
        <div v-else-if="tab === 'tools'">
          <div v-for="name in ['允许创建 niuma', '工作区操作', '容器操作', '网络访问', '危险操作需审批']" :key="name" class="switch-row">
            <div><b>{{ name }}</b></div><button class="switch on"></button>
          </div>
        </div>
        <div v-else>
          <p class="def-d">niuma 继承 leader 的默认 runtime / skills / 权限，可单独覆盖。</p>
          <div class="switch-row"><div><b>阿岚</b><span>DSH · 开发 · 运行中</span></div><button class="btn btn-sm">配置</button></div>
          <div class="switch-row"><div><b>小北</b><span>DSH · QA · 空闲</span></div><button class="btn btn-sm">配置</button></div>
        </div>
      </div>
    </div>
  </div>
</template>
