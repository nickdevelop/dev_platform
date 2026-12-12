// Contract tests for the pure-chat API module: paths, verbs, JSON bodies and
// the CSRF header on mutations.
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createChat,
  createChatGroup,
  deleteChat,
  deleteChatGroup,
  editChatMessage,
  getChat,
  listChatGroups,
  listChats,
  regenerateChat,
  sendChatMessage,
  stopChat,
  streamEphemeralChat,
  updateChat,
  updateChatGroup,
} from '../api/chats'
import { installTestCSRF, testCSRFToken } from './csrf-fixture'

interface Call {
  url: string
  init?: RequestInit
}

function stub(payload: unknown = {}): Call[] {
  const calls: Call[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init })
      return { status: 200, json: async () => payload } as Response
    }),
  )
  return calls
}

function headers(call: Call): Record<string, string> {
  return (call.init?.headers ?? {}) as Record<string, string>
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('pure chat API contracts', () => {
  it('lists chats with paging and reads one chat without CSRF', async () => {
    const calls = stub({ chats: [], total: 0 })
    await listChats(10, 20)
    await getChat(7)
    expect(calls[0].url).toBe('/api/chats?limit=10&offset=20')
    expect(calls[0].init?.method).toBe('GET')
    expect(calls[1].url).toBe('/api/chats/7')
    expect(headers(calls[1])['X-CSRF-Token']).toBeUndefined()
  })

  it('filters the chat list by group', async () => {
    const calls = stub({ chats: [], total: 0 })
    await listChats(1, 0, 7)
    await listChats(20, 0, undefined, { source: 'bot', channelId: 101 })
    expect(calls[0].url).toBe('/api/chats?limit=1&groupId=7')
    expect(calls[1].url).toBe('/api/chats?limit=20&source=bot&channelId=101')
  })

  it('creates, updates and deletes a chat through mutate()', async () => {
    installTestCSRF()
    const calls = stub({ id: 1 })
    await createChat({ modelId: 1, text: 'hi', images: [] })
    await updateChat(1, { title: 'new' })
    await deleteChat(1)

    expect(calls.map((call) => `${call.init?.method} ${call.url}`)).toEqual([
      'POST /api/chats',
      'PUT /api/chats/1',
      'DELETE /api/chats/1',
    ])
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ modelId: 1, text: 'hi', images: [] })
    for (const call of calls) {
      expect(headers(call)['X-CSRF-Token']).toBe(testCSRFToken)
    }
  })

  it('sends messages, stops, regenerates and edits through their routes', async () => {
    installTestCSRF()
    const calls = stub({ id: 1 })
    await sendChatMessage(1, { text: 'hello' })
    await stopChat(1)
    await regenerateChat(1)
    await editChatMessage(1, 9, { text: 'edited' })

    expect(calls.map((call) => `${call.init?.method} ${call.url}`)).toEqual([
      'POST /api/chats/1/messages',
      'POST /api/chats/1/stop',
      'POST /api/chats/1/regenerate',
      'POST /api/chats/1/messages/9/edit',
    ])
    expect(JSON.parse(String(calls[3].init?.body))).toEqual({ text: 'edited' })
  })

  it('manages chat groups through get() and mutate()', async () => {
    installTestCSRF()
    const calls = stub({ groups: [] })
    await listChatGroups()
    await createChatGroup({ name: 'Group 1' })
    await updateChatGroup(3, { name: 'Renamed' })
    await deleteChatGroup(3)

    expect(calls.map((call) => `${call.init?.method ?? 'GET'} ${call.url}`)).toEqual([
      'GET /api/chat-groups',
      'POST /api/chat-groups',
      'PUT /api/chat-groups/3',
      'DELETE /api/chat-groups/3',
    ])
    expect(headers(calls[0])['X-CSRF-Token']).toBeUndefined()
    expect(headers(calls[1])['X-CSRF-Token']).toBe(testCSRFToken)
    expect(headers(calls[2])['X-CSRF-Token']).toBe(testCSRFToken)
    expect(headers(calls[3])['X-CSRF-Token']).toBe(testCSRFToken)
  })

  it('rejects ephemeral stream when EOF arrives without a done marker', async () => {
    installTestCSRF()
    const encoder = new TextEncoder()
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode('data: {"text":"partial"}\n\n'))
        controller.close()
      },
    })
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({ status: 200, ok: true, body: stream }) as unknown as Response),
    )

    const deltas: string[] = []
    await expect(
      streamEphemeralChat(1, [{ role: 'user', text: 'hi' }], {
        onDelta: (d) => deltas.push(d),
      }),
    ).rejects.toThrow(/unexpectedly before completion/i)
    expect(deltas).toEqual(['partial'])
  })
})
