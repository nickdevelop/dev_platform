import {
  getKnowledgeTree,
  listKnowledgeBases,
  type KnowledgeBase,
  type KnowledgeTreeNode,
  type KnowledgeTreeResponse,
} from '../../../../../api/knowledge'
import type { DropdownItem, DropdownSource, TriggerMatch } from '../types'

export interface KnowledgeDocRef {
  kbSlug: string
  kbName: string
  path: string
  name: string
}

export type KnowledgeBasesFetcher = () => Promise<{ bases: KnowledgeBase[] }>
export type KnowledgeTreeFetcher = (slug: string) => Promise<KnowledgeTreeResponse>

interface FlatKnowledgeDoc extends KnowledgeDocRef {
  updatedAt?: string
}

const CACHE_TTL_MS = 15_000

function collectFiles(
  nodes: readonly KnowledgeTreeNode[],
  kb: KnowledgeBase,
  out: FlatKnowledgeDoc[],
) {
  for (const node of nodes) {
    if (node.type === 'file') {
      out.push({
        kbSlug: kb.slug,
        kbName: kb.name,
        path: node.path,
        name: node.name,
        updatedAt: node.updatedAt,
      })
    } else if (node.children && node.children.length > 0) {
      collectFiles(node.children, kb, out)
    }
  }
}

export class KnowledgeMentionSource implements DropdownSource {
  readonly id = 'knowledge-mention'
  readonly trigger = '@' as const

  private cachedDocs: FlatKnowledgeDoc[] | null = null
  private cachedAt = 0
  private inflight: Promise<FlatKnowledgeDoc[]> | null = null

  constructor(
    private readonly onSelectDoc: (doc: KnowledgeDocRef) => void,
    private readonly fetchBases: KnowledgeBasesFetcher = listKnowledgeBases,
    private readonly fetchTree: KnowledgeTreeFetcher = getKnowledgeTree,
  ) {}

  match(text: string, cursor: number): TriggerMatch | null {
    const before = text.slice(0, cursor)
    const atIndex = before.lastIndexOf('@')
    if (atIndex < 0) return null

    if (atIndex > 0 && !/\s/.test(before[atIndex - 1])) return null

    const query = before.slice(atIndex + 1)
    if (/\s/.test(query)) return null
    if (/^\[(?:\\[\\\]]|[^\]\\\r\n])*\]\([^\s)]+\)/.test(query)) return null

    return {
      trigger: '@',
      query,
      start: atIndex,
      end: cursor,
      atLineStart: atIndex === 0 || before[atIndex - 1] === '\n',
    }
  }

  private async loadAllDocs(): Promise<FlatKnowledgeDoc[]> {
    const now = Date.now()
    if (this.cachedDocs && now - this.cachedAt < CACHE_TTL_MS) {
      return this.cachedDocs
    }
    if (this.inflight) {
      return this.inflight
    }

    this.inflight = (async () => {
      const { bases } = await this.fetchBases()
      const trees = await Promise.all(
        (bases || []).map(async (kb) => {
          try {
            const tree = await this.fetchTree(kb.slug)
            return { kb, nodes: tree.nodes || [] }
          } catch {
            return { kb, nodes: [] as KnowledgeTreeNode[] }
          }
        }),
      )
      const docs: FlatKnowledgeDoc[] = []
      for (const { kb, nodes } of trees) {
        collectFiles(nodes, kb, docs)
      }
      this.cachedDocs = docs
      this.cachedAt = Date.now()
      return docs
    })().finally(() => {
      this.inflight = null
    })

    return this.inflight
  }

  async load(match: TriggerMatch, signal: AbortSignal): Promise<readonly DropdownItem[]> {
    if (signal.aborted) return []
    const docs = await this.loadAllDocs()
    if (signal.aborted) return []

    const q = match.query.trim().toLowerCase()
    return docs
      .filter((doc) => {
        if (!q) return true
        return (
          doc.name.toLowerCase().includes(q) ||
          doc.path.toLowerCase().includes(q) ||
          doc.kbName.toLowerCase().includes(q) ||
          doc.kbSlug.toLowerCase().includes(q)
        )
      })
      .slice(0, 20)
      .map((doc): DropdownItem => ({
        id: `knowledge:${doc.kbSlug}:${doc.path}`,
        label: doc.name,
        detail: `${doc.kbSlug}/${doc.path}`,
        kind: 'knowledge',
        badge: doc.kbName,
        replacement: '',
        action: () =>
          this.onSelectDoc({
            kbSlug: doc.kbSlug,
            kbName: doc.kbName,
            path: doc.path,
            name: doc.name,
          }),
      }))
  }

  select(item: DropdownItem, _match: TriggerMatch): string {
    return item.replacement
  }
}
