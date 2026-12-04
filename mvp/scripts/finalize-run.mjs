// 一条命令收尾：capture -> raw/ -> transcript.txt（可选 report.md）
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'

const args = process.argv.slice(2)
const argOf = (name) => {
  const index = args.indexOf(name)
  return index >= 0 ? args[index + 1] : undefined
}
const home = argOf('--home')
const runId = argOf('--run-id')
if (!home || !runId) {
  console.error('用法：finalize-run.mjs --home <AG_HOME> --run-id <runId> [--report]')
  process.exit(2)
}
const root = path.resolve(import.meta.dirname, '..')
const node = process.execPath
const run = (script, extra) => {
  console.log(`[finalize] ${path.basename(script)} ${extra.join(' ')}`)
  execFileSync(node, [path.join(root, 'scripts', script), ...extra], { cwd: root, stdio: 'inherit' })
}
run('capture-run.mjs', ['--home', path.resolve(home), '--run-id', runId, '--force'])
const runDir = path.join(root, 'runs', runId)
if (!fs.existsSync(runDir)) throw new Error(`capture 未产出 ${runDir}`)
run('export-raw-run.mjs', [runDir])
run('render-raw-transcript.mjs', [runDir])
if (args.includes('--report')) run('render-run.mjs', [runDir])
console.log(`[finalize] 完成：${path.join(runDir, 'transcript.txt')}`)
