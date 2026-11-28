#!/usr/bin/env node
// 把白板源 HTML 以 base64 内联进主原型，产出真正单文件 index.html。
// 用法：node scripts/bundle-ui-prototype.mjs
import fs from 'node:fs'
import path from 'node:path'

const root = process.cwd()
const mainPath = path.join(root, 'product/ui-design/prototype/index.html')
const boardPath = path.join(root, 'product/ui-design/whiteboard/index.html')
const b64 = fs.readFileSync(boardPath).toString('base64')
let html = fs.readFileSync(mainPath, 'utf8')
const openTag = '<script type="text/plain" id="whiteboard-b64">'
const closeTag = '</script>'
const start = html.indexOf(openTag)
if (start === -1) {
  const app = html.indexOf('<script>\n/* Agent Groups')
  if (app === -1) throw new Error('main app script not found')
  html = html.slice(0, app) + `${openTag}${b64}${closeTag}\n` + html.slice(app)
} else {
  const end = html.indexOf(closeTag, start + openTag.length)
  if (end === -1) throw new Error('whiteboard payload not closed')
  html = html.slice(0, start) + `${openTag}${b64}${closeTag}` + html.slice(end + closeTag.length)
}
fs.writeFileSync(mainPath, html)
console.log(`bundled ${mainPath} (${(Buffer.byteLength(html) / 1024 / 1024).toFixed(2)} MB)`)
