// Apply the saved theme before first paint so the boot fallback matches.
// Kept as an external file so the Hub CSP can stay script-src 'self'.
try {
  var stored = localStorage.getItem('ag.theme')
  var dark =
    stored === 'dark' ||
    (stored !== 'light' &&
      window.matchMedia &&
      window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.dataset.theme = dark ? 'dark' : 'light'
} catch (_) {}
