import { api } from './client'
import { asRecord, pickBool, pickString } from './normalize'
import type { SettingsInfo } from './types'

export async function getSettings(): Promise<SettingsInfo> {
  const record = asRecord(await api.get<unknown>('/settings'))
  return {
    dataDir:
      pickString(record, 'dataDir', 'data_dir') ??
      pickString(record, 'data', 'dir'),
    logPath:
      pickString(record, 'logPath', 'log_path') ??
      pickString(record, 'log', 'path') ??
      pickString(record, 'logDir', 'log_dir'),
    tokenHash: pickString(record, 'tokenHash', 'token_hash'),
    autoGit: pickBool(record, 'autoGit', 'auto_git', 'managedGit', 'managed_git'),
    raw: record,
  }
}

export interface RotateTokenResult {
  token?: string
  accessUrl?: string
}

/**
 * POST /token/rotate (D3 §3.2). The old token dies immediately, so callers
 * must persist the new one before the next request. M1 may not implement this
 * endpoint yet — callers render a clear "not available yet" state.
 */
export async function rotateToken(): Promise<RotateTokenResult> {
  const record = asRecord(await api.post<unknown>('/token/rotate', { timeoutMs: 15_000 }))
  return {
    token:
      pickString(record, 'token', 'bossToken', 'boss_token', 'rawToken', 'raw_token') ??
      pickString(record, 'accessToken', 'access_token'),
    accessUrl: pickString(record, 'accessUrl', 'access_url', 'url'),
  }
}
