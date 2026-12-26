import { api } from './client'

/** `POST /api/v1/ui/commands/{commandId}/result` result statuses (T5 contract). */
export type UiCommandResultStatus = 'ok' | 'anchor_missing' | 'not_found' | 'unsaved'

export interface UiCommandResultBody {
  viewId: string
  status: UiCommandResultStatus
  url: string
}

/**
 * Report one page_router command receipt with the Boss bearer token through
 * the shared api client. The Hub ignores unknown/duplicate/expired command
 * ids; call failures are handled by the caller (queue must keep moving).
 */
export async function postUiCommandResult(
  commandId: string,
  body: UiCommandResultBody,
): Promise<void> {
  if (!commandId) return
  await api.post<unknown>(`/ui/commands/${encodeURIComponent(commandId)}/result`, {
    body,
  })
}
