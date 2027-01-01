import { describe, expect, it, vi } from 'vitest'
import {
  COS_CHAT_PROJECT_STORAGE_KEY,
  DASHBOARD_PROJECT_STORAGE_KEY,
  clearStoredProjectPreference,
  readStoredProjectPreference,
  writeStoredProjectPreference,
} from '../../src/lib/projectPreference'

describe('remembered project selection storage (#134)', () => {
  it('reports "nothing stored" for a key that was never written', () => {
    expect(readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).toEqual({ present: false, value: '' })
    expect(readStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY)).toEqual({ present: false, value: '' })
  })

  it('round-trips a project id and an explicit empty choice', () => {
    writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-1')
    expect(readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).toEqual({ present: true, value: 'proj-1' })
    expect(localStorage.getItem(DASHBOARD_PROJECT_STORAGE_KEY)).toBe('proj-1')

    // 「全部项目」 / 「不指定项目」 is a real choice: it is stored as an empty
    // string and stays distinguishable from "never chosen".
    writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, '')
    expect(readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).toEqual({ present: true, value: '' })
    expect(localStorage.getItem(DASHBOARD_PROJECT_STORAGE_KEY)).toBe('')
  })

  it('keeps the Dashboard and CoS Chat keys independent', () => {
    writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-1')
    expect(readStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY).present).toBe(false)
    writeStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY, 'proj-2')
    expect(readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY).value).toBe('proj-1')
    expect(readStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY).value).toBe('proj-2')
    expect(DASHBOARD_PROJECT_STORAGE_KEY).not.toBe(COS_CHAT_PROJECT_STORAGE_KEY)
  })

  it('clears a stored value (dropping a stale project id)', () => {
    writeStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY, 'proj-gone')
    clearStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY)
    expect(localStorage.getItem(COS_CHAT_PROJECT_STORAGE_KEY)).toBeNull()
    expect(readStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY).present).toBe(false)
  })

  it('falls back to the default when localStorage throws', () => {
    writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-1')
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })

    expect(readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).toEqual({ present: false, value: '' })
    expect(() => writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-2')).not.toThrow()
    expect(() => clearStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).not.toThrow()
  })

  it('falls back to the default when localStorage does not exist', () => {
    vi.stubGlobal('localStorage', undefined)
    expect(readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).toEqual({ present: false, value: '' })
    expect(() => writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-1')).not.toThrow()
    expect(() => clearStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)).not.toThrow()
  })
})
