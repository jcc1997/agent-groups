import fs from 'node:fs'
import path from 'node:path'

const styleDir = 'src/styles'
const props = /\b(padding|padding-top|padding-right|padding-bottom|padding-left|margin|margin-top|margin-right|margin-bottom|margin-left|gap|row-gap|column-gap)\s*:\s*([^;]+);/g
const raw = []
for (const file of fs.readdirSync(styleDir).filter((f) => f.endsWith('.css') && f !== 'tokens.css')) {
  const text = fs.readFileSync(path.join(styleDir, file), 'utf8')
  for (const match of text.matchAll(props)) {
    for (const px of match[2].matchAll(/(?<![\w.-])(\d+(?:\.\d+)?)px/g)) {
      if (Number(px[1]) !== 0) raw.push(`${file}: ${match[1]}: ${match[2].trim()}`)
    }
  }
}
for (const file of fs.readdirSync('src/components', { recursive: true })) {
  if (!String(file).endsWith('.vue')) continue
  const text = fs.readFileSync(path.join('src/components', file), 'utf8')
  for (const match of text.matchAll(/style="([^"]*)"/g)) {
    if (/\b(padding|margin|gap)[^:]*:\s*[^";]*\d+px/.test(match[1])) raw.push(`components/${file}: inline style: ${match[1]}`)
  }
}
const tokenText = fs.readFileSync(path.join(styleDir, 'tokens.css'), 'utf8')
const defined = new Set([...tokenText.matchAll(/(--space-[a-z0-9-]+)\s*:/g)].map((m) => m[1]))
const referenced = new Set()
for (const file of fs.readdirSync(styleDir).filter((f) => f.endsWith('.css'))) {
  const text = fs.readFileSync(path.join(styleDir, file), 'utf8')
  for (const match of text.matchAll(/var\((--space-[a-z0-9-]+)\)/g)) referenced.add(match[1])
}
const undefinedTokens = [...referenced].filter((token) => !defined.has(token))
if (raw.length || undefinedTokens.length) {
  if (raw.length) {
    console.error(`Spacing audit failed: ${raw.length} raw spacing value(s). Use tokens.css.`)
    for (const row of raw.slice(0, 40)) console.error(`  ${row}`)
  }
  if (undefinedTokens.length) console.error(`Undefined spacing tokens: ${undefinedTokens.join(', ')}`)
  process.exit(1)
}
console.log('Spacing audit passed: no raw px in padding/margin/gap; all tokens defined.')
