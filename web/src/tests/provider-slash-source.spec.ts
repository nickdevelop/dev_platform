import { describe, expect, it, vi } from 'vitest'
import { ProviderSlashSource } from '../features/chat/composer/dropdown/sources/ProviderSlashSource'
import * as sessionsApi from '../api/sessions'

describe('ProviderSlashSource', () => {
  const source = new ProviderSlashSource(
    () => 10,
    () => 'ses-abc',
  )

  it('matches slash only at line start', () => {
    expect(source.match('/re', 3)).toEqual({
      trigger: '/',
      query: 're',
      start: 0,
      end: 3,
      atLineStart: true,
    })

    expect(source.match('first line\n/co', 14)).toEqual({
      trigger: '/',
      query: 'co',
      start: 11,
      end: 14,
      atLineStart: true,
    })

    expect(source.match('check a/b path', 10)).toBeNull()
    expect(source.match('/review args', 12)).toBeNull()
  })

  it('loads commands from API and caches results', async () => {
    const mockCommands: sessionsApi.PlatformCommand[] = [
      { name: 'plan', description: '规划任务', category: 'prompt', argumentHint: '[可选说明]' },
      { name: 'review', description: '代码审查技能', category: 'prompt' },
    ]

    const apiSpy = vi.spyOn(sessionsApi, 'listSessionCommands').mockResolvedValue({
      commands: mockCommands,
    })

    // First load fetches via API
    const items = await source.load(
      { trigger: '/', query: '', start: 0, end: 1, atLineStart: true },
      new AbortController().signal,
    )

    expect(apiSpy).toHaveBeenCalledTimes(1)
    expect(items.length).toBe(2)
    expect(items[0]).toEqual({
      id: 'platform:plan',
      label: '/plan',
      detail: '规划任务 · [可选说明]',
      kind: 'command',
      badge: '技能',
      replacement: '/plan ',
    })
    expect(items[1].badge).toBe('技能')

    // Second load with filter should hit cache
    const filtered = await source.load(
      { trigger: '/', query: 'pl', start: 0, end: 3, atLineStart: true },
      new AbortController().signal,
    )
    expect(apiSpy).toHaveBeenCalledTimes(1)
    expect(filtered.length).toBe(1)
    expect(filtered[0].label).toBe('/plan')

    // Clear cache allows fresh API fetch
    source.clearCache('ses-abc')
    await source.load(
      { trigger: '/', query: '', start: 0, end: 1, atLineStart: true },
      new AbortController().signal,
    )
    expect(apiSpy).toHaveBeenCalledTimes(2)
  })

  it('returns empty list when aborted', async () => {
    const ac = new AbortController()
    ac.abort()

    const items = await source.load(
      { trigger: '/', query: '', start: 0, end: 1, atLineStart: true },
      ac.signal,
    )
    expect(items).toEqual([])
  })

  it('loads project commands when sessionId is empty (new session)', async () => {
    const newSessionSource = new ProviderSlashSource(
      () => 42,
      () => '',
      () => 'opencode-v2',
      () => 1,
    )

    const mockProjectCommands: sessionsApi.PlatformCommand[] = [
      { name: 'plantuml', description: '绘图技能', category: 'prompt' },
    ]

    const projectApiSpy = vi.spyOn(sessionsApi, 'listProjectCommands').mockResolvedValue({
      commands: mockProjectCommands,
    })

    const items = await newSessionSource.load(
      { trigger: '/', query: '', start: 0, end: 1, atLineStart: true },
      new AbortController().signal,
    )

    expect(projectApiSpy).toHaveBeenCalledWith(42, 1)
    expect(items.length).toBe(1)
    expect(items[0].label).toBe('/plantuml')
    expect(items[0].badge).toBe('技能')

    // findCommand should also work in new session
    const found = newSessionSource.findCommand('plantuml')
    expect(found?.name).toBe('plantuml')
  })

  it('prefers prewarmed backend commands when available in new session', async () => {
    const prewarmSource = new ProviderSlashSource(
      () => 42,
      () => '',
      () => 'agy',
      () => 0,
      () => [{ name: 'boost', description: 'Boost orchestrator', category: 'prompt' }],
    )
    const items = await prewarmSource.load(
      { trigger: '/', query: 'bo', start: 0, end: 3, atLineStart: true },
      new AbortController().signal,
    )
    expect(items.length).toBe(1)
    expect(items[0].label).toBe('/boost')
  })

  it('re-fetches when cached session commands are empty and skips caching on error', async () => {
    const freshSource = new ProviderSlashSource(
      () => 99,
      () => 'ses-retry',
    )
    const apiSpy = vi
      .spyOn(sessionsApi, 'listSessionCommands')
      .mockRejectedValueOnce(new Error('temporary disconnect'))
      .mockResolvedValueOnce({ commands: [] })
      .mockResolvedValueOnce({
        commands: [{ name: 'review', description: 'Code review', category: 'action' }],
      })

    const ac = new AbortController()
    // 1. Error response must not poison cache.
    const r1 = await freshSource.load({ trigger: '/', query: '', start: 0, end: 1, atLineStart: true }, ac.signal)
    expect(r1).toEqual([])
    expect(apiSpy).toHaveBeenCalledTimes(1)

    // 2. Empty array response still re-fetches on next trigger.
    const r2 = await freshSource.load({ trigger: '/', query: '', start: 0, end: 1, atLineStart: true }, ac.signal)
    expect(r2).toEqual([])
    expect(apiSpy).toHaveBeenCalledTimes(2)

    // 3. Real commands arrive -> returned & cached; subsequent load uses cache.
    const r3 = await freshSource.load({ trigger: '/', query: '', start: 0, end: 1, atLineStart: true }, ac.signal)
    expect(r3.map((i) => i.label)).toEqual(['/review'])
    expect(apiSpy).toHaveBeenCalledTimes(3)

    const r4 = await freshSource.load({ trigger: '/', query: 'rev', start: 0, end: 4, atLineStart: true }, ac.signal)
    expect(r4.map((i) => i.label)).toEqual(['/review'])
    expect(apiSpy).toHaveBeenCalledTimes(3)
  })
})
