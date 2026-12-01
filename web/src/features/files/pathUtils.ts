// Utility functions for resolving workspace-relative paths and media URLs.
//
// Two path shapes travel through the file preview: workspace-relative paths
// (`src/App.vue`) and server-absolute paths that point at files an agent produced
// outside the workspace (`/tmp/demo.py`, an agent scratch dir). The leading slash is
// the marker that keeps the second shape absolute, so nothing here may strip it — see
// `shared/utils/workspacePath.ts`.
import { isAbsoluteWorkspacePath, normalizeWorkspacePath } from '../../shared/utils/workspacePath'

export { isAbsoluteWorkspacePath, normalizeWorkspacePath }

export function getDirectory(filePath: string): string {
  const normalized = normalizeWorkspacePath(filePath)
  const lastSlash = normalized.lastIndexOf('/')
  if (lastSlash === -1) return ''
  if (lastSlash === 0) return normalized.startsWith('/') ? '/' : ''
  return normalized.slice(0, lastSlash)
}

export function resolveRelativePath(baseDir: string, relPath: string): string {
  const base = normalizeWorkspacePath(baseDir)
  // A base directory that is itself absolute (a link inside `/tmp/notes/demo.md`,
  // an agent scratch file) keeps resolving absolute; a workspace-relative base keeps
  // the historic contract where a leading slash means “from the project root”.
  const baseIsAbsolute = base.startsWith('/')

  const normalized = relPath.replace(/\\/g, '/')
  if (normalized.startsWith('/')) {
    return baseIsAbsolute ? normalizeWorkspacePath(normalized) : normalizeWorkspacePath(normalized.replace(/^\/+/, ''))
  }

  const parts = base ? base.split('/').filter(Boolean) : []
  const relParts = normalized.split('/').filter(Boolean)

  for (const part of relParts) {
    if (part === '.') continue
    if (part === '..') {
      if (parts.length > 0) {
        parts.pop()
      }
    } else {
      parts.push(part)
    }
  }

  const joined = parts.join('/')
  return baseIsAbsolute && joined ? `/${joined}` : joined
}

export function isExternalUrl(url: string): boolean {
  return /^(https?:\/\/|mailto:|data:|#)/i.test(url)
}
