<script setup lang="ts">
import { computed, ref } from 'vue'

const props = defineProps<{ onFinish: () => void }>()
const step = ref(0)
const project = ref('我的第一个项目')
const leader = ref('leader')
const runtime = ref('DSH')
const git = ref(false)

const slides = [
  {
    kicker: '欢迎',
    title: '把一支 AI 团队<br />放在一张桌子上',
    body: 'Agent Groups 是一个开源自托管的单机平台。你给目标和判断，AI leader 接住细节、组织 niuma 交付。',
    visual: 'welcome',
  },
  {
    kicker: '角色',
    title: 'leader 接住细节',
    body: '你只和 leader 打交道；niuma 的进度、卡点、产出都到 leader 那里。leader 自己先验收，再把结论和选择递给你。',
    visual: 'roles',
  },
  {
    kicker: '房间',
    title: '一切都在房间里',
    body: '直聊、会议、验收都是聊天室；会议和验收只是多一张上下文卡。Leader 页按 leader 组织所有房间。',
    visual: 'rooms',
  },
  {
    kicker: '注意力',
    title: '只处理需要你的事',
    body: '有 leader 需要你时，Leader 页会标出来；审批和知会是消息，不再单独占待办。',
    visual: 'attention',
  },
  {
    kicker: '初始化',
    title: '检测 runtime，<br />创建第一个项目和 leader',
    body: 'runtime 由你自行安装/登录；平台只负责检测和接入。项目建好后再进入第一个房间。',
    visual: 'initialize',
  },
]

const runtimes = [
  { name: 'DSH', version: '0.2.2', label: '可用', state: 'on' },
  { name: 'Codex', version: '0.4.1', label: '可用', state: 'on' },
  { name: 'Claude Code', version: '—', label: '未安装', state: 'off' },
  { name: 'Pi', version: '—', label: '版本不支持', state: 'off' },
]

const current = computed(() => slides[step.value])
const stepLabel = computed(() => `${String(step.value + 1).padStart(2, '0')} / 05`)
const progress = computed(() => ((step.value + 1) / 5) * 100)

function next() {
  if (step.value < slides.length - 1) step.value += 1
}
function prev() {
  if (step.value > 0) step.value -= 1
}
function finish() {
  props.onFinish()
}
</script>

