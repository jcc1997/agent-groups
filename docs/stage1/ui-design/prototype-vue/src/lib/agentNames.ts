// Agent naming: a random adjective + person name (e.g. "brave-alice" /
// "Brave Alice"). Mirrors the Go word bank in internal/platform/names; the
// secretary defaults to "Old Humpy", which is also a member of this bank.
const ADJECTIVES = [
  'able', 'bold', 'brave', 'bright', 'calm', 'careful', 'cheerful', 'clever',
  'cool', 'curious', 'dapper', 'dear', 'decent', 'eager', 'fair', 'fancy',
  'fast', 'fine', 'frank', 'friendly', 'funny', 'gentle', 'glad', 'grand',
  'happy', 'honest', 'humble', 'jolly', 'keen', 'kind', 'lively', 'lucky',
  'mellow', 'merry', 'neat', 'nice', 'noble', 'old', 'patient', 'plain',
  'polite', 'precise', 'proud', 'quick', 'quiet', 'quirky', 'rapid', 'ready',
  'safe', 'sharp', 'silly', 'smart', 'solid', 'steady', 'sunny', 'swift',
  'tidy', 'thoughtful', 'upbeat', 'vivid', 'warm', 'wise', 'witty', 'young',
]

const PERSON_NAMES = [
  'alice', 'amelia', 'arthur', 'ava', 'ben', 'bella', 'carol', 'charlie',
  'clara', 'daniel', 'david', 'diana', 'edward', 'ella', 'emma', 'ethan',
  'eva', 'felix', 'fiona', 'frank', 'george', 'grace', 'hana', 'harry',
  'hazel', 'henry', 'hugo', 'humpy', 'iris', 'jack', 'james', 'jane',
  'jason', 'julia', 'kai', 'kate', 'kevin', 'laura', 'leo', 'liam',
  'lily', 'lucas', 'lucy', 'maria', 'mason', 'mia', 'nina', 'noah',
  'nora', 'oliver', 'olivia', 'oscar', 'owen', 'paul', 'peter', 'rose',
  'ruby', 'ryan', 'sam', 'sara', 'sophie', 'stella', 'thomas', 'victor',
  'violet', 'william', 'zoe',
]

export const DEFAULT_SECRETARY_NAME = 'Old Humpy'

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
    const personName = PERSON_NAMES[Math.floor(Math.random() * PERSON_NAMES.length)]
    slug = `${adjective}-${personName}`
    if (slug !== previous) break
  }
  return { slug, name: displayName(slug) }
}
