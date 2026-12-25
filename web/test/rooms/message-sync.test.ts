import { describe, expect, it, vi } from 'vitest'
import { useRoomsStore } from '../../src/stores/rooms'

/**
 * Boss-room message synchronisation.
 *
 * Regression target (req_20261219T061551_30eac4d5): the UI stopped at seq 100
 * while 103–106 were already persisted and the boss cursor was at 107. The
 * room page loads messages with `limit: 100`; these tests pin the three ways
 * that page boundary lost the newer messages:
 *   1. the first load started at seq 0, so a long room only ever showed its
 *      oldest page;
 *   2. a page response replaced the local list, dropping messages that SSE
 *      had merged while the request was in flight;
 *   3. the catch-up cursor was seeded from the room's latest seq (107), so a
 *      reconnect asked for messages after 107 and never fetched 101–106.
 */

interface HubRow {
  id: string
  seq: number
  author: string
  authorKind: string
  kind: string
  content: unknown[]
}

function row(seq: number, over: Partial<HubRow> = {}): HubRow {
  return {
    id: `msg-${seq}`,
    seq,
    author: 'cos',
    authorKind: 'cos',
    kind: 'text',
    content: [`message ${seq}`],
    ...over,
  }
}

function rows(from: number, to: number): HubRow[] {
  const out: HubRow[] = []
  for (let seq = from; seq <= to; seq += 1) out.push(row(seq))
  return out
}

function envelope(data: unknown): Response {
  return {
    ok: true,
    status: 200,
    text: async () => JSON.stringify({ ok: true, data }),
  } as unknown as Response
}

/** In-memory Hub: GET messages honours afterSeq/beforeSeq/limit like T7. */
function hub(all: HubRow[]) {
  return vi.fn(async (url: string) => {
    const parsed = new URL(url, 'http://localhost')
    const afterRaw = parsed.searchParams.get('afterSeq')
    const beforeRaw = parsed.searchParams.get('beforeSeq')
    const limit = Number(parsed.searchParams.get('limit') ?? 50)
    let page: HubRow[]
    if (beforeRaw !== null) {
      page = all.filter((message) => message.seq < Number(beforeRaw)).slice(-limit)
    } else if (afterRaw !== null && Number(afterRaw) > 0) {
      page = all.filter((message) => message.seq > Number(afterRaw)).slice(0, limit)
    } else {
      // No position: the newest page (T7 first-screen contract).
      page = all.slice(-limit)
    }
    return envelope({ messages: page, latestSeq: all.at(-1)?.seq ?? 0 })
  })
}

function requestedAfterSeqs(fetchMock: ReturnType<typeof hub>): number[] {
  return fetchMock.mock.calls.map(([url]) => Number(new URL(url, 'http://localhost').searchParams.get('afterSeq') ?? 0))
}

describe('boss room message sync across the page boundary', () => {
  it('opens a long room on its newest messages, not on the oldest page', async () => {
    const fetchMock = hub(rows(1, 107))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'boss', status: 'open', latestSeq: 107, members: [] })

    await rooms.loadMessages('room-1', { limit: 100 })

    const list = rooms.messagesOf('room-1')
    expect(list).toHaveLength(100)
    expect(list.at(-1)?.seq).toBe(107)
    expect(list.map((message) => message.seq)).not.toContain(1)
  })

  it('keeps SSE messages that arrive while the page request is in flight', async () => {
    let resolveFetch!: (response: Response) => void
    const fetchMock = vi.fn((url: string) => {
      if (fetchMock.mock.calls.length === 1) {
        return new Promise<Response>((resolve) => {
          resolveFetch = resolve
        })
      }
      // The catch-up page after the merged SSE messages.
      const afterSeq = Number(new URL(url, 'http://localhost').searchParams.get('afterSeq') ?? 0)
      const page = rows(1, 107).filter((message) => message.seq > afterSeq)
      return Promise.resolve(envelope({ messages: page, latestSeq: 107 }))
    })
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'boss', status: 'open', latestSeq: 107, members: [] })

    const loading = rooms.loadMessages('room-1', { limit: 100 })

    // Same author, several messages in a row: exactly the sequence that was
    // lost when the page response landed and replaced the whole list.
    for (const seq of [103, 104, 105, 106]) {
      rooms.applyIncomingMessage({ roomId: 'room-1', message: row(seq) })
    }

    resolveFetch(envelope({ messages: rows(8, 107), latestSeq: 107 }))
    await loading

    const seqs = rooms.messagesOf('room-1').map((message) => message.seq)
    expect(seqs).toEqual(expect.arrayContaining([103, 104, 105, 106]))
    expect(seqs.at(-1)).toBe(107)
  })

  it('resumes reconnect catch-up after the last loaded message, not after the room latest seq', async () => {
    const fetchMock = hub(rows(1, 500))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    // An incremental page ends at 150 while the room already has 500 messages:
    // the catch-up cursor must stay at 150 so the next sync can fetch 151+.
    await rooms.loadMessages('room-1', { afterSeq: 100, limit: 50 })
    expect(rooms.messagesOf('room-1').at(-1)?.seq).toBe(150)

    await rooms.syncMessages('room-1', 50)

    const seqs = rooms.messagesOf('room-1').map((message) => message.seq)
    expect(seqs.at(-1)).toBeGreaterThan(150)
    expect(requestedAfterSeqs(fetchMock)).toContain(150)
    expect(requestedAfterSeqs(fetchMock)).not.toContain(500)
  })
})