<template>
  <div class="onboard">
    <header class="ob-top">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="20" height="20" viewBox="0 0 28 28" fill="none">
            <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
            <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
            <circle cx="14" cy="14" r="1.6" fill="currentColor" />
            <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Agent Groups</span>
      </div>
      <span class="ob-step">{{ stepLabel }}</span>
      <span class="topbar-spacer"></span>
      <button class="btn btn-quiet btn-sm ob-skip" @click="finish">跳过</button>
    </header>
    <div
      class="ob-progress"
      role="progressbar"
      aria-label="引导进度"
      :aria-valuenow="step + 1"
      aria-valuemin="1"
      aria-valuemax="5"
    >
      <span :style="{ width: progress + '%' }"></span>
    </div>

    <div class="ob-scroll">
      <section class="ob-shell" :class="{ 'has-setup': step === 4 }">
        <main class="ob-main">
          <div class="kicker">{{ current.kicker }}</div>
          <h1 class="ob-title" :class="{ compact: step === 4 }" v-html="current.title"></h1>
          <p class="ob-body">{{ current.body }}</p>

        </main>

        <aside class="ob-visual" :data-visual="current.visual" aria-live="polite">
          <div v-if="step === 0" class="ob-plate ob-welcome">
            <div class="ob-plate-top"><span>欢迎 / 01</span><span>V2.0</span></div>
            <div class="ob-welcome-lede">
              <span class="ob-welcome-kicker">自托管 · 单机</span>
              <b>早上好。</b>
              <span>你给目标，leader 接住人，niuma 干活。</span>
            </div>
            <div class="ob-stat-row">
              <div><b>1</b><span>boss</span></div>
              <div><b>4</b><span>leader</span></div>
              <div><b>8</b><span>niuma</span></div>
              <div><b>3</b><span>房间</span></div>
            </div>
            <div class="ob-welcome-list">
              <span>直聊 · 会议 · 验收</span>
              <span>数据留在本地</span>
            </div>
          </div>

          <div v-else-if="step === 1" class="ob-plate ob-roles">
            <div class="ob-plate-top"><span>角色 / 02</span><span>1 → 1 → N</span></div>
            <div class="ob-chain">
              <div class="ob-chain-node">
                <span class="avatar">你</span>
                <div><b>你 · boss</b><span>给目标、判断和验收结论</span></div>
                <span class="tag">1</span>
              </div>
              <div class="ob-chain-link"><span></span><em>目标 / 判断</em></div>
              <div class="ob-chain-node">
                <span class="avatar">L</span>
                <div><b>leader</b><span>接住细节，先自验</span></div>
                <span class="tag">汇报结论</span>
              </div>
              <div class="ob-chain-link"><span></span><em>拆任务 / 验收</em></div>
              <div class="ob-chain-node">
                <span class="avatar">N</span>
                <div><b>niuma</b><span>执行 / 交付 / 回报</span></div>
                <span class="tag">团队</span>
              </div>
            </div>
            <div class="ob-note">niuma 不直接找你；leader 先挡住细节。</div>
          </div>

          <div v-else-if="step === 2" class="ob-plate ob-rooms">
            <div class="ob-plate-top"><span>房间 / 03</span><span>直聊 · 会议 · 验收</span></div>
            <div class="ob-mini-tabs"><span>直聊</span><span class="on">会议</span><span>验收</span></div>
            <div class="ob-mini-bubble"><b>林 leader</b><span>需要你定：这一轮是否包含跨零点对账？</span></div>
            <div class="ob-mini-bubble me">先不包含，跨零点放下一轮。</div>
            <div class="ob-mini-record"><b>上下文卡</b><span>需求已更新 · 范围 / 验收 / 下一步</span></div>
          </div>

          <div v-else-if="step === 3" class="ob-plate ob-attention">
            <div class="ob-plate-top"><span>需要你的事 / 04</span><span>2 待处理</span></div>
            <div class="ob-attention-row"><span class="avatar">林</span><div><b>林 leader</b><span>需要你定：这一轮是否包含跨零点对账</span></div><span class="tag alert">会议</span></div>
            <div class="ob-attention-row"><span class="avatar">周</span><div><b>周 leader</b><span>申请一次越界操作</span></div><span class="tag alert">审批</span></div>
            <div class="ob-attention-row"><span class="avatar">赵</span><div><b>赵 leader</b><span>办公室已交付第一版</span></div><span class="tag">知会</span></div>
            <div class="ob-attention-foot"><span class="dot"></span><span>审批 / 知会是消息；只有会议 / 验收占待办。</span></div>
          </div>

          <div v-else class="ob-plate ob-init">
            <div class="ob-plate-top"><span>初始化 / 05</span><span>{{ runtime }}</span></div>
            <div class="ob-init-list">
              <div class="ob-init-row done">
                <span class="ob-init-check">1</span>
                <div><b>检测 runtime</b><span>DSH 0.2.2 · Codex 0.4.1 可用</span></div>
                <span class="tag">可用</span>
              </div>
              <div class="ob-init-row done">
                <span class="ob-init-check">2</span>
                <div><b>{{ project || '未命名项目' }}</b><span>项目目录写到 ~/.agent-groups</span></div>
                <span class="tag">项目</span>
              </div>
              <div class="ob-init-row done">
                <span class="ob-init-check">3</span>
                <div><b>{{ leader || '未命名 leader' }}</b><span>{{ runtime }} · 接住第一个需求</span></div>
                <span class="tag">leader</span>
              </div>
              <div class="ob-init-row">
                <span class="ob-init-check">4</span>
                <div><b>打开第一个房间</b><span>直聊 / 会议 / 验收都在 leader 下</span></div>
                <span class="tag">等待</span>
              </div>
            </div>
            <div class="ob-init-foot">
              <span class="mono">~/.agent-groups</span>
              <span>{{ git ? 'git 记录已开启' : 'git 记录可选' }}</span>
            </div>
          </div>
        </aside>

          <div v-if="step === 4" class="ob-setup">
            <div class="ob-setup-block">
              <div class="ob-setup-head"><span class="kicker">runtime 检测</span><span class="ob-setup-meta">2 / 4 可用</span></div>
              <div class="runtime-table">
                <div v-for="r in runtimes" :key="r.name" class="runtime-row">
                  <div>
                    <b>{{ r.name }}</b>
                    <span>版本 {{ r.version }}</span>
                  </div>
                  <span class="tag" :class="{ 'tag-off': r.state === 'off' }">{{ r.label }}</span>
                </div>
              </div>
            </div>

            <div class="ob-setup-block">
              <div class="ob-setup-head"><span class="kicker">创建</span><span class="ob-setup-meta">~/.agent-groups</span></div>
              <div class="form-grid">
                <label class="field"><span class="field-label">项目名</span><input v-model="project" class="input" /></label>
                <label class="field"><span class="field-label">第一个 leader</span><input v-model="leader" class="input" /></label>
                <label class="field"><span class="field-label">leader 的 runtime</span><select v-model="runtime" class="select"><option>DSH</option><option>Codex</option><option>Claude Code</option><option>Pi</option></select></label>
              </div>
            </div>

            <label class="ob-git">
              <input v-model="git" type="checkbox" />
              <span>用 git 自动记录 <span class="mono">~/.agent-groups</span>（可选，不上传云端）</span>
            </label>
          </div>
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
