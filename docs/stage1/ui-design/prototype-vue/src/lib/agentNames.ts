// 原型用的 agent 命名生成器：与产品一致使用「形容词-名词」slug，
// 展示名做 title-case（brave-otter → Brave Otter）。
// 产品后端会复用 MVP compadre 的完整词表；原型只保留足够展示的样本。
const ADJECTIVES = [
  'able', 'brave', 'calm', 'clever', 'cool', 'eager', 'fair', 'gentle',
  'happy', 'honest', 'kind', 'lively', 'lucky', 'mellow', 'nice', 'noble',
  'proud', 'quick', 'quiet', 'rapid', 'ready', 'safe', 'sharp', 'silly',
  'smart', 'solid', 'steady', 'sunny', 'swift', 'tidy', 'warm', 'wise',
]

const NOUNS = [
  'otter', 'panda', 'cub', 'falcon', 'fox', 'heron', 'koala', 'lemur',
  'lynx', 'marten', 'mole', 'moose', 'orca', 'osprey', 'owl', 'puma',
  'quail', 'rabbit', 'raven', 'seal', 'shark', 'sparrow', 'tiger', 'turtle',
  'walrus', 'whale', 'wolf', 'wren', 'yak', 'zebra', 'badger', 'beaver',
]

export interface AgentName {
  slug: string
  name: string
}

export function displayName(slug: string): string {
  return slug
    .split('-')
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ')
}

export function generateAgentName(previous = ''): AgentName {
  let slug = ''
  for (let attempt = 0; attempt < 20; attempt += 1) {
    const adjective = ADJECTIVES[Math.floor(Math.random() * ADJECTIVES.length)]
    const noun = NOUNS[Math.floor(Math.random() * NOUNS.length)]
    slug = `${adjective}-${noun}`
    if (slug !== previous) break
  }
  return { slug, name: displayName(slug) }
}
