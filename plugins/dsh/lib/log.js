// Structured diagnostics for the plugin.
//
// The hub captures the Host's stdout/stderr into <agentDir>/host.log, so the
// logger keeps console output short and puts the full record into an optional
// JSONL file (AG_PLUGIN_LOG). Secrets (token / sk-* keys) are never logged:
// callers must not pass them, and strings are redacted defensively.
import fs from 'node:fs'
import path from 'node:path'

const SECRET_PATTERNS = [
  /\bsk-[A-Za-z0-9_-]{8,}\b/g,
  /("?(?:token|secret|password|api_?key)"?\s*[:=]\s*"?)([^"\s,}]+)/gi,
]

/** @param {string} value @returns {string} */
export function redact(value) {
  let output = String(value ?? '')
  for (const pattern of SECRET_PATTERNS) output = output.replace(pattern, '$1<redacted>')
  return output
}

/**
 * @param {object} options
 * @param {string} options.pluginName
 * @param {string} [options.logFile] Optional JSONL diagnostics file.
 * @param {boolean} [options.quiet] Suppress informational console lines.
 */
export function createLogger({ pluginName, logFile = '', quiet = false }) {
  let fileChecked = false
  let fileUsable = false

  const writeFile = (record) => {
    if (!logFile) return
    if (!fileChecked) {
      fileChecked = true
      try {
        fs.mkdirSync(path.dirname(logFile), { recursive: true, mode: 0o700 })
        fs.appendFileSync(logFile, '', { mode: 0o600 })
        fileUsable = true
      } catch {
        fileUsable = false
      }
    }
    if (!fileUsable) return
    try {
      fs.appendFileSync(logFile, `${JSON.stringify(record)}\n`, { mode: 0o600 })
    } catch {
      fileUsable = false
    }
  }

  const record = (level, message, data) => {
    const entry = {
      ts: new Date().toISOString(),
      pid: process.pid,
      plugin: pluginName,
      level,
      message: redact(message),
      ...(data && typeof data === 'object' ? { data } : {}),
    }
    writeFile(entry)
    return entry
  }

  const say = (line) => {
    if (quiet) return
    console.log(`[${pluginName}] ${redact(line)}`)
  }

  return {
    info(message, data) {
      record('info', message, data)
      say(message)
    },
    warn(message, data) {
      record('warn', message, data)
      console.error(`[${pluginName}] WARN ${redact(message)}`)
    },
    error(message, data) {
      record('error', message, data)
      console.error(`[${pluginName}] ERROR ${redact(message)}`)
    },
    debug(message, data) {
      record('debug', message, data)
    },
  }
}
