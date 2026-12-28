// Offline fallback action (external for the Hub CSP script-src 'self').
document.getElementById('offline-retry')?.addEventListener('click', () => {
  location.reload()
})
