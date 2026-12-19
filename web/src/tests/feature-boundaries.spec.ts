// Guardrail test ensuring feature modules under web/src/features/ stay cleanly layered:
// - `workspace` acts as the shell/composition layer and may compose any feature.
// - Domain features must stay free of cyclic runtime dependencies.
// - Cross-feature runtime imports outside the shell are restricted to explicitly allowed one-way edges.
import { describe, it, expect } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'

const FEATURES_DIR = path.resolve(__dirname, '../features')

const ALLOWED_CROSS_FEATURE_EDGES = new Set([
  'chat->groups',
  'knowledge->chat',
  'knowledge->files',
  'organization->chat',
  'organization->prompts',
  'settings->agents',
  'settings->engines',
  'settings->models',
  'settings->proxies',
  'settings->terminal',
  'tasks->chat',
])

function walkFiles(dir: string): string[] {
  const results: string[] = []
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      results.push(...walkFiles(full))
    } else if (entry.name.endsWith('.ts') || entry.name.endsWith('.vue')) {
      results.push(full)
    }
  }
  return results
}

function extractRuntimeImports(content: string): string[] {
  const imports: string[] = []
  // Match `import ... from '...'` excluding `import type ...`
  const regex = /^\s*import(?!\s+type\b)[^;'"]*?\sfrom\s+['"]([^'"]+)['"]/gm
  let match: RegExpExecArray | null
  while ((match = regex.exec(content)) !== null) {
    imports.push(match[1])
  }
  return imports
}

function featureOf(filePath: string): string | null {
  const rel = path.relative(FEATURES_DIR, filePath).split(path.sep)
  if (rel.length === 0 || rel[0].startsWith('..')) return null
  return rel[0]
}

describe('Frontend feature boundaries', () => {
  it('forbids unexpected cross-feature runtime imports and all feature cycles', () => {
    const files = walkFiles(FEATURES_DIR)
    const graph = new Map<string, Set<string>>()
    const violations: string[] = []

    for (const file of files) {
      const fromFeature = featureOf(file)
      if (!fromFeature) continue

      const content = fs.readFileSync(file, 'utf8')
      for (const spec of extractRuntimeImports(content)) {
        if (!spec.startsWith('.')) continue
        const resolved = path.resolve(path.dirname(file), spec)
        const toFeature = featureOf(resolved)
        if (!toFeature || toFeature === fromFeature) continue

        if (!graph.has(fromFeature)) graph.set(fromFeature, new Set())
        graph.get(fromFeature)!.add(toFeature)

        if (fromFeature === 'workspace') continue
        const edge = `${fromFeature}->${toFeature}`
        if (!ALLOWED_CROSS_FEATURE_EDGES.has(edge)) {
          violations.push(`${path.relative(FEATURES_DIR, file)} imports ${spec} (${edge})`)
        }
      }
    }

    expect(violations).toEqual([])

    // Detect any cycle among non-shell features
    const visiting = new Set<string>()
    const visited = new Set<string>()
    const cycles: string[] = []

    function dfs(node: string, trail: string[]) {
      if (node === 'workspace') return
      visiting.add(node)
      for (const next of graph.get(node) ?? []) {
        if (next === 'workspace') continue
        if (visiting.has(next)) {
          cycles.push([...trail, next].join(' -> '))
        } else if (!visited.has(next)) {
          dfs(next, [...trail, next])
        }
      }
      visiting.delete(node)
      visited.add(node)
    }

    for (const feature of graph.keys()) {
      if (!visited.has(feature)) {
        dfs(feature, [feature])
      }
    }

    expect(cycles).toEqual([])
  })

  it('forbids stores, shared, and api layers from importing features', () => {
    const srcRoot = path.resolve(__dirname, '..')
    const lowerLayers = ['stores', 'shared', 'api']
    const importRegex = /^\s*(?:import|export)\b[^;'"]*?\sfrom\s+['"]([^'"]+)['"]/gm
    const violations: string[] = []

    for (const layer of lowerLayers) {
      const layerDir = path.join(srcRoot, layer)
      if (!fs.existsSync(layerDir)) continue
      for (const file of walkFiles(layerDir)) {
        const content = fs.readFileSync(file, 'utf8')
        let match: RegExpExecArray | null
        importRegex.lastIndex = 0
        while ((match = importRegex.exec(content)) !== null) {
          const spec = match[1]
          if (!spec.startsWith('.')) continue
          const resolved = path.resolve(path.dirname(file), spec)
          const relToFeatures = path.relative(FEATURES_DIR, resolved)
          if (!relToFeatures.startsWith('..') && !path.isAbsolute(relToFeatures)) {
            violations.push(`${path.relative(srcRoot, file)} -> ${spec}`)
          }
        }
      }
    }

    expect(violations).toEqual([])
  })
})
