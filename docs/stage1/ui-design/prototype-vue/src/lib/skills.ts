import { reactive, ref } from 'vue'

/** One entry in a leader's own skill repository (prototype-local, in-memory). */
export interface SkillEntry {
  id: string
  name: string
  description: string
  body: string
  creator: string
  updatedAt: string
  defaultSelected: boolean
  enabled: boolean
}

const PLATFORM_SKILLS: SkillEntry[] = [
  {
    id: 'platform-model',
    name: '平台模型',
    description: '产品是什么、平台边界与协作约定',
    body: 'Agent Groups 是单机自托管的 AI 团队平台。对外可见输出只走房间消息；平台安全边界高于任何个人配置。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: true,
    enabled: true,
  },
  {
    id: 'boss-alignment',
    name: 'boss 对齐',
    description: '对齐 boss 的目标、判断与汇报方式',
    body: '先确认目标和验收口径，再动手；汇报优先给结论、选择与风险，过程细节留在团队内部。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: true,
    enabled: true,
  },
  {
    id: 'team-delivery',
    name: '团队交付',
    description: '组织 niuma 交付、自验与验收材料',
    body: '把任务拆到可交付粒度，明确 owner 和依赖；交付前自验，并准备可复现的验收证据。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: true,
    enabled: true,
  },
  {
    id: 'task-execution',
    name: '任务执行',
    description: '拆任务、排依赖、跟踪完成',
    body: '任务必须有明确产出和完成条件；阻塞要尽早暴露，完成后更新状态并说明证据。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: true,
    enabled: true,
  },
  {
    id: 'team-roles',
    name: '团队角色',
    description: '角色模板与 niuma 分工',
    body: '按开发/QA/通用角色分工；niuma 只对 leader 负责，不直接联系 boss。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: true,
    enabled: true,
  },
  {
    id: 'git-workflow',
    name: 'Git 工作流',
    description: '分支/worktree/提交与合并习惯',
    body: '一个需求一个分支；小步提交，说明改了什么和怎么验证；不把无关改动混进同一提交。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: false,
    enabled: true,
  },
  {
    id: 'requirement-design',
    name: '需求设计',
    description: '把目标拆成可验收的需求与任务',
    body: '需求要写清目标、范围、验收标准和明确不做什么；无法验收的需求先不进入开发。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: false,
    enabled: true,
  },
  {
    id: 'review-practice',
    name: '评审实践',
    description: '自验、交叉检查与验收证据',
    body: '提交前自验；关键改动交叉检查；验收材料包含命令、结果和已知限制。',
    creator: '平台',
    updatedAt: '12-12 09:10',
    defaultSelected: false,
    enabled: true,
  },
]

/** Platform defaults are only a seed; every leader gets an independent copy. */
export const platformDefaults: SkillEntry[] = PLATFORM_SKILLS

export function clonePlatformDefaults(): SkillEntry[] {
  return PLATFORM_SKILLS.map((skill) => ({ ...skill }))
}

/** leaderId -> that leader's own skill repository. Never shared across leaders. */
export const leaderSkillRepo = reactive<Record<string, SkillEntry[]>>({
  l1: [
    ...clonePlatformDefaults(),
    {
      id: 'acceptance-evidence',
      name: '验收证据整理',
      description: '把验证步骤、命令输出和风险整理成验收材料',
      body: '## 验收标准\n\n- 每条验收标准至少对应一个证据\n- 证据要能被他人复现\n\n## 记录方式\n\n```\n命令 + 结果 + 已知限制\n```\n\n失败或限制单独列出，不混在结论里。',
      creator: '林 leader',
      updatedAt: '12-12 10:20',
      defaultSelected: false,
      enabled: true,
    },
  ],
  l2: clonePlatformDefaults(),
  l3: clonePlatformDefaults(),
})

/** The repository currently shown in Settings (per leader). */
export const activeRepoLeader = ref('l1')

export function repoFor(leaderId: string): SkillEntry[] {
  if (!leaderSkillRepo[leaderId]) leaderSkillRepo[leaderId] = clonePlatformDefaults()
  return leaderSkillRepo[leaderId]
}

/** Per-agent skill assignments. Only leader ids are stored here. */
export const agentSkills = reactive<Record<string, string[]>>({
  l1: ['platform-model', 'boss-alignment', 'team-delivery', 'task-execution', 'team-roles', 'git-workflow', 'requirement-design', 'acceptance-evidence'],
  l2: ['platform-model', 'boss-alignment', 'task-execution', 'review-practice'],
  l3: ['platform-model', 'team-delivery', 'task-execution', 'git-workflow'],
})

export interface NiumaMember {
  id: string
  leaderId: string
  name: string
  runtime: string
  role: string
  status: 'busy' | 'idle' | 'stalled'
  skills: string[]
}

export const niumaMembers = reactive<NiumaMember[]>([
  {
    id: 'n1',
    leaderId: 'l1',
    name: '阿岚',
    runtime: 'DSH',
    role: '开发',
    status: 'busy',
    skills: ['platform-model', 'team-delivery', 'task-execution', 'git-workflow'],
  },
  {
    id: 'n2',
    leaderId: 'l1',
    name: '小北',
    runtime: 'DSH',
    role: 'QA',
    status: 'idle',
    skills: ['platform-model', 'task-execution', 'review-practice'],
  },
])

export function skillById(leaderId: string, id: string): SkillEntry | undefined {
  return repoFor(leaderId).find((skill) => skill.id === id)
}

export function skillName(leaderId: string, id: string): string {
  return skillById(leaderId, id)?.name ?? id
}

export function defaultSkillIds(): string[] {
  return PLATFORM_SKILLS.filter((skill) => skill.defaultSelected && skill.enabled).map((skill) => skill.id)
}

export function addSkill(
  leaderId: string,
  input: Omit<SkillEntry, 'id' | 'updatedAt' | 'creator'> & { slug: string; creator?: string },
): SkillEntry {
  const repo = repoFor(leaderId)
  const base = input.slug.trim().toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '') || `skill-${Date.now()}`
  let id = base
  let suffix = 2
  while (repo.some((skill) => skill.id === id)) {
    id = `${base}-${suffix}`
    suffix += 1
  }
  const { slug: _slug, ...rest } = input
  const entry: SkillEntry = {
    ...rest,
    id,
    creator: input.creator || 'boss',
    updatedAt: '刚刚',
  }
  repo.push(entry)
  return entry
}

export function updateSkill(
  leaderId: string,
  id: string,
  patch: Partial<Omit<SkillEntry, 'id' | 'creator' | 'updatedAt'>>,
): void {
  const entry = skillById(leaderId, id)
  if (!entry) return
  Object.assign(entry, patch, { updatedAt: '刚刚' })
}

/** Deleting is allowed; only this leader's references are removed. */
export function deleteSkill(leaderId: string, id: string): void {
  const repo = repoFor(leaderId)
  const index = repo.findIndex((skill) => skill.id === id)
  if (index < 0) return
  repo.splice(index, 1)
  agentSkills[leaderId] = (agentSkills[leaderId] ?? []).filter((skillId) => skillId !== id)
  for (const member of niumaMembers) {
    if (member.leaderId === leaderId) {
      member.skills = member.skills.filter((skillId) => skillId !== id)
    }
  }
}

export function skillUsageCount(leaderId: string, id: string): number {
  let count = 0
  if ((agentSkills[leaderId] ?? []).includes(id)) count += 1
  for (const member of niumaMembers) {
    if (member.leaderId === leaderId && member.skills.includes(id)) count += 1
  }
  return count
}

export function isValidSlug(slug: string): boolean {
  return /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(slug)
}
