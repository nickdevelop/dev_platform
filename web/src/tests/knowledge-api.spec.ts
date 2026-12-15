import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as client from '../api/client'
import {
  createKnowledgeBase,
  createKnowledgeDir,
  deleteKnowledgeBase,
  deleteKnowledgeNode,
  getKnowledgeTree,
  getKnowledgeWorkspace,
  listKnowledgeBases,
  moveKnowledgeNode,
  readKnowledgeDoc,
  renameKnowledgeNode,
  saveKnowledgeDoc,
  updateKnowledgeBase,
} from '../api/knowledge'

vi.mock('../api/client', () => ({
  get: vi.fn(async () => ({})),
  mutate: vi.fn(async () => ({})),
}))

describe('api/knowledge paths', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('calls client get/mutate without duplicate /api prefix', async () => {
    await getKnowledgeWorkspace()
    await listKnowledgeBases()
    await getKnowledgeTree('inbox')
    await readKnowledgeDoc('inbox', 'a.md')

    expect(client.get).toHaveBeenNthCalledWith(1, '/knowledge/workspace')
    expect(client.get).toHaveBeenNthCalledWith(2, '/knowledge/bases')
    expect(client.get).toHaveBeenNthCalledWith(3, '/knowledge/bases/inbox/tree')
    expect(client.get).toHaveBeenNthCalledWith(4, '/knowledge/bases/inbox/doc?path=a.md')

    await createKnowledgeBase({ slug: 's', name: 'S', description: '' })
    await updateKnowledgeBase('s', { name: 'S2', description: 'd' })
    await deleteKnowledgeBase('s')
    await saveKnowledgeDoc('s', { path: 'a.md', content: '# hi' })
    await createKnowledgeDir('s', 'sub')
    await renameKnowledgeNode({ kbSlug: 's', oldPath: 'a.md', newName: 'b.md' })
    await moveKnowledgeNode({ sourceKbSlug: 's', sourcePath: 'b.md', targetKbSlug: 'inbox', targetDir: '' })
    await deleteKnowledgeNode('inbox', 'b.md')

    for (const call of vi.mocked(client.mutate).mock.calls) {
      expect(call[1]).toMatch(/^\/knowledge\//)
      expect(call[1]).not.toMatch(/^\/api\//)
    }
  })
})
