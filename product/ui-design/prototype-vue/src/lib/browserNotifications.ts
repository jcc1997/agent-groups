export type NotificationPermissionState = 'unsupported' | NotificationPermission

export function getNotificationPermission(): NotificationPermissionState {
  return typeof Notification === 'undefined' ? 'unsupported' : Notification.permission
}

export async function requestNotificationPermission(): Promise<NotificationPermissionState> {
  if (typeof Notification === 'undefined') return 'unsupported'
  if (Notification.permission === 'granted') return 'granted'
  return Notification.requestPermission()
}

export function notifyNewMessage(options: { title: string; body: string; path: string }) {
  if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return
  try {
    const notification = new Notification(options.title, {
      body: options.body,
      tag: options.path,
    })
    notification.onclick = () => {
      window.focus()
      if (location.hash !== options.path) location.hash = options.path
      notification.close()
    }
  } catch {
    // Browsers can still reject notifications without a user gesture; the
    // permission row in Settings shows the current state.
  }
}
