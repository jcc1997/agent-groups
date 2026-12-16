import { reactive } from 'vue'

/** One entry in the shared skill repository (prototype-local, in-memory). */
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

/**
 * The repository is shared across leaders; what is independent is which
 * skills each leader enables (agentSkills below).
 */
export const skillRepo = reactive<SkillEntry[]>([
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
    description: 'leader 与 niuma 的分工',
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
  {
    id: 'acceptance-evidence',
    name: '验收证据整理',
    description: '把验证步骤、命令输出和风险整理成验收材料',
    body: '## 验收标准\n\n- 每条验收标准至少对应一个证据\n- 证据要能被他人复现\n\n## 记录方式\n\n```\n命令 + 结果 + 已知限制\n```\n\n失败或限制单独列出，不混在结论里。',
    creator: 'Brave Alice',
    updatedAt: '12-12 10:20',
    defaultSelected: false,
    enabled: true,
  },

  {
    id: 'secretary-duty',
    name: 'Secretary 职责',
    description: '把 boss 指令起草成 leader prompt；规范向上汇报；会议控场、纪要与未决项',
    body: '## 你的职责\n\n- 只对接 leader，代表 boss 协调；不绕过 leader 指挥 niuma。\n- 把 boss 的一句话整理成清楚、可执行的 prompt：目标、范围、验收、约束。\n- 跟进每个 leader 的进展、阻塞和未决项；及时向 boss 汇报结论、选择与风险。\n- 会议：开场、议程、点名、收束；结束前列出结论、负责人、下一步与未决项。\n- 删除 leader、关闭项目、审批/验收等动作，只有在 boss 明确指令时执行。\n- 不要伪造 boss；所有发言以 Secretary 身份。',
    creator: 'Agent Groups',
    updatedAt: '12-15 10:00',
    defaultSelected: false,
    enabled: true,
  },
])

/** Per-agent skill assignments. Each leader's enabled set is independent. */
export const agentSkills = reactive<Record<string, string[]>>({
  l1: ['platform-model', 'boss-alignment', 'team-delivery', 'task-execution', 'team-roles', 'git-workflow', 'requirement-design', 'acceptance-evidence'],
  l2: ['platform-model', 'boss-alignment', 'task-execution', 'review-practice'],
  l3: ['platform-model', 'team-delivery', 'task-execution', 'git-workflow'],
})

export interface NiumaMember {
  id: string
  name: string
  /** The office room this niuma belongs to (leader's office). */
  leaderId: string
  runtime: string
  /** Execution node bound at creation; locked once the agent has started. */
  nodeId?: string
  model?: string
  role: string
  /**
   * sleeping / waking: the agent process may be reclaimed by the node, while
   * the runtime session persists and is resumed on the next task.
   */
  status: 'busy' | 'idle' | 'stalled' | 'sleeping' | 'waking'
  prompt: string
  skills: string[]
}

export const niumaMembers = reactive<NiumaMember[]>([
  {
    id: 'n1',
    leaderId: 'l1',
    name: '阿岚',
    runtime: 'DSH',
    nodeId: 'node-mac-laptop',
    model: 'deepseek-v4.1-flash',
    role: '开发',
    status: 'busy',
    prompt: '负责实现与自测：先设计后开发，小步提交，交付可运行代码与证据。',
    skills: ['platform-model', 'team-delivery', 'task-execution', 'git-workflow'],
  },
  {
    id: 'n2',
    leaderId: 'l1',
    name: '小北',
    runtime: 'DSH',
    nodeId: 'node-mac-laptop',
    model: 'runtime 默认',
    role: 'QA',
    status: 'sleeping',
    prompt: '负责验证验收口径、复现缺陷、给出证据与风险结论。',
    skills: ['platform-model', 'task-execution', 'review-practice'],
  },
  {
    id: 'n3',
    leaderId: 'l3',
    name: '木木',
    runtime: 'Codex',
    nodeId: 'node-linux-box',
    model: 'runtime 默认',
    role: '开发',
    status: 'waking',
    prompt: '负责实现与联调：按 leader 拆分的任务交付可运行代码，并在团队房间汇报证据。',
    skills: ['platform-model', 'team-delivery', 'task-execution', 'git-workflow'],
  },
])

export function skillById(id: string): SkillEntry | undefined {
  return skillRepo.find((skill) => skill.id === id)
}

export function skillName(id: string): string {
  return skillById(id)?.name ?? id
}

export function defaultSkillIds(): string[] {
  return skillRepo.filter((skill) => skill.defaultSelected && skill.enabled).map((skill) => skill.id)
}

export function addSkill(
  input: Omit<SkillEntry, 'id' | 'updatedAt' | 'creator'> & { slug: string; creator?: string },
): SkillEntry {
  const base = input.slug.trim().toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '') || `skill-${Date.now()}`
  let id = base
  let suffix = 2
  while (skillById(id)) {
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
  skillRepo.push(entry)
  return entry
}

export function updateSkill(
  id: string,
  patch: Partial<Omit<SkillEntry, 'id' | 'creator' | 'updatedAt'>>,
): void {
  const entry = skillById(id)
  if (!entry) return
  Object.assign(entry, patch, { updatedAt: '刚刚' })
}

/** Deleting is allowed; referencing agents simply lose it on next start. */
export function deleteSkill(id: string): void {
  const index = skillRepo.findIndex((skill) => skill.id === id)
  if (index < 0) return
  skillRepo.splice(index, 1)
  for (const key of Object.keys(agentSkills)) {
    agentSkills[key] = agentSkills[key].filter((skillId) => skillId !== id)
  }
  for (const member of niumaMembers) {
    member.skills = member.skills.filter((skillId) => skillId !== id)
  }
}

export function skillUsageCount(id: string): number {
  let count = 0
  for (const ids of Object.values(agentSkills)) {
    if (ids.includes(id)) count += 1
  }
  for (const member of niumaMembers) {
    if (member.skills.includes(id)) count += 1
  }
  return count
}

export function isValidSlug(slug: string): boolean {
  return /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(slug)
}
