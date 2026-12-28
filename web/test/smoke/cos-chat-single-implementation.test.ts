import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const componentsDir = resolve(process.cwd(), 'src/components')
const srcDir = resolve(process.cwd(), 'src')

function read(path: string): string {
  return readFileSync(path, 'utf8')
}

function vueFiles(dir: string): string[] {
  const out: string[] = []
  for (const name of readdirSync(dir)) {
    const full = join(dir, name)
    if (statSync(full).isDirectory()) out.push(...vueFiles(full))
    else if (name.endsWith('.vue')) out.push(full)
  }
  return out
}

/**
 * C2 architecture guard: the Boss conversation has one implementation, used by
 * the always-mounted CoSChat; there is no dead Boss room page or forwarding
 * test wrapper to mount instead.
 */
describe('CoS Chat single conversation implementation (C2)', () => {
  it('removes the unreachable DesktopCoSPage and test-only BossRoom components', () => {
    expect(existsSync(join(componentsDir, 'leader/DesktopCoSPage.vue'))).toBe(false)
    expect(existsSync(join(componentsDir, 'BossRoom.vue'))).toBe(false)
    expect(existsSync(join(componentsDir, 'BossConversation.vue'))).toBe(true)

    const routeContent = read(join(componentsDir, 'RouteContent.vue'))
    expect(routeContent).not.toContain('DesktopCoSPage')
    expect(routeContent).not.toMatch(/name\s*===\s*['"]cos['"]/)

    const router = read(join(srcDir, 'router.ts'))
    expect(router).not.toMatch(/case\s+['"]cos['"]/)
    expect(read(join(srcDir, 'types.ts'))).not.toContain("{ name: 'cos' }")
  })

  it('keeps CoSChat as the only shell composing the single BossConversation content', () => {
    const chat = read(join(componentsDir, 'CoSChat.vue'))
    expect(chat).toContain("from './BossConversation.vue'")
    expect(chat).toMatch(/<BossConversation[\s>]/s)
    // Conversation responsibilities live in BossConversation, not duplicated here.
    expect(chat).not.toContain('useRoomDraft')
    expect(chat).not.toContain('useChatScroll')
    expect(chat).not.toContain('buildMessageStream')
    expect(chat).not.toContain('MessageBubble')

    const conversation = read(join(componentsDir, 'BossConversation.vue'))
    expect(conversation).toContain('useRoomDraft')
    expect(conversation).toContain('useChatScroll')
    expect(conversation).toContain('buildMessageStream')
    expect(conversation).toContain('data-testid="new-messages-divider"')
    expect(conversation).toContain('MessageBubble')
    expect(conversation).toContain('Composer')

    // No component besides the CoSChat shell instantiates useBossRoom.
    const bossRoomUsers = vueFiles(componentsDir).filter((file) => read(file).includes('useBossRoom'))
    expect(bossRoomUsers.map((file) => file.slice(componentsDir.length + 1))).toEqual(['CoSChat.vue'])
  })
})
