/** Stage 1 17 §3 platform built-in skills (ids accepted by hub effective config). */
export interface BuiltinSkill {
  id: string
  label: string
  description: string
}

export const BUILTIN_SKILLS: BuiltinSkill[] = [
  { id: 'platform-model', label: '平台模型', description: '产品是什么、平台边界与协作约定' },
  { id: 'boss-alignment', label: 'boss 对齐', description: '对齐 boss 的目标、判断与汇报方式' },
  { id: 'team-delivery', label: '团队交付', description: '组织 niuma 交付、自验与验收材料' },
  { id: 'task-execution', label: '任务执行', description: '拆任务、排依赖、跟踪完成' },
  { id: 'git-workflow', label: 'Git 工作流', description: '分支/worktree/提交与合并习惯' },
  { id: 'requirement-design', label: '需求设计', description: '把目标拆成可验收的需求与任务' },
  { id: 'team-roles', label: '团队角色', description: '角色模板与 niuma 分工' },
  { id: 'review-practice', label: '评审实践', description: '自验、交叉检查与验收证据' },
]

export const BUILTIN_SKILL_IDS = BUILTIN_SKILLS.map((skill) => skill.id)

/** Recommended skill sets per Stage 1 role template (stage1 17 §2). */
export const ROLE_SKILL_PRESETS: Record<string, string[]> = {
  general: ['platform-model', 'boss-alignment', 'team-delivery', 'task-execution', 'team-roles'],
  dev: ['platform-model', 'task-execution', 'git-workflow', 'requirement-design', 'review-practice'],
  qa: ['platform-model', 'task-execution', 'review-practice', 'team-roles'],
}

export function skillLabel(id: string): string {
  return BUILTIN_SKILLS.find((skill) => skill.id === id)?.label ?? id
}
