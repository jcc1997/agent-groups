// 最小前端：验证嵌入静态资源 + API + SSE 可用。
async function loadHealth() {
  try {
    const res = await fetch('/api/health')
    const body = await res.json()
    document.getElementById('health').textContent = body.ok ? 'healthy' : 'unhealthy'
  } catch (error) {
    document.getElementById('health').textContent = `error: ${error.message}`
  }
}

function appendMessage(id) {
  const item = document.createElement('li')
  item.textContent = `message #${id}`
  document.getElementById('messages').appendChild(item)
}

function connectEvents() {
  const source = new EventSource('/api/events')
  source.onopen = () => appendMessage('connected')
  source.onmessage = (event) => {
    try { appendMessage(JSON.parse(event.data).id) } catch { /* ignore */ }
  }
}

loadHealth()
connectEvents()
