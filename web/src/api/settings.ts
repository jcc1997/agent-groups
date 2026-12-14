import { api } from './client'
import { asRecord, pick, pickNumber, pickString } from './normalize'
import type { InstanceSettings } from './types'

function normalizeInstanceSettings(payload: unknown): InstanceSettings {
  const root = asRecord(payload)
  const server = asRecord(pick(root, 'server'))
  const obs = asRecord(pick(root, 'obs'))
  const mcp = asRecord(pick(root, 'mcp'))
  const autogit = asRecord(pick(root, 'autogit'))
  const onboarding = asRecord(pick(root, 'onboarding'))
  const prompts = asRecord(pick(root, 'prompts'))
  return {
    server: {
      host: pickString(server, 'host') ?? '127.0.0.1',
      port: pickNumber(server, 'port') ?? 4517,
    },
    obs: {
      enabled: pick(obs, 'enabled') !== false,
      logLevel: pickString(obs, 'logLevel', 'log_level') ?? 'info',
      retentionDays: pickNumber(obs, 'retentionDays', 'retention_days') ?? 7,
      maxTotalMB: pickNumber(obs, 'maxTotalMB', 'max_total_mb') ?? 500,
    },
    mcp: {
      toolTimeoutMs: pickNumber(mcp, 'toolTimeoutMs', 'tool_timeout_ms') ?? 30000,
    },
    autogit: {
      enabled: pick(autogit, 'enabled') !== false,
      debounceMs: pickNumber(autogit, 'debounceMs', 'debounce_ms') ?? 5000,
    },
    onboarding: {
      completed: pick(onboarding, 'completed') === true,
    },
    prompts: {
      platformLeader: pickString(prompts, 'platformLeader', 'platform_leader') ?? '',
      platformNiuma: pickString(prompts, 'platformNiuma', 'platform_niuma') ?? '',
      roleGeneral: pickString(prompts, 'roleGeneral', 'role_general') ?? '',
      roleDev: pickString(prompts, 'roleDev', 'role_dev') ?? '',
      roleQA: pickString(prompts, 'roleQA', 'role_qa') ?? '',
    },
  }
}

export async function getSettings(): Promise<InstanceSettings> {
  return normalizeInstanceSettings(await api.get<unknown>('/settings'))
}

export interface SettingsPatchResult {
  settings: InstanceSettings
  restartRequired: boolean
}

/** JSON merge-patch of the config (e.g. {"obs":{"logLevel":"debug"}}). */
export async function patchSettings(patch: Record<string, unknown>): Promise<SettingsPatchResult> {
  const data = asRecord(
    await api.patch<unknown>('/settings', { body: patch, timeoutMs: 15_000 }),
  )
  return {
    settings: normalizeInstanceSettings(pick(data, 'settings') ?? data),
    restartRequired: pick(data, 'restartRequired', 'restart_required') === true,
  }
}

export interface RotateTokenResult {
  token?: string
  createdAt?: string
}

/**
 * POST /token/rotate. The old boss token is revoked IMMEDIATELY, so callers
 * must store the new token before issuing any other request.
 */
export async function rotateToken(): Promise<RotateTokenResult> {
  const data = asRecord(await api.post<unknown>('/token/rotate', { timeoutMs: 15_000 }))
  return {
    token:
      pickString(data, 'token', 'bossToken', 'boss_token', 'rawToken', 'raw_token') ??
      pickString(data, 'accessToken', 'access_token'),
    createdAt: pickString(data, 'createdAt', 'created_at'),
  }
}
