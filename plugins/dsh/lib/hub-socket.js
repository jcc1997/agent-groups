// Thin unix-socket wrapper for the hub channel: connect, encode/decode JSONL,
// report opens/closes/errors. Reconnect policy and handshake state live in
// host-bridge.js so they can be tested independently of net internals.
import net from 'node:net'
import { createLineDecoder, encodeFrame } from './frames.js'

export class HubSocket {
  /**
   * @param {object} options
   * @param {string} options.socketPath
   * @param {(frame: object) => void} options.onFrame
   * @param {() => void} options.onOpen
   * @param {() => void} options.onClose
   * @param {(error: Error) => void} [options.onError]
   * @param {(problem: object) => void} [options.onBadLine]
   * @param {number} [options.maxFrameBytes]
   */
  constructor({ socketPath, onFrame, onOpen, onClose, onError, onBadLine, maxFrameBytes }) {
    this.socketPath = socketPath
    this.onFrame = onFrame
    this.onOpen = onOpen
    this.onClose = onClose
    this.onError = onError
    this.onBadLine = onBadLine
    this.maxFrameBytes = maxFrameBytes
    /** @type {net.Socket | null} */
    this.socket = null
    this.opened = false
    this.decoder = createLineDecoder({
      onFrame: (frame) => this.onFrame(frame),
      onBadLine: (problem) => this.onBadLine?.(problem),
      maxFrameBytes,
    })
  }

  connect() {
    if (this.socket) return
    const socket = net.createConnection({ path: this.socketPath })
    this.socket = socket
    socket.setEncoding('utf8')
    socket.setNoDelay(true)
    socket.once('connect', () => {
      if (this.socket !== socket) return
      this.opened = true
      this.onOpen()
    })
    socket.on('data', (chunk) => {
      if (this.socket !== socket) return
      this.decoder.push(chunk)
    })
    socket.on('error', (error) => {
      if (this.socket !== socket) return
      this.onError?.(error)
    })
    socket.on('close', () => {
      if (this.socket !== socket) return
      this.socket = null
      this.opened = false
      this.decoder.reset()
      this.onClose()
    })
  }

  /**
   * @param {object} frame
   * @returns {boolean} false when the socket is not connected or the write failed.
   */
  send(frame) {
    const socket = this.socket
    if (!socket || !this.opened) return false
    try {
      socket.write(encodeFrame(frame))
      return true
    } catch (error) {
      this.onError?.(error instanceof Error ? error : new Error(String(error)))
      return false
    }
  }

  get connected() {
    return this.socket !== null && this.opened
  }

  /** Hard close: used for handshake timeout / fatal errors / disposal. */
  destroy() {
    const socket = this.socket
    this.socket = null
    this.opened = false
    this.decoder.reset()
    if (!socket) return
    try {
      socket.removeAllListeners()
      socket.destroy()
    } catch {
      /* ignore */
    }
  }
}