/**
 * The newest-window fix above must not silently drop the older history: a room
 * that opens on its newest page has to keep a way back to the messages before
 * it. The API has no `beforeSeq`, so the way back is bounded pages merged into
 * the loaded window.
 */
describe('older history stays reachable after opening a long room', () => {
  it('loads earlier messages on demand instead of silently truncating history', async () => {
    const fetchMock = hub(rows(1, 250))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'boss', status: 'open', latestSeq: 250, members: [] })

    await rooms.loadMessages('room-1', { limit: 100 })

    // The newest window is visible...
    expect(rooms.messagesOf('room-1').at(-1)?.seq).toBe(250)
    // ...and the older history is explicitly reachable, not silently gone.
    expect(rooms.hasEarlierMessages('room-1')).toBe(true)

    while (rooms.hasEarlierMessages('room-1')) await rooms.loadEarlier('room-1')

    const seqs = rooms.messagesOf('room-1').map((message) => message.seq)
    expect(seqs).toEqual(rows(1, 250).map((message) => message.seq))
    expect(new Set(seqs).size).toBe(seqs.length)
    expect(rooms.hasEarlierMessages('room-1')).toBe(false)
  })

  it('keeps SSE increments that arrive while earlier messages load and leaves the cursor at the max loaded seq', async () => {
    let releaseBackfill!: () => void
    let held = false
    const all = rows(1, 250)
    const fetchMock = vi.fn((url: string) => {
      const parsed = new URL(url, 'http://localhost')
      const afterRaw = parsed.searchParams.get('afterSeq')
      const beforeRaw = parsed.searchParams.get('beforeSeq')
      const limit = Number(parsed.searchParams.get('limit') ?? 50)
      if (beforeRaw !== null && !held) {
        // Hold the first scroll-up page so a live message can land mid-flight.
        held = true
        return new Promise<Response>((resolve) => {
          releaseBackfill = () => resolve(envelope({ messages: rows(101, 150), latestSeq: 250 }))
        })
      }
      let page: HubRow[]
      if (beforeRaw !== null) {
        page = all.filter((message) => message.seq < Number(beforeRaw)).slice(-limit)
      } else if (afterRaw !== null && Number(afterRaw) > 0) {
        page = all.filter((message) => message.seq > Number(afterRaw)).slice(0, limit)
      } else {
        page = all.slice(-limit)
      }
      return Promise.resolve(envelope({ messages: page, latestSeq: 250 }))
    })
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'boss', status: 'open', latestSeq: 250, members: [] })

    await rooms.loadMessages('room-1', { limit: 100 })
    const loading = rooms.loadEarlier('room-1')

    rooms.applyIncomingMessage({ roomId: 'room-1', message: row(251) })
    releaseBackfill()
    await loading
    while (rooms.hasEarlierMessages('room-1')) await rooms.loadEarlier('room-1')

    const seqs = rooms.messagesOf('room-1').map((message) => message.seq)
    expect(seqs).toEqual([...rows(1, 250).map((message) => message.seq), 251])
    // The resume cursor is the highest loaded seq, never the room projection.
    expect(rooms.latestSeqOf('room-1')).toBe(251)
  })

  it('does not offer earlier history when the room fits in one page', async () => {
    const fetchMock = hub(rows(1, 40))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'boss', status: 'open', latestSeq: 40, members: [] })

    await rooms.loadMessages('room-1', { limit: 100 })

    expect(rooms.hasEarlierMessages('room-1')).toBe(false)
  })
})

/**
 * Chat pagination: a room opens on the newest 50 messages (T7) and each
 * scroll-up page adds 50 more via beforeSeq, in order, without duplicates or
 * losses, while live SSE messages keep merging in.
 */
describe('chat pagination: newest window and scroll-up pages', () => {
  it('opens a long room on its newest fifty messages by default', async () => {
    const fetchMock = hub(rows(1, 250))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'leader', status: 'open', latestSeq: 250, members: [] })

    await rooms.loadMessages('room-1')

    expect(rooms.messagesOf('room-1').map((message) => message.seq)).toEqual(
      rows(201, 250).map((message) => message.seq),
    )
    expect(rooms.hasEarlierMessages('room-1')).toBe(true)
  })

  it('adds exactly fifty earlier messages per scroll-up call, in order and without duplicates', async () => {
    const fetchMock = hub(rows(1, 250))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'leader', status: 'open', latestSeq: 250, members: [] })

    await rooms.loadMessages('room-1')

    await rooms.loadEarlier('room-1')
    expect(rooms.messagesOf('room-1').map((message) => message.seq)).toEqual(
      rows(151, 250).map((message) => message.seq),
    )

    await rooms.loadEarlier('room-1')
    const seqs = rooms.messagesOf('room-1').map((message) => message.seq)
    expect(seqs).toEqual(rows(101, 250).map((message) => message.seq))
    expect(new Set(seqs).size).toBe(seqs.length)
  })
})
