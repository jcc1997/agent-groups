<script setup lang="ts">
import { computed, ref } from 'vue'
const props = defineProps<{ onFinish: () => void }>()
const step = ref(0)
const project = ref('我的第一个项目')
const leader = ref('leader')
const runtime = ref('DSH')
const git = ref(false)

const slides = [
  { kicker: '欢迎', title: '让一个人管理<br />一支 AI 团队', body: 'Agent Groups 是一个开源自托管的单机平台。你给目标和判断，AI leader 接住细节、组织 niuma 交付。', visual: 'welcome' },
  { kicker: '角色', title: 'leader 接住细节', body: '你只和 leader 打交道；niuma 的进度、卡点、产出都到 leader 那里。leader 自己先验收，再把结论和选择递给你。', visual: 'roles' },
  { kicker: '房间', title: '一切都在房间里', body: '直聊、会议、验收都是聊天室；会议和验收只是多一张上下文卡。Leader 页按 leader 组织所有房间。', visual: 'rooms' },
  { kicker: '注意力', title: '只处理需要你的事', body: '有 leader 需要你时，Leader 页会标出来；审批和知会是消息，不再单独占待办。', visual: 'attention' },
]
const progress = computed(() => ((step.value + 1) / 5) * 100)
function next() { if (step.value < 4) step.value += 1 }
function prev() { if (step.value > 0) step.value -= 1 }
function finish() { props.onFinish() }
</script>

<template>
  <div class="onboard">
    <header class="ob-top">
      <div class="brand"><span class="brand-mark"><svg width="20" height="20" viewBox="0 0 28 28" fill="none"><path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" /><circle cx="10.8" cy="14" r="1.25" fill="currentColor" /><circle cx="14" cy="14" r="1.6" fill="currentColor" /><circle cx="17.2" cy="14" r="1.25" fill="currentColor" /></svg></span><span>Agent Groups</span></div>
      <span class="ob-step">{{ String(step + 1).padStart(2, '0') }} / 05</span>
      <span class="topbar-spacer"></span>
      <button class="btn btn-quiet btn-sm" @click="finish">跳过</button>
    </header>
    <div class="ob-progress"><span :style="{ width: progress + '%' }"></span></div>

    <div class="ob-scroll">
      <section v-if="step < 4" class="ob-shell">
        <main class="ob-main">
          <div class="kicker">{{ slides[step].kicker }}</div>
          <h1 class="ob-title" v-html="slides[step].title"></h1>
          <p class="ob-body">{{ slides[step].body }}</p>
        </main>
        <aside class="ob-visual">
          <div class="ob-plate">
            <div class="ob-plate-top"><span>Agent Groups</span><span>V2.0</span></div>
            <div class="ob-role-row"><span class="avatar">L</span><div><b>leader</b><span>接住细节，组织 niuma</span></div><span class="tag">DSH</span></div>
            <div class="ob-role-row"><span class="avatar">N</span><div><b>niuma</b><span>执行任务，回报进度</span></div><span class="tag">团队</span></div>
            <div class="ob-note">所有交互都在房间里 · 直聊 / 会议 / 验收</div>
          </div>
        </aside>
      </section>

      <section v-else class="ob-shell">
        <main class="ob-main">
          <div class="kicker">准备开始</div>
          <h1 class="ob-title compact">检测 runtime，<br />创建第一个项目和 leader</h1>
          <p class="ob-body">runtime 由你自行安装/登录；平台只负责检测和接入。</p>
          <div class="runtime-table">
            <div v-for="r in [['DSH', '0.2.2', '可用'], ['Codex', '0.4.1', '可用'], ['Claude Code', '—', '未安装'], ['Pi', '—', '版本不支持']]" :key="r[0]" class="runtime-row">
              <div><b>{{ r[0] }}</b><span>版本 {{ r[1] }}</span></div><span class="tag">{{ r[2] }}</span>
            </div>
          </div>
          <div class="form-grid">
            <label class="field"><span class="field-label">项目名</span><input v-model="project" class="input" /></label>
            <label class="field"><span class="field-label">第一个 leader</span><input v-model="leader" class="input" /></label>
            <label class="field"><span class="field-label">leader 的 runtime</span><select v-model="runtime" class="select"><option>DSH</option><option>Codex</option><option>Claude Code</option><option>Pi</option></select></label>
          </div>
          <label class="ob-git"><input v-model="git" type="checkbox" /> 用 git 自动记录 ~/.agent-groups（可选，不上传云端）</label>
        </main>
        <aside class="ob-visual">
          <div class="ob-plate">
            <div class="ob-plate-top"><span>第一个房间</span><span>01</span></div>
            <div class="ob-role-row"><span class="avatar">L</span><div><b>{{ leader }}</b><span>已就绪，等待你提第一个需求。</span></div><span class="tag">{{ runtime }}</span></div>
            <div class="ob-note">项目：{{ project }} · 数据：~/.agent-groups</div>
          </div>
        </aside>
      </section>
    </div>

    <footer class="ob-foot">
      <span class="ob-foot-meta">MIT · 自托管 · 多 runtime</span>
      <div class="ob-actions">
        <button class="btn btn-quiet" :disabled="step === 0" @click="prev">上一步</button>
        <button v-if="step < 4" class="btn btn-solid" @click="next">下一步</button>
        <button v-else class="btn btn-solid" @click="finish">进入 Agent Groups</button>
      </div>
    </footer>
  </div>
</template>
