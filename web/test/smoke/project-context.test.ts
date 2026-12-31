import { describe, expect, it } from 'vitest'
import { parseProjectPrefix, projectContextOf } from '../../src/lib/projectContext'

describe('CoS project context helpers (#102)', () => {
  it('parses the legacy {project: <name>} prefix', () => {
    expect(parseProjectPrefix('{project: Agent Groups} 这个先做')).toEqual({
      name: 'Agent Groups',
      rest: '这个先做',
    })
    expect(parseProjectPrefix('{project: 记账本} hello')).toEqual({ name: '记账本', rest: 'hello' })
    expect(parseProjectPrefix('  {project:   Agent Groups }   two lines\nnext')).toEqual({
      name: 'Agent Groups',
      rest: 'two lines\nnext',
    })
  })

  it('only parses an actual leading prefix with a project name', () => {
    expect(parseProjectPrefix('hello {project: Agent Groups}')).toBeNull()
    expect(parseProjectPrefix('{project: } hello')).toBeNull()
    expect(parseProjectPrefix('{project} Agent Groups')).toBeNull()
    expect(parseProjectPrefix('')).toBeNull()
  })

  it('resolves structured data first, then the legacy prefix', () => {
    expect(projectContextOf('这个先做', { projectId: 'p2', projectName: 'Other Project' })).toEqual({
      id: 'p2',
      name: 'Other Project',
      rest: '这个先做',
    })
    // Route project id without a loaded name still yields a context.
    expect(projectContextOf('这个先做', { projectId: 'p1' })).toEqual({
      id: 'p1',
      name: 'p1',
      rest: '这个先做',
    })
    // Historic messages with the old prefix fall back to the parsed name.
    expect(projectContextOf('{project: Agent Groups} 这个先做', {})).toEqual({
      name: 'Agent Groups',
      rest: '这个先做',
    })
    expect(projectContextOf('这个先做', {})).toBeNull()
  })
})
