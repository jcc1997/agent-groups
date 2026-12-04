<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import ChatPage from './pages/ChatPage.vue'
import TodosPage from './pages/TodosPage.vue'
import { goToPage, syncPageFromHash, usePage } from './navigation.ts'

const { page } = usePage()

type HubState = 'checking' | 'online' | 'offline'
const hub = ref<HubState>('checking')
const hubLabel: Record<HubState, string> = {
  checking: 'hub 检测中',
  online: 'hub 在线',
  offline: 'hub 离线',
}

async function checkHub(): Promise<void> {
  try {
    const response = await fetch('/api/health', { signal: AbortSignal.timeout(1500) })
    const body = (await response.json()) as { ok?: boolean }
    hub.value = response.ok && body.ok === true ? 'online' : 'offline'
  } catch {
    hub.value = 'offline'
  }
}

function onHashChange(): void {
  syncPageFromHash()
}

onMounted(() => {
  window.addEventListener('hashchange', onHashChange)
  void checkHub()
})

onBeforeUnmount(() => {
  window.removeEventListener('hashchange', onHashChange)
})
</script>

<template>
  <div class="shell">
    <aside class="sidebar">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">AG</span>
        <span class="brand-copy">
          <strong>Agent Groups</strong>
          <small>待办 · 直聊</small>
        </span>
      </div>

      <nav class="nav" aria-label="主导航">
        <button
          class="nav-item"
          :class="{ active: page === 'todos' }"
          data-page="todos"
          type="button"
          @click="goToPage('todos')"
        >
          <span class="nav-label">待办</span>
          <span class="nav-hint">需要你拍板</span>
        </button>
        <button
          class="nav-item"
          :class="{ active: page === 'chat' }"
          data-page="chat"
          type="button"
          @click="goToPage('chat')"
        >
          <span class="nav-label">直聊</span>
          <span class="nav-hint">按 leader 分</span>
        </button>
      </nav>

      <div class="sidebar-foot">
        <div class="hub-line">
          <span class="hub-dot" :class="hub"></span>
          <span>{{ hubLabel[hub] }}</span>
        </div>
        <p class="scope">待办 / 直聊 · rooms API</p>
      </div>
    </aside>

    <main class="main">
      <TodosPage v-if="page === 'todos'" />
      <ChatPage v-else />
    </main>
  </div>
</template>

<style scoped>
.shell {
  display: grid;
  grid-template-columns: 228px minmax(0, 1fr);
  height: 100vh;
  overflow: hidden;
}

.sidebar {
  display: flex;
  flex-direction: column;
  min-height: 0;
  padding: 22px 14px 18px;
  border-right: 1px solid var(--line);
  background: rgb(255 255 255 / 72%);
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 8px 20px;
}

.brand-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 33px;
  height: 33px;
  border-radius: 9px;
  background: linear-gradient(145deg, #315fdf, #1d3e9c);
  box-shadow: 0 3px 8px rgb(36 71 165 / 24%);
  color: #fff;
  font-size: 10.5px;
  font-weight: 750;
  letter-spacing: 0.02em;
}

.brand-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.brand-copy strong {
  font-size: 12.5px;
  font-weight: 680;
  letter-spacing: -0.01em;
}

.brand-copy small {
  color: var(--muted);
  font-size: 10px;
  letter-spacing: 0.04em;
}

.nav {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.nav-item {
  display: flex;
  flex-direction: column;
  gap: 3px;
  width: 100%;
  padding: 9px 11px;
  border: 1px solid transparent;
  border-radius: 10px;
  background: transparent;
  color: var(--ink-soft);
  text-align: left;
  transition: background 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.nav-item:hover {
  background: rgb(255 255 255 / 85%);
  color: var(--ink);
}

.nav-item.active {
  border-color: #dfe7fb;
  background: var(--brand-soft);
  color: var(--brand-strong);
}

.nav-label {
  font-size: 13px;
  font-weight: 620;
  letter-spacing: 0.01em;
}

.nav-hint {
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.3;
}

.nav-item.active .nav-hint {
  color: #6b82bd;
}

.sidebar-foot {
  display: flex;
  flex-direction: column;
  gap: 7px;
  margin-top: auto;
  padding: 14px 9px 0;
  border-top: 1px solid var(--line);
}

.hub-line {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--muted);
  font-size: 10.5px;
}

.hub-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #c1c7d2;
}

.hub-dot.online {
  background: #22a06b;
  box-shadow: 0 0 0 3px rgb(34 160 107 / 10%);
}

.hub-dot.offline {
  background: #c1c7d2;
}

.scope {
  color: #a3aab7;
  font-size: 10px;
  letter-spacing: 0.03em;
}

.main {
  min-width: 0;
  height: 100vh;
  overflow-y: auto;
  padding: 26px 30px 36px;
  background:
    radial-gradient(900px 420px at 100% -8%, rgb(224 233 255 / 60%), transparent 65%),
    var(--bg);
}

@media (max-width: 760px) {
  .shell {
    display: block;
    height: auto;
    min-height: 100vh;
    overflow: visible;
  }

  .sidebar {
    position: fixed;
    right: 0;
    bottom: 0;
    left: 0;
    z-index: 20;
    flex-direction: row;
    align-items: center;
    min-height: 62px;
    padding: 8px 14px calc(8px + env(safe-area-inset-bottom));
    border-top: 1px solid var(--line);
    border-right: 0;
    background: rgb(255 255 255 / 94%);
    backdrop-filter: blur(12px);
  }

  .brand,
  .sidebar-foot {
    display: none;
  }

  .nav {
    flex: 1;
    flex-direction: row;
    gap: 8px;
  }

  .nav-item {
    flex: 1;
    align-items: center;
    padding: 7px 10px;
    text-align: center;
  }

  .nav-hint {
    display: none;
  }

  .main {
    height: auto;
    min-height: 100vh;
    overflow: visible;
    padding: 20px 16px calc(82px + env(safe-area-inset-bottom));
  }
}
</style>
