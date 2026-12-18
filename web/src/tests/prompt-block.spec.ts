import { describe, expect, it } from 'vitest'
import {
  assembleComposerMessage,
  buildKnowledgeDocTags,
  buildPromptMessage,
  isSlashCommandInput,
  parsePromptMessage,
  parseUserMessageBlocks,
  promptBlockLabel,
  promptKindLabel,
} from '../shared/utils/promptBlock'

describe('promptBlock utility', () => {
  it('builds a role block followed by the user message', () => {
    const message = buildPromptMessage(
      { name: '代码审查', type: 'role', content: '请审查以下代码：' },
      '修复登录问题',
    )
    expect(message).toBe('<Role name="代码审查">\n请审查以下代码：\n</Role>\n\n修复登录问题')
  })

  it('builds a flow block and leaves the block alone without user text', () => {
    const message = buildPromptMessage(
      { name: '并行评审', type: 'flow', content: '先拆解再执行' },
      '   ',
    )
    expect(message).toBe('<Flow name="并行评审">\n先拆解再执行\n</Flow>')
  })

  it('escapes and decodes the prompt name', () => {
    const message = buildPromptMessage(
      { name: 'A & B "quote" <tag>', type: 'role', content: 'body' },
      'go',
    )
    expect(message).toContain('<Role name="A &amp; B &quot;quote&quot; &lt;tag&gt;">')
    const block = parsePromptMessage(message)
    expect(block?.name).toBe('A & B "quote" <tag>')
  })

  it('parses the block and leaves the user text as rest', () => {
    const block = parsePromptMessage(
      '<Role name="代码审查">\n第一行\n第二行\n</Role>\n\n帮我检查构建',
    )
    expect(block).toEqual({
      kind: 'role',
      name: '代码审查',
      body: '第一行\n第二行',
      rest: '帮我检查构建',
    })
  })

  it('parses a flow block and an empty rest', () => {
    const block = parsePromptMessage('<Flow name="并行评审">\n先拆解\n</Flow>')
    expect(block?.kind).toBe('flow')
    expect(block?.name).toBe('并行评审')
    expect(block?.rest).toBe('')
  })

  it('returns null for ordinary or malformed messages', () => {
    expect(parsePromptMessage('修复登录问题')).toBeNull()
    expect(parsePromptMessage('前言\n<Role name="x">body</Role>')).toBeNull()
    expect(parsePromptMessage('<Role name="x">body</Flow>')).toBeNull()
  })

  it('labels parsed blocks and prompt kinds', () => {
    expect(promptBlockLabel({ kind: 'role', name: '代码审查' })).toBe(
      '角色 | 代码审查',
    )
    expect(promptBlockLabel({ kind: 'flow', name: '并行评审' })).toBe(
      '流程 | 并行评审',
    )
    expect(promptKindLabel('role')).toBe('角色')
    expect(promptKindLabel('flow')).toBe('流程')
  })

  it('assembles role, flow, user text, and referenced sessions, and passes slash commands raw', () => {
    expect(isSlashCommandInput('  /compact')).toBe(true)
    expect(isSlashCommandInput('hello')).toBe(false)

    const rawSlash = assembleComposerMessage({
      role: { name: '架构师', type: 'role', content: '系统分析' },
      flow: { name: '代码审查', type: 'flow', content: '逐步检查' },
      userText: '/plan 重构认证模块',
      sessionContexts: ['<referenced_session id="s1" title="历史">\nhi\n</referenced_session>'],
    })
    expect(rawSlash).toBe('/plan 重构认证模块')

    const assembled = assembleComposerMessage({
      role: { name: '架构师', type: 'role', content: '系统分析' },
      flow: { name: '代码审查', type: 'flow', content: '逐步检查' },
      userText: '帮我检查 @main.go',
      sessionContexts: ['<referenced_session id="s1" title="历史会话">\n[用户]: hi\n</referenced_session>'],
    })
    expect(assembled).toBe(
      '<Role name="架构师">\n系统分析\n</Role>\n<Flow name="代码审查">\n逐步检查\n</Flow>\n\n帮我检查 @main.go\n\n---\n\n<referenced_session id="s1" title="历史会话">\n[用户]: hi\n</referenced_session>',
    )

    const parsed = parseUserMessageBlocks(assembled)
    expect(parsed.role?.name).toBe('架构师')
    expect(parsed.role?.body).toBe('系统分析')
    expect(parsed.flow?.name).toBe('代码审查')
    expect(parsed.flow?.body).toBe('逐步检查')
    expect(parsed.rest).toBe('帮我检查 @main.go')
    expect(parsed.sessions).toEqual([
      { id: 's1', title: '历史会话', body: '[用户]: hi', unavailable: false },
    ])
    expect(parsed.knowledgeDocs).toEqual([])
  })

  it('assembles and parses knowledge_doc tags alongside sessions', () => {
    const knowledgeContexts = buildKnowledgeDocTags([
      { kbSlug: 'inbox', kbName: '收集箱', path: 'guides/flow.md', name: 'flow.md' },
      { kbSlug: 'inbox', kbName: '收集箱', path: 'guides/flow.md', name: 'flow.md' },
      { kbSlug: 'arch', kbName: '架构库', path: 'api.md', name: 'api.md' },
    ])
    expect(knowledgeContexts).toEqual([
      '<knowledge_doc kb="inbox" path="guides/flow.md" title="收集箱 / flow.md" />',
      '<knowledge_doc kb="arch" path="api.md" title="架构库 / api.md" />',
    ])

    const assembled = assembleComposerMessage({
      userText: '请按规范执行',
      knowledgeContexts,
    })
    const parsed = parseUserMessageBlocks(assembled)
    expect(parsed.rest).toBe('请按规范执行')
    expect(parsed.knowledgeDocs).toEqual([
      { kb: 'inbox', path: 'guides/flow.md', title: '收集箱 / flow.md' },
      { kb: 'arch', path: 'api.md', title: '架构库 / api.md' },
    ])
  })
})
