<script setup lang="ts">
import { computed } from 'vue'
import type { Leader, Route } from '../types'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  onNavigate: (path: string) => void
}>()

const sections = [
  ['access', '访问'],
  ['runtime', '运行时'],
  ['agents', 'Agents'],
  ['appearance', '外观'],
  ['data', '数据'],
  ['about', '关于'],
] as const

const active = computed(() => (props.route.name === 'settings' ? props.route.section || 'access' : 'access'))
const niuma = [
  { name: '阿岚', runtime: 'DSH', role: '开发', status: '运行中', path: '~/.agent-groups/agents/l1/n1' },
  { name: '小北', runtime: 'DSH', role: 'QA', status: '空闲', path: '~/.agent-groups/agents/l1/n2' },
  { name: '木木', runtime: 'Claude Code', role: '开发', status: '空闲', path: '~/.agent-groups/agents/l3/n3' },
]
</script>

<template>
  <section class="settings-page">
    <div class="page-head">
      <div>
        <div class="kicker">App</div>
        <h1 class="page-title">设置</h1>
        <p class="page-sub">只放必要配置，不做复杂后台。</p>
      </div>
    </div>

    <div class="split-page">
      <aside class="split-index">
        <button
          v-for="([id, label], i) in sections"
          :key="id"
          class="split-link"
          :class="{ active: active === id }"
          @click="props.onNavigate(`#/settings/${id}`)"
        >
          <span class="n">0{{ i + 1 }}</span><span>{{ label }}</span>
        </button>
      </aside>

      <div>
        <div v-if="active === 'access'" class="set-section">
          <div class="set-head"><span class="set-num">01</span><h2 class="set-title">访问</h2></div>
          <p class="set-desc">刷新后旧链接立即失效；其他设备需要新链接。</p>
          <div class="def-row"><div><div class="def-k">访问链接</div><div class="def-d">demo-token</div></div><button class="btn btn-sm">复制链接</button></div>
          <div class="def-row"><div><div class="def-k">刷新 token</div><div class="def-d">旧链接立即失效</div></div><button class="btn btn-sm">刷新</button></div>
        </div>

        <div v-else-if="active === 'runtime'" class="set-section">
          <div class="set-head"><span class="set-num">02</span><h2 class="set-title">Agent 运行时</h2></div>
          <div v-for="r in [['DSH', '0.2.2', '可用'], ['Codex', '0.4.1', '可用'], ['Claude Code', '—', '未安装'], ['Pi', '—', '版本不支持']]" :key="r[0]" class="def-row">
            <div><div class="def-k">{{ r[0] }}</div><div class="def-d">版本 {{ r[1] }}</div></div>
            <span class="tag">{{ r[2] }}</span>
          </div>
        </div>

        <div v-else-if="active === 'agents'" class="set-section">
          <div class="set-head"><span class="set-num">03</span><h2 class="set-title">Agents</h2></div>
          <p class="set-desc">所有 leader / niuma 的状态、runtime 和数据目录。</p>
          <div v-for="l in props.leaders" :key="l.id" class="def-row">
            <div class="agent-row"><span class="avatar">{{ l.name.slice(0, 1) }}</span><div><div class="def-k">{{ l.name }} <span class="tag">leader</span></div><div class="def-d">{{ l.runtime }} · ~/.agent-groups/agents/{{ l.id }}</div></div></div>
            <span class="tag">{{ l.status }}</span>
          </div>
          <div v-for="n in niuma" :key="n.name" class="def-row">
            <div class="agent-row"><span class="avatar">{{ n.name.slice(0, 1) }}</span><div><div class="def-k">{{ n.name }} <span class="tag">niuma · {{ n.role }}</span></div><div class="def-d">{{ n.runtime }} · {{ n.path }}</div></div></div>
            <span class="tag">{{ n.status }}</span>
          </div>
        </div>

        <div v-else-if="active === 'appearance'" class="set-section">
          <div class="set-head"><span class="set-num">04</span><h2 class="set-title">外观</h2></div>
          <div class="def-row"><div><div class="def-k">暗色模式</div><div class="def-d">跟随此方向切换纸面与墨色。</div></div><button class="switch"></button></div>
          <div class="def-row"><div><div class="def-k">语言</div><div class="def-d">中文 / English</div></div><select class="select" style="width:120px"><option>中文</option><option>English</option></select></div>
        </div>

        <div v-else-if="active === 'data'" class="set-section">
          <div class="set-head"><span class="set-num">05</span><h2 class="set-title">数据</h2></div>
          <div class="def-row"><div><div class="def-k">数据目录</div><div class="def-d">~/.agent-groups</div></div></div>
          <div class="def-row"><div><div class="def-k">数据版本管理</div><div class="def-d">平台可选托管 git；关闭也能正常使用。</div></div><button class="switch"></button></div>
        </div>

        <div v-else class="set-section">
          <div class="set-head"><span class="set-num">06</span><h2 class="set-title">关于</h2></div>
          <div class="def-row"><div><div class="def-k">Agent Groups</div><div class="def-d">MIT · 开源自托管</div></div><span class="mono small muted">v0.1</span></div>
        </div>
      </div>
    </div>
  </section>
</template>
