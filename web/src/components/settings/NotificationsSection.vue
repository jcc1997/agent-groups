<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  readNotificationPermission,
  readNotificationsEnabled,
  requestBrowserNotificationPermission,
  showBrowserNotification,
  writeNotificationsEnabled,
  type BrowserNotificationPermission,
} from '../../lib/settingsView'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import ListRow from '../ui/ListRow.vue'
import Switch from '../ui/Switch.vue'

/**
 * Settings → 09 通知. Real browser Notification API only: permission state is
 * read from `Notification.permission`, requested on user gesture, and the
 * switch persists a local preference (ag.notifications) that gates delivery.
 */
const ui = useUiStore()

const permission = ref<BrowserNotificationPermission>(readNotificationPermission())
const enabled = ref(readNotificationsEnabled())
const requesting = ref(false)

const permissionLabel = computed(() => {
  switch (permission.value) {
    case 'unsupported':
      return '浏览器不支持'
    case 'granted':
      return '已授权'
    case 'denied':
      return '已拒绝'
    default:
      return '未授权'
  }
})

const hint = computed(() => {
  switch (permission.value) {
    case 'unsupported':
      return '当前浏览器不支持系统通知。'
    case 'denied':
      return '已拒绝；可在浏览器站点设置中重新允许后重试。'
    case 'default':
      return '首次开启时需要授权。'
    default:
      return ''
  }
})

const switchOn = computed(() => permission.value === 'granted' && enabled.value)

function refreshPermission(): void {
  permission.value = readNotificationPermission()
}

async function requestPermission(): Promise<void> {
  if (requesting.value) return
  requesting.value = true
  try {
    const result = await requestBrowserNotificationPermission()
    permission.value = result
    if (result === 'granted') {
      ui.toast('通知权限已授权')
    } else if (result === 'denied') {
      ui.toast('通知权限已拒绝，可在浏览器站点设置中修改。', 'info')
    } else if (result === 'unsupported') {
      ui.toast('当前浏览器不支持系统通知。', 'info')
    }
  } catch {
    refreshPermission()
    ui.toast('请求通知权限失败，请重试。', 'error')
  } finally {
    requesting.value = false
  }
}

function setEnabled(next: boolean): void {
  if (next && permission.value !== 'granted') {
    void requestPermission()
    return
  }
  enabled.value = next
  writeNotificationsEnabled(next)
  if (next) {
    const shown = showBrowserNotification('Agent Groups', { body: '浏览器通知已开启。', tag: 'ag-settings' })
    if (!shown) ui.toast('发送通知失败，请检查浏览器通知权限。', 'error')
    else ui.toast('浏览器通知已开启')
  } else {
    ui.toast('浏览器通知已关闭')
  }
}

onMounted(() => {
  refreshPermission()
  window.addEventListener('focus', refreshPermission)
  document.addEventListener('visibilitychange', refreshPermission)
})

onBeforeUnmount(() => {
  window.removeEventListener('focus', refreshPermission)
  document.removeEventListener('visibilitychange', refreshPermission)
})
</script>

<template>
  <div class="notifications-section" data-testid="settings-notifications">
    <ListRow variant="setting">
      <div class="def-k">浏览器通知</div>
      <div v-if="hint" class="def-d" data-testid="settings-notifications-hint">{{ hint }}</div>
      <template #trailing>
        <div class="def-v">
          <span
            class="set-mono-sm"
            data-testid="settings-notifications-permission"
            :data-permission="permission"
          >{{ permissionLabel }}</span>
          <Button
            v-if="permission === 'default' || permission === 'denied'"
            size="sm"
            data-testid="settings-notifications-request"
            :loading="requesting"
            :on-click="requestPermission"
          >请求权限</Button>
        </div>
      </template>
    </ListRow>
    <ListRow variant="setting">
      <div class="def-k">新消息通知</div>
      <template #trailing>
        <div class="def-v">
          <Switch
            :model-value="switchOn"
            :disabled="permission !== 'granted'"
            aria-label="新消息通知"
            data-testid="settings-notifications-toggle"
            @update:model-value="setEnabled"
          />
        </div>
      </template>
    </ListRow>
  </div>
</template>

<style scoped>
.notifications-section {
  display: grid;
}
</style>
