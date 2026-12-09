// One JSON frame per line over the unix socket (protocol 1).
//
// Frames are plain objects with a string `type`. This module only owns the
// wire encoding/decoding; frame shapes live in ../README.md and host-bridge.js.

/**
 * Encode one frame as a newline-terminated JSON string.
 * @param {object} frame
 * @returns {string}
 */
export function encodeFrame(frame) {
  return `${JSON.stringify(frame)}\n`
}

/**
 * Incremental newline-delimited JSON decoder.
 * @param {object} options
 * @param {(frame: object) => void} options.onFrame Called for every valid frame.
 * @param {(problem: {code: string, message: string, raw?: string}) => void} [options.onBadLine]
 * @param {number} [options.maxFrameBytes]
 * @returns {{push(chunk: string): void, reset(): void, get pendingBytes(): number}}
 */
export function createLineDecoder({ onFrame, onBadLine, maxFrameBytes = 8 * 1024 * 1024 }) {
  let buffer = ''
  const report = (problem) => {
    try {
      onBadLine?.(problem)
    } catch {
      /* diagnostics must not break the socket */
    }
  }
  return {
    push(chunk) {
      buffer += chunk
      if (Buffer.byteLength(buffer, 'utf8') > maxFrameBytes) {
        report({ code: 'FRAME_TOO_LARGE', message: `JSONL 帧超过 ${maxFrameBytes} 字节，连接将被重置` })
        buffer = ''
        return
      }
      let index = buffer.indexOf('\n')
      while (index >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (line) {
          let frame
          try {
            frame = JSON.parse(line)
          } catch (error) {
            report({ code: 'BAD_JSON', message: String(error?.message ?? error), raw: line.slice(0, 300) })
            index = buffer.indexOf('\n')
            continue
          }
          if (!frame || typeof frame !== 'object' || Array.isArray(frame) || typeof frame.type !== 'string') {
            report({ code: 'BAD_FRAME', message: '帧必须是带字符串 type 的 JSON object', raw: line.slice(0, 300) })
          } else {
            try {
              onFrame(frame)
            } catch (error) {
              report({ code: 'FRAME_HANDLER_FAILED', message: String(error?.message ?? error) })
            }
          }
        }
        index = buffer.indexOf('\n')
      }
    },
    reset() {
      buffer = ''
    },
    get pendingBytes() {
      return Buffer.byteLength(buffer, 'utf8')
    },
  }
}

/**
 * Normalize an unknown thrown value into a structured error shape used in frames.
 * @param {unknown} error
 * @param {string} [fallbackCode]
 * @returns {{code: string, message: string, retryable?: boolean}}
 */
export function describeError(error, fallbackCode = 'ERROR') {
  const shape = { code: fallbackCode, message: '未知错误' }
  if (error === null || error === undefined) return shape
  if (typeof error === 'object') {
    const value = /** @type {Record<string, unknown>} */ (error)
    if (typeof value.code === 'string' && value.code) shape.code = value.code
    else if (typeof value.name === 'string' && value.name && value.name !== 'Error') shape.code = value.name
    if (typeof value.message === 'string' && value.message) shape.message = value.message
    if (typeof value.retryable === 'boolean') shape.retryable = value.retryable
  } else {
    shape.message = String(error)
  }
  return shape
}
