import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import * as fs from 'node:fs'
import * as os from 'node:os'
import * as path from 'node:path'
import { DEFAULT_SHORTCUTS, ShortcutStore } from '../src/main/shortcut-store'

describe('ShortcutStore', () => {
  it('returns default shortcuts Alt+E and Alt+T when uninitialized', () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shortcut-store-'))
    try {
      const store = new ShortcutStore(tmpDir)
      assert.deepEqual(store.getShortcuts(), DEFAULT_SHORTCUTS)
      assert.equal(store.getShortcuts().quickAssistant, 'Alt+E')
      assert.equal(store.getShortcuts().terminal, 'Alt+T')
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true })
    }
  })

  it('persists updated shortcuts and supports resetting to defaults', () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shortcut-store-'))
    try {
      const store = new ShortcutStore(tmpDir)
      store.saveShortcuts({ quickAssistant: 'Ctrl+Shift+E', terminal: 'Ctrl+Shift+T' })

      const reloaded = new ShortcutStore(tmpDir)
      assert.deepEqual(reloaded.getShortcuts(), {
        quickAssistant: 'Ctrl+Shift+E',
        terminal: 'Ctrl+Shift+T',
      })

      const reset = reloaded.resetShortcuts()
      assert.deepEqual(reset, DEFAULT_SHORTCUTS)
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true })
    }
  })
})
