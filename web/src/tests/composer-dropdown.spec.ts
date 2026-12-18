import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'
import { ProviderSlashSource } from '../features/chat/composer/dropdown/sources/ProviderSlashSource'
import { PromptMentionSource } from '../features/chat/composer/dropdown/sources/PromptMentionSource'
import { KnowledgeMentionSource } from '../features/chat/composer/dropdown/sources/KnowledgeMentionSource'
import { useComposerDropdown } from '../features/chat/composer/dropdown/useComposerDropdown'
import type { DropdownSource, DropdownItem } from '../features/chat/composer/dropdown/types'
import ComposerDropdown from '../features/chat/composer/dropdown/ComposerDropdown.vue'

describe('ProviderSlashSource (Platform Slash Commands)', () => {
  const source = new ProviderSlashSource(
    () => 0,
    () => '',
  )

  it('matches only at line start without spaces in query', () => {
    expect(source.match('/c', 2)).toEqual({
      trigger: '/',
      query: 'c',
      start: 0,
      end: 2,
      atLineStart: true,
    })

    // After space, no longer matches
    expect(source.match('/compact ', 9)).toBeNull()

    // Multiline line start matches
    expect(source.match('first line\n/co', 14)).toEqual({
      trigger: '/',
      query: 'co',
      start: 11,
      end: 14,
      atLineStart: true,
    })

    // Mid-line slash does not match
    expect(source.match('look at api/v1', 14)).toBeNull()
  })

  it('loads prewarmed commands when provided and returns empty without project/session', async () => {
    const emptyAll = await source.load(
      { trigger: '/', query: '', start: 0, end: 1, atLineStart: true },
      new AbortController().signal,
    )
    expect(emptyAll).toEqual([])

    const prewarmedSource = new ProviderSlashSource(
      () => 1,
      () => '',
      () => 'agy',
      () => 0,
      () => [{ name: 'plan', description: '规划', category: 'prompt' }],
    )
    const all = await prewarmedSource.load(
      { trigger: '/', query: '', start: 0, end: 1, atLineStart: true },
      new AbortController().signal,
    )
    expect(all.length).toBe(1)
    expect(all[0].label).toBe('/plan')
    expect(all[0].badge).toBe('技能')

    const filtered = await prewarmedSource.load(
      { trigger: '/', query: 'pl', start: 0, end: 3, atLineStart: true },
      new AbortController().signal,
    )
    expect(filtered.some((item) => item.label === '/plan')).toBe(true)
  })
})

describe('useComposerDropdown', () => {
  it('handles input, keyboard navigation, and selection', async () => {
    const source = new ProviderSlashSource(
      () => 1,
      () => '',
      () => 'agy',
      () => 0,
      () => [{ name: 'plan', description: '规划', category: 'prompt' }],
    )
    const text = ref('/p')
    let appliedText = ''
    let appliedCursor = 0

    const dropdown = useComposerDropdown({
      sources: [source],
      text,
      onApplyText: (newText, newCursor) => {
        appliedText = newText
        appliedCursor = newCursor
      },
    })

    const mockTextarea = {
      value: '/p',
      selectionStart: 2,
    } as unknown as HTMLTextAreaElement

    await dropdown.onInput(mockTextarea)
    expect(dropdown.isOpen.value).toBe(true)
    expect(dropdown.items.value.length).toBe(1)
    expect(dropdown.selectedIndex.value).toBe(0)

    // Keyboard navigation
    const downEvent = new KeyboardEvent('keydown', { key: 'ArrowDown' })
    const handledDown = dropdown.onKeydown(downEvent)
    expect(handledDown).toBe(true)
    expect(dropdown.selectedIndex.value).toBe(0)

    // Select with Enter
    const enterEvent = new KeyboardEvent('keydown', { key: 'Enter' })
    const handledEnter = dropdown.onKeydown(enterEvent)
    expect(handledEnter).toBe(true)
    expect(dropdown.isOpen.value).toBe(false)
    expect(appliedText).toBe('/plan ')
    expect(appliedCursor).toBe(appliedText.length)
  })

  it('suspends autocomplete during IME composition', async () => {
    const source = new ProviderSlashSource(
      () => 1,
      () => '',
      () => 'agy',
      () => 0,
      () => [{ name: 'plan', description: '规划', category: 'prompt' }],
    )
    const text = ref('/')
    const dropdown = useComposerDropdown({
      sources: [source],
      text,
      onApplyText: () => {},
    })

    const mockTextarea = {
      value: '/',
      selectionStart: 1,
    } as unknown as HTMLTextAreaElement

    dropdown.onCompositionStart()
    await dropdown.onInput(mockTextarea)
    // While composing, dropdown should not open
    expect(dropdown.isOpen.value).toBe(false)

    await dropdown.onCompositionEnd(mockTextarea)
    // After composition ends, input runs
    expect(dropdown.isOpen.value).toBe(true)
  })

  it('aggregates multiple sources matching the same trigger', async () => {
    const platform = new ProviderSlashSource(
      () => 1,
      () => '',
      () => 'agy',
      () => 0,
      () => [{ name: 'plan', description: '规划', category: 'prompt' }],
    )
    const customPromptSource: DropdownSource = {
      id: 'mock-prompts',
      trigger: '/' as const,
      match: (text: string, cursor: number) => platform.match(text, cursor),
      load: async () => [
        { id: 'platform:prompt:review', label: '/review', detail: '审查代码', kind: 'command', badge: '提示词', replacement: '/review ' },
      ],
      select: (item: DropdownItem) => item.replacement,
    }

    const text = ref('/')
    const dropdown = useComposerDropdown({
      sources: [platform, customPromptSource],
      text,
      onApplyText: () => {},
    })

    const mockTextarea = {
      value: '/',
      selectionStart: 1,
    } as unknown as HTMLTextAreaElement

    await dropdown.onInput(mockTextarea)
    expect(dropdown.isOpen.value).toBe(true)

    const labels = dropdown.items.value.map((item) => item.label)
    expect(labels).toContain('/plan')
    expect(labels).toContain('/review')
  })
})

