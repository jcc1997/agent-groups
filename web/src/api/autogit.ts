import { api } from './client'
import { asRecord, pick, pickNumber, pickString } from './normalize'
import type { AutoGitStatus } from './types'

/** GET /api/v1/autogit/status — additive settings-page status (ADR-0010). */
export async function getAutoGitStatus(): Promise<AutoGitStatus> {
  const data = asRecord(await api.get<unknown>('/autogit/status'))
  return {
    enabled: pick(data, 'enabled') !== false,
    initialized: pick(data, 'initialized') === true,
    debounceMs: pickNumber(data, 'debounceMs', 'debounce_ms'),
    lastCommitAt: pickString(data, 'lastCommitAt', 'last_commit_at'),
    lastCommitMessage: pickString(data, 'lastCommitMessage', 'last_commit_message'),
    lastError: pickString(data, 'lastError', 'last_error'),
  }
}
