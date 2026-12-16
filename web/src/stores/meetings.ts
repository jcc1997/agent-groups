import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  closeMeeting as apiCloseMeeting,
  confirmMeeting as apiConfirmMeeting,
  createMeeting as apiCreateMeeting,
  getMeeting,
  listMeetings,
  normalizeMeetingSummary,
} from '../api/meetings'
import { errorMessage } from '../api/client'
import { asRecord, pick } from '../api/normalize'
import type {
  CloseMeetingResult,
  ConfirmMeetingResult,
  CreateMeetingInput,
  MeetingDetail,
  MeetingSummary,
} from '../api/types'

/**
 * M7 global meetings store (requested → open → closed/cancelled).
 * `confirm()` returns the `{roomId}` only on 2xx; callers navigate after success.
 */
export const useMeetingsStore = defineStore('meetings', () => {
  const meetings = ref<MeetingSummary[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  const details = ref<Record<string, MeetingDetail>>({})
  const detailLoading = ref<Record<string, boolean>>({})
  const detailError = ref<Record<string, string>>({})
  const confirmingId = ref('')
  const closingId = ref('')
  const creating = ref(false)

  const byId = computed(() => new Map(meetings.value.map((meeting) => [meeting.id, meeting])))
  const pending = computed(() => meetings.value.filter((meeting) => meeting.status === 'requested'))
  const open = computed(() => meetings.value.filter((meeting) => meeting.status === 'open'))
  const closed = computed(() => meetings.value.filter((meeting) => meeting.status === 'closed'))

  function forProject(projectId: string): MeetingSummary[] {
    return meetings.value.filter((meeting) => meeting.projectId === projectId)
  }

  function upsert(meeting: MeetingSummary): void {
    if (!meeting.id) return
    const index = meetings.value.findIndex((item) => item.id === meeting.id)
    if (index >= 0) {
      meetings.value[index] = { ...meetings.value[index], ...meeting }
      return
    }
    meetings.value.push(meeting)
  }

  function mergeDetail(detail: MeetingDetail): void {
    if (!detail.id) return
    details.value[detail.id] = detail
    upsert(detail)
  }

  async function load(force = false): Promise<MeetingSummary[]> {
    if (loaded.value && !force) return meetings.value
    loading.value = true
    error.value = ''
    try {
      meetings.value = await listMeetings()
      loaded.value = true
      return meetings.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return meetings.value
    } finally {
      loading.value = false
    }
  }

  async function loadOne(id: string, force = false): Promise<MeetingDetail | undefined> {
    if (details.value[id] && !force) return details.value[id]
    detailLoading.value[id] = true
    detailError.value[id] = ''
    try {
      const detail = await getMeeting(id)
      mergeDetail(detail)
      return detail
    } catch (cause) {
      detailError.value[id] = errorMessage(cause)
      return undefined
    } finally {
      detailLoading.value[id] = false
    }
  }

  async function confirm(id: string): Promise<{ result?: ConfirmMeetingResult; error?: string }> {
    confirmingId.value = id
    try {
      const result = await apiConfirmMeeting(id)
      const existing = byId.value.get(id)
      if (existing) {
        upsert({
          ...existing,
          status: result.status || 'open',
          roomId: result.roomId || existing.roomId,
          confirmedAt: new Date().toISOString(),
          participants: result.participants ?? existing.participants,
        })
      }
      return { result }
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      confirmingId.value = ''
    }
  }

  async function close(id: string): Promise<{ result?: CloseMeetingResult; error?: string }> {
    closingId.value = id
    try {
      const result = await apiCloseMeeting(id)
      // The close response is minimal state; only merge it onto the existing
      // row (or a full echoed meeting). Never replace the row with a partial one.
      if (result.meeting) {
        upsert(result.meeting)
      } else {
        const existing = byId.value.get(id)
        if (existing) {
          const nextStatus = result.status || (existing.status === 'requested' ? 'cancelled' : 'closed')
          upsert({
            ...existing,
            status: nextStatus,
            ...(nextStatus === 'closed' && !existing.closedAt ? { closedAt: new Date().toISOString() } : {}),
            ...(result.roomId ? { roomId: result.roomId } : {}),
          })
        }
      }
      void load(true)
      return { result }
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      closingId.value = ''
    }
  }

  async function create(input: CreateMeetingInput): Promise<{ result?: ConfirmMeetingResult; error?: string }> {
    creating.value = true
    try {
      const result = await apiCreateMeeting(input)
      void load(true)
      return { result }
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      creating.value = false
    }
  }

  /** SSE `meeting.created` / `meeting.updated`: upsert when the payload has an id, else refetch. */
  function applyEvent(data: Record<string, unknown>): void {
    const raw = pick(data, 'meeting') ?? data
    const record = asRecord(raw)
    const meeting = normalizeMeetingSummary(record)
    if (meeting.id) {
      upsert(meeting)
      const detail = details.value[meeting.id]
      if (detail) details.value[meeting.id] = { ...detail, ...meeting }
      return
    }
    void load(true)
  }

  function reset(): void {
    meetings.value = []
    loaded.value = false
    error.value = ''
    details.value = {}
    detailError.value = {}
  }

  return {
    meetings,
    loading,
    loaded,
    error,
    details,
    detailLoading,
    detailError,
    confirmingId,
    closingId,
    creating,
    byId,
    pending,
    open,
    closed,
    forProject,
    upsert,
    load,
    loadOne,
    confirm,
    close,
    create,
    applyEvent,
    reset,
  }
})
