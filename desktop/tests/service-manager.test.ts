import { describe, it, afterEach } from 'node:test'
import * as assert from 'node:assert'
import * as fs from 'node:fs'
import * as os from 'node:os'
import * as path from 'node:path'
import { LocalServiceManager } from '../src/main/service-manager'

describe('LocalServiceManager', () => {
  const cleanups: Array<() => Promise<void> | void> = []

  afterEach(async () => {
    while (cleanups.length > 0) {
      const fn = cleanups.pop()
      if (fn) await fn()
    }
  })

  it('keeps draining stdout/stderr after port detection so heavy logging never deadlocks', async () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'desktop-sm-test-'))
    const scriptPath = path.join(tmpDir, 'fake-platform.js')
    const binPath = path.join(tmpDir, process.platform === 'win32' ? 'fake-platform.cmd' : 'fake-platform.sh')

    // Fake backend that serves /api/health, logs its listening line, then writes
    // >256KB to stdout/stderr (far exceeding typical 64KB OS pipe buffers) and
    // stays responsive to /api/health?after_flood=1.
    fs.writeFileSync(
      scriptPath,
      `
const http = require('node:http');
const server = http.createServer((req, res) => {
  if (req.url === '/api/health') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ status: 'ok' }));
    return;
  }
  if (req.url === '/flood') {
    const chunk = 'LOG '.repeat(16384) + '\\n'; // ~64KB per chunk
    for (let i = 0; i < 6; i++) {
      process.stdout.write(chunk);
      process.stderr.write(chunk);
    }
    res.writeHead(200);
    res.end('flooded');
    return;
  }
  res.writeHead(404);
  res.end();
});
server.listen(0, '127.0.0.1', () => {
  const addr = server.address();
  console.log('platform listening on 127.0.0.1:' + addr.port);
});
process.on('SIGTERM', () => server.close(() => process.exit(0)));
`,
      'utf-8',
    )

    if (process.platform === 'win32') {
      fs.writeFileSync(binPath, `@echo off\r\n"${process.execPath}" "${scriptPath}" %*\r\n`, 'utf-8')
    } else {
      fs.writeFileSync(binPath, `#!/bin/sh\nexec "${process.execPath}" "${scriptPath}" "$@"\n`, 'utf-8')
      fs.chmodSync(binPath, 0o755)
    }

    const prevBin = process.env.PLATFORM_BIN_PATH
    const prevData = process.env.PLATFORM_DESKTOP_DATA_DIR
    process.env.PLATFORM_BIN_PATH = binPath
    process.env.PLATFORM_DESKTOP_DATA_DIR = tmpDir

    const mgr = new LocalServiceManager()
    cleanups.push(async () => {
      await mgr.stop()
      if (prevBin === undefined) delete process.env.PLATFORM_BIN_PATH
      else process.env.PLATFORM_BIN_PATH = prevBin
      if (prevData === undefined) delete process.env.PLATFORM_DESKTOP_DATA_DIR
      else process.env.PLATFORM_DESKTOP_DATA_DIR = prevData
      fs.rmSync(tmpDir, { recursive: true, force: true })
    })

    const port = await mgr.start()
    assert.ok(port > 0)

    const flooded = await new Promise<string>((resolve, reject) => {
      const http = require('node:http') as typeof import('node:http')
      const req = http.get(`http://127.0.0.1:${port}/flood`, (res) => {
        let body = ''
        res.on('data', (c) => (body += c))
        res.on('end', () => resolve(body))
      })
      req.setTimeout(4000, () => {
        req.destroy(new Error('flood request timed out (pipe deadlock)'))
      })
      req.on('error', reject)
    })
    assert.strictEqual(flooded, 'flooded')
  })
})
