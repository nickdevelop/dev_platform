import { describe, expect, it } from 'vitest'
import { dispatchSlashCommand } from '../features/chat/composer/slashActionDispatcher'

describe('dispatchSlashCommand', () => {
  it('passes through non-slash and slash inputs without platform interception', async () => {
    const plain = await dispatchSlashCommand('hello world', {
      projectId: 1,
      sessionId: 's-1',
      findCommand: () => undefined,
    })
    expect(plain.handled).toBe(false)

    const compact = await dispatchSlashCommand('/compact summarize recent changes', {
      projectId: 1,
      sessionId: 's-1',
      findCommand: () => undefined,
    })
    expect(compact.handled).toBe(false)

    const skill = await dispatchSlashCommand('/plantuml draw diagram', {
      projectId: 1,
      sessionId: 's-1',
      findCommand: (name) => ({ name, category: 'prompt' }),
    })
    expect(skill.handled).toBe(false)
  })
})
