// Generates the PWA install icons from the Agent Groups brand mark.
//
// No image toolchain is required: the mark is a few geometric shapes, so this
// script rasterizes them (4x supersampling) and writes plain PNGs with zlib.
// Run from web/: `node scripts/generate-pwa-icons.mjs`.
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { deflateSync } from 'node:zlib'

const here = path.dirname(fileURLToPath(import.meta.url))
const outDir = path.resolve(here, '../public/icons')

const COPPER = [160, 78, 44]
const PAPER = [248, 246, 241]

const CRC_TABLE = (() => {
  const table = new Uint32Array(256)
  for (let n = 0; n < 256; n += 1) {
    let c = n
    for (let k = 0; k < 8; k += 1) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    table[n] = c >>> 0
  }
  return table
})()

function crc32(buffer) {
  let crc = 0xffffffff
  for (const byte of buffer) crc = CRC_TABLE[(crc ^ byte) & 0xff] ^ (crc >>> 8)
  return (crc ^ 0xffffffff) >>> 0
}

function chunk(type, data) {
  const length = Buffer.alloc(4)
  length.writeUInt32BE(data.length)
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data])
  const crc = Buffer.alloc(4)
  crc.writeUInt32BE(crc32(body))
  return Buffer.concat([length, body, crc])
}

function encodePng(size, pixels) {
  const header = Buffer.alloc(13)
  header.writeUInt32BE(size, 0)
  header.writeUInt32BE(size, 4)
  header[8] = 8 // bit depth
  header[9] = 6 // RGBA
  const raw = Buffer.alloc(size * (size * 4 + 1))
  for (let y = 0; y < size; y += 1) {
    const row = y * (size * 4 + 1)
    raw[row] = 0 // no filter
    pixels.copy(raw, row + 1, y * size * 4, (y + 1) * size * 4)
  }
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(raw, { level: 9 })),
    chunk('IEND', Buffer.alloc(0)),
  ])
}

function roundedSquare(x, y, size, radius) {
  const left = radius
  const right = size - radius
  const top = radius
  const bottom = size - radius
  if (x >= left && x <= right) return y >= 0 && y <= size
  if (y >= top && y <= bottom) return x >= 0 && x <= size
  const cx = x < left ? left : right
  const cy = y < top ? top : bottom
  return (x - cx) ** 2 + (y - cy) ** 2 <= radius ** 2
}

function circle(x, y, cx, cy, r) {
  return (x - cx) ** 2 + (y - cy) ** 2 <= r ** 2
}

/** Bracket: a vertical stem with two short caps, like the boot mark. */
function bracket(x, y, x0, y0, y1, cap, thickness) {
  const stem = Math.abs(x - x0) <= thickness / 2 && y >= y0 && y <= y1
  const topCap = Math.abs(y - y0) <= thickness / 2 && x >= x0 - cap && x <= x0 + cap
  const bottomCap = Math.abs(y - y1) <= thickness / 2 && x >= x0 - cap && x <= x0 + cap
  return stem || topCap || bottomCap
}

function sample(x, y, size, maskable) {
  // Coordinates are expressed in the 28x28 brand viewBox.
  const scale = size / 28
  const bx = x / scale
  const by = y / scale
  const radius = maskable ? 0 : size * 0.22
  if (!maskable && !roundedSquare(x, y, size, radius)) return null
  // Maskable icons keep the mark inside the central safe zone.
  const markScale = maskable ? 0.72 : 1
  const mx = 14 + (bx - 14) / markScale
  const my = 14 + (by - 14) / markScale
  const thickness = 1.5
  const cap = 2.2
  const bracketLeft = bracket(mx, my, 6.2, 5.5, 22.5, cap, thickness)
  const bracketRight = bracket(mx, my, 21.8, 5.5, 22.5, cap, thickness)
  const dots = circle(mx, my, 10.8, 14, 1.25) || circle(mx, my, 14, 14, 1.6) || circle(mx, my, 17.2, 14, 1.25)
  return bracketLeft || bracketRight || dots ? PAPER : COPPER
}

function render(size, maskable = false) {
  const pixels = Buffer.alloc(size * size * 4)
  const samples = 4
  for (let y = 0; y < size; y += 1) {
    for (let x = 0; x < size; x += 1) {
      let r = 0
      let g = 0
      let b = 0
      let hits = 0
      for (let sy = 0; sy < samples; sy += 1) {
        for (let sx = 0; sx < samples; sx += 1) {
          const color = sample(x + (sx + 0.5) / samples, y + (sy + 0.5) / samples, size, maskable)
          if (!color) continue
          r += color[0]
          g += color[1]
          b += color[2]
          hits += 1
        }
      }
      const offset = (y * size + x) * 4
      if (!hits) continue
      pixels[offset] = Math.round(r / hits)
      pixels[offset + 1] = Math.round(g / hits)
      pixels[offset + 2] = Math.round(b / hits)
      pixels[offset + 3] = Math.round((hits / (samples * samples)) * 255)
    }
  }
  return encodePng(size, pixels)
}

fs.mkdirSync(outDir, { recursive: true })
const outputs = [
  ['icon-192.png', render(192)],
  ['icon-512.png', render(512)],
  ['icon-maskable-512.png', render(512, true)],
]
for (const [name, bytes] of outputs) {
  fs.writeFileSync(path.join(outDir, name), bytes)
  console.log(`wrote ${path.join('public/icons', name)} (${bytes.length} bytes)`)
}