describe('ComposerDropdown component', () => {
  it('renders dropdown items and emits select', async () => {
    const items = [
      { id: '1', label: '/compact', detail: '压缩会话上下文历史', kind: 'command' as const, replacement: '/compact ', badge: '功能' },
    ]

    const wrapper = mount(ComposerDropdown, {
      props: {
        items,
        selectedIndex: 0,
      },
    })

    const renderedItems = wrapper.findAll('.dropdown-item')
    expect(renderedItems.length).toBe(1)
    expect(renderedItems[0].classes()).toContain('active')

    await renderedItems[0].trigger('mousedown')
    expect(wrapper.emitted('select')?.[0]).toEqual([0])
  })

  it('defaults @ to workspace files with @提示词/@会话 entries and drills down on selection', async () => {
    const picked: string[] = []
    const prompts = [
      { id: 1, name: '架构师', type: 'role' as const, content: '架构视角', description: '', createdAt: '', updatedAt: '' },
      { id: 2, name: '代码审查', type: 'flow' as const, content: '逐步审查', description: '', createdAt: '', updatedAt: '' },
    ]
    const promptSource = new PromptMentionSource(
      () => prompts,
      () => false,
      (p) => picked.push(p.name),
    )
    const fileSource: DropdownSource = {
      id: 'files',
      trigger: '@',
      match: (t, c) => promptSource.match(t, c),
      load: () => [{ id: 'file:a.ts', label: '@a.ts', kind: 'file', replacement: '@a.ts ', badge: '文件' }],
      select: (item) => item.replacement,
    }
    const text = ref('检查 @')
    const dropdown = useComposerDropdown({
      sources: [fileSource, promptSource],
      text,
      onApplyText: (newText) => {
        text.value = newText
      },
    })

    await dropdown.onInput({ value: '检查 @', selectionStart: 4 } as unknown as HTMLTextAreaElement)
    expect(dropdown.activeTrigger.value).toBe('@')
    expect(dropdown.mentionSubMode.value).toBe('default')
    // Default @ shows @提示词 entry + file items, not prompt items directly
    expect(dropdown.items.value.map((i) => i.label)).toEqual(['@提示词', '@a.ts'])

    // Select @提示词 entry -> drills down into prompt list (allowRole = false hides 架构师)
    dropdown.selectItem(0)
    await new Promise((r) => setTimeout(r, 0))
    expect(dropdown.mentionSubMode.value).toBe('prompt')
    expect(dropdown.items.value.map((i) => i.label)).toEqual(['代码审查'])

    // Select prompt -> attaches without inserting text
    dropdown.selectItem(0)
    expect(picked).toEqual(['代码审查'])
    expect(text.value).toBe('检查 ')
  })

  it('supports @知识库 entry, flat cross-kb filtering, and multi-doc selection', async () => {
    const picked: string[] = []
    const knowledgeSource = new KnowledgeMentionSource(
      (doc) => picked.push(`${doc.kbSlug}:${doc.path}`),
      async () => ({
        bases: [
          {
            id: 1,
            slug: 'inbox',
            name: '收集箱',
            description: '',
            isInbox: true,
            sortOrder: 0,
            docCount: 1,
            createdAt: '',
            updatedAt: '',
          },
          {
            id: 2,
            slug: 'arch',
            name: '架构规范',
            description: '',
            isInbox: false,
            sortOrder: 1,
            docCount: 1,
            createdAt: '',
            updatedAt: '',
          },
        ],
      }),
      async (slug) => ({
        kbSlug: slug,
        docCount: 1,
        nodes:
          slug === 'inbox'
            ? [{ type: 'file', name: 'todo.md', path: 'todo.md' }]
            : [
                {
                  type: 'folder',
                  name: 'specs',
                  path: 'specs',
                  children: [{ type: 'file', name: 'release.md', path: 'specs/release.md' }],
                },
              ],
      }),
    )

    const text = ref('参考 @')
    const dropdown = useComposerDropdown({
      sources: [knowledgeSource],
      text,
      onApplyText: (newText) => {
        text.value = newText
      },
    })

    await dropdown.onInput({ value: '参考 @', selectionStart: 4 } as unknown as HTMLTextAreaElement)
    expect(dropdown.items.value.map((i) => i.label)).toEqual(['@知识库'])

    // Drill down into @知识库
    dropdown.selectItem(0)
    await new Promise((r) => setTimeout(r, 0))
    expect(dropdown.mentionSubMode.value).toBe('knowledge')
    expect(dropdown.items.value.map((i) => i.label)).toEqual(['todo.md', 'release.md'])
    expect(dropdown.items.value.map((i) => i.badge)).toEqual(['收集箱', '架构规范'])

    // Filter by path or kb name
    text.value = '参考 @release'
    await dropdown.onInput({
      value: '参考 @release',
      selectionStart: 11,
    } as unknown as HTMLTextAreaElement)
    expect(dropdown.items.value.map((i) => i.id)).toEqual(['knowledge:arch:specs/release.md'])

    dropdown.selectItem(0)
    expect(picked).toEqual(['arch:specs/release.md'])
    expect(text.value).toBe('参考 ')
  })
})
