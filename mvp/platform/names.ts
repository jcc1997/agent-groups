// 平台内置 agent 英文代号生成器：用 compadre 包生成「形容词-名词」形式的名字。
import { createRequire } from 'node:module'

const require = createRequire(import.meta.url)

interface CompadreInstance {
  generate(): string
}

interface CompadreConstructor {
  new (config?: { glue?: string; unique?: boolean }): CompadreInstance
}

const Compadre = require('compadre') as CompadreConstructor

export interface NameGenerator {
  next(): string
}

export function createNameGenerator(taken: () => Iterable<string> = () => []): NameGenerator {
  const generator = new Compadre({ glue: '-', unique: true })
  return {
    next(): string {
      const used = new Set([...taken()].map((name) => name.toLowerCase()))
      for (let attempt = 0; attempt < 200; attempt += 1) {
        const candidate = generator.generate()
        if (!used.has(candidate.toLowerCase())) return candidate
      }
      return `agent-${Date.now().toString(36)}`
    },
  }
}
